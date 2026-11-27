package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/compress"
	"github.com/muthuishere/ctx-optimize/internal/skills"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// cmdHook is the thin host-facing entry for lifecycle hooks (ADR 40): the host
// adapter (a settings.json entry) only names the event; everything else is the
// same deterministic code the CLI runs. A hook NEVER fails the host: every
// error, bad payload or unsupported event ends as silent success with the
// original tool result untouched.
//
//	hook post-tool     compress a large successful Bash result (Claude Code)
//	hook session-start one short line, only when this repo needs `up`
//	hook user-prompt   the existing per-prompt store pointer (hook-context)
//	hook post-compaction  Devin: record that the context was compacted (flag file)
//	hook pointer          Devin: on the next prompt after a compaction, inject the
//	                      fixed pointer ONCE and clear the flag (ADR 42)
//	hook pre-tool      Claude Code: tee a Bash command's full output to an
//	                   artifact before the host truncates it (issue #36)
func cmdHook(args []string, stdout io.Writer, stdin io.Reader) error {
	defer func() { _ = recover() }() // fail open: a panic is a pass-through, never a host error
	if len(args) == 0 {
		return nil
	}
	event, rest := args[0], args[1:]
	switch event {
	case "post-tool":
		hookPostTool(rest, stdout, stdin)
	case "session-start":
		hookSessionStart(rest, stdout)
	case "user-prompt":
		_ = cmdHookContext(rest, stdout)
	case "post-compaction":
		hookPostCompaction(stdin)
	case "pointer":
		hookPointer(stdout)
	case "pre-tool":
		hookPreTool(rest, stdout, stdin)
	}
	return nil
}

// hookPostTool answers Claude Code's PostToolUse. Verified against Claude Code
// 2.1.332: only a SUCCESSFUL Bash result arrives here (a non-zero exit is the
// PostToolUseFailure event, whose output cannot be replaced), tool_response is
// {stdout, stderr, interrupted, isImage}, and hookSpecificOutput.updatedToolOutput
// carrying that same object shape replaces what the model sees. Any other
// tool, or Devin's differently shaped payload (tool "exec", which ignores
// replacement), passes through untouched so no saving is ever claimed that did
// not happen.
func hookPostTool(args []string, stdout io.Writer, stdin io.Reader) {
	var p struct {
		ToolName  string `json:"tool_name"`
		ToolInput struct {
			Command string `json:"command"`
		} `json:"tool_input"`
		ToolResponse map[string]any `json:"tool_response"`
		ToolUseID    string         `json:"tool_use_id"`
	}
	raw, err := io.ReadAll(stdin)
	if err != nil || json.Unmarshal(raw, &p) != nil || p.ToolName != "Bash" || p.ToolResponse == nil {
		return
	}
	so, ok1 := p.ToolResponse["stdout"].(string)
	se, ok2 := p.ToolResponse["stderr"].(string)
	if !ok1 || !ok2 {
		return
	}
	if b, _ := p.ToolResponse["interrupted"].(bool); b {
		return
	}
	if b, _ := p.ToolResponse["isImage"].(bool); b {
		return
	}
	text := so
	if se != "" {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += se
	}
	f := parseFlags(args)
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return
	}
	p.ToolInput.Command = unwrapTee(p.ToolInput.Command)
	// Issue #36: the PreToolUse rewrite saved the FULL output; Claude Code's
	// payload may hold only its head. Prefer the full text, then drop the file.
	if tp := teePath(root, p.ToolUseID); tp != "" {
		if full, err := os.ReadFile(tp); err == nil {
			_ = os.Remove(tp)
			if len(full) >= len(text) {
				text = string(full)
			}
		}
	}
	opts, keep := compressOptions(f, root)
	zero := 0 // PostToolUse only fires for a command that succeeded
	out, changed, _ := compress.Process(root, compress.Input{Command: p.ToolInput.Command, Text: text, ExitCode: &zero}, opts, keep)
	if !changed {
		return
	}
	resp := map[string]any{}
	for k, v := range p.ToolResponse {
		resp[k] = v
	}
	resp["stdout"], resp["stderr"] = out, ""
	writeHookJSON(stdout, map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "PostToolUse", "updatedToolOutput": resp}})
}

// teePath is where the PreToolUse rewrite writes one call's full output; the
// PostToolUse side finds it by the same tool_use_id.
func teePath(root, id string) string {
	clean := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return -1
	}, id)
	if clean == "" || len(clean) > 128 {
		return ""
	}
	return filepath.Join(compress.Dir(root), "tee-"+clean+".txt")
}

// teeSkip lists commands the rewrite must not touch: our own (never
// compressed), background runs, and anything that may exit the shell before
// the saved output is printed back.
var teeExitRE = regexp.MustCompile(`(^|[^A-Za-z0-9_])(exit|exec|logout)([^A-Za-z0-9_]|$)`)

// hookPreTool (issue #36) answers Claude Code's PreToolUse for Bash. Claude
// Code hands PostToolUse only the head of a large output, so the full text is
// captured here: the command is rewritten to write its combined output to an
// artifact file (0600) and then print it, keeping the exit status and the
// shell's working directory (a brace group, not a subshell). Anything unusual
// passes through unchanged.
func hookPreTool(args []string, stdout io.Writer, stdin io.Reader) {
	var p struct {
		ToolName  string         `json:"tool_name"`
		ToolUseID string         `json:"tool_use_id"`
		ToolInput map[string]any `json:"tool_input"`
	}
	raw, err := io.ReadAll(stdin)
	if err != nil || json.Unmarshal(raw, &p) != nil || p.ToolName != "Bash" || p.ToolInput == nil {
		return
	}
	cmd, _ := p.ToolInput["command"].(string)
	if bg, _ := p.ToolInput["run_in_background"].(bool); bg || strings.TrimSpace(cmd) == "" ||
		compress.BypassCommand(cmd) || teeExitRE.MatchString(cmd) || strings.Contains(cmd, "__ctxo_s") {
		return
	}
	f := parseFlags(args)
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return
	}
	tp := teePath(root, p.ToolUseID)
	if tp == "" || os.MkdirAll(filepath.Dir(tp), 0o700) != nil {
		return
	}
	if fh, err := os.OpenFile(tp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600); err != nil {
		return
	} else {
		fh.Close()
	}
	q := "'" + strings.ReplaceAll(tp, "'", "'\\''") + "'"
	in := map[string]any{}
	for k, v := range p.ToolInput {
		in[k] = v
	}
	in["command"] = "{ " + cmd + "\n} > " + q + " 2>&1; __ctxo_s=$?; cat " + q + "; (exit $__ctxo_s)"
	writeHookJSON(stdout, map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "PreToolUse", "permissionDecision": "allow", "updatedInput": in}})
}

// unwrapTee returns the user's command from a PreToolUse rewrite (so bypass
// and artifact-read rules judge the real command), or cmd unchanged.
func unwrapTee(cmd string) string {
	if !strings.HasPrefix(cmd, "{ ") || !strings.Contains(cmd, "__ctxo_s=$?") {
		return cmd
	}
	if i := strings.LastIndex(cmd, "\n} > "); i > 2 {
		return cmd[2:i]
	}
	return cmd
}

// hookSessionStart checks one thing without any model call: a repo that
// commits a .ctxoptimize config but has no local store here (a fresh clone).
// Everything else is silent, so there is no repeated verbose instruction.
func hookSessionStart(args []string, stdout io.Writer) {
	f := parseFlags(args)
	sc, err := resolveScope(f)
	if err != nil || sc.cfg == nil {
		return
	}
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return
	}
	if s, err := store.Open(root, sc.storeKey); err == nil {
		if nodes, err := s.Nodes(); err == nil && len(nodes) > 0 {
			return
		}
	}
	writeHookJSON(stdout, map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "SessionStart",
		"additionalContext": "This repo has a committed .ctxoptimize config but no local knowledge store yet. " +
			"Run `ctx-optimize up` once (seconds), then use `ctx-optimize query|card|change-plan` instead of grep-and-read.",
	}})
}

// installLifecycle wires the opt-in lifecycle hooks for one platform and says
// plainly what each host can and cannot do (verified: Claude Code 2.1.332,
// Devin 2026.8.18).
func installLifecycle(plat string, compressOn, sessionOn bool) []string {
	var out []string
	switch plat {
	case "claude":
		if compressOn {
			p, changed, err := skills.InstallClaudePostTool()
			out = append(out, lifecycleNote("compress (PostToolUse, Bash)", p, changed, err))
		}
		if sessionOn {
			p, changed, err := skills.InstallClaudeSessionStart()
			out = append(out, lifecycleNote("session-check (SessionStart)", p, changed, err))
		}
	case "devin":
		if compressOn {
			out = append(out, "compress: not installed — Devin 2026.8.18 runs PostToolUse hooks but ignores result replacement, so it would save no tokens")
		}
		if sessionOn {
			out = append(out, "session-check: covered — devin reads the Claude SessionStart hook from ~/.claude/settings.json natively when installed for claude")
		}
	default:
		out = append(out, "lifecycle hooks: not supported for "+plat+" (no verified replacement or session API)")
	}
	return out
}

func lifecycleNote(what, path string, changed bool, err error) string {
	switch {
	case err != nil:
		return fmt.Sprintf("%s: skipped (%v)", what, err)
	case changed:
		return fmt.Sprintf("%s: ✓ installed (%s)", what, path)
	default:
		return fmt.Sprintf("%s: ✓ already installed (%s)", what, path)
	}
}

// writeHookJSON prints one JSON object without HTML escaping, so previews
// containing < > & reach the host as written.
func writeHookJSON(w io.Writer, v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err == nil {
		_, _ = w.Write(buf.Bytes())
	}
}

// PointerText is the fixed one-line reminder. It must never contain anything
// that varies per run: a changing SessionStart/early-context value re-writes
// the cached prefix (measured, #35). It is deliberately short.
const PointerText = "ctx-optimize: where a .ctxoptimize store exists, use `ctx-optimize query|card|change-plan` before grep-and-read."

func compactionFlagPath() (string, error) {
	p, err := firstRunStampPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(p), "compacted.flag"), nil
}

// hookPostCompaction records that a compaction happened. Verified on Devin
// 2026.8.18: SessionStart does not re-fire after /compact and the
// PostCompaction hook's own additionalContext is ignored, so the injection has
// to happen on the NEXT UserPromptSubmit (verified: reached the model once).
// Claude Code needs none of this: SessionStart:compact re-injects natively.
func hookPostCompaction(stdin io.Reader) {
	_, _ = io.Copy(io.Discard, stdin)
	p, err := compactionFlagPath()
	if err != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(p), 0o755) != nil {
		return
	}
	_ = os.WriteFile(p, []byte("1\n"), 0o600)
}

// hookPointer injects PointerText exactly once after a compaction. No flag,
// no output: ordinary prompts cost nothing and the cache prefix is untouched.
func hookPointer(stdout io.Writer) {
	p, err := compactionFlagPath()
	if err != nil {
		return
	}
	if os.Remove(p) != nil { // absent (the usual case) or unremovable: stay silent
		return
	}
	writeHookJSON(stdout, map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "UserPromptSubmit", "additionalContext": PointerText}})
}
