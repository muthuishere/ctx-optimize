package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/muthuishere/ctx-optimize/internal/compress"
	"github.com/muthuishere/ctx-optimize/internal/compressstats"
	"github.com/muthuishere/ctx-optimize/internal/skills"
	"github.com/muthuishere/ctx-optimize/internal/store"
	"github.com/muthuishere/ctx-optimize/internal/switches"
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
//	hook pre-tool      extension point, deliberately does nothing
func cmdHook(args []string, stdout io.Writer, stdin io.Reader) error {
	defer func() { _ = recover() }() // fail open: a panic is a pass-through, never a host error
	if len(args) == 0 {
		return nil
	}
	event, rest := args[0], args[1:]
	switch event {
	case "post-tool":
		defer maybeCompact(parseFlags(rest).strs["store"])
		hookPostTool(rest, stdout, stdin)
	case "session-start":
		a, on := graphHookGate(rest, stdin)
		var notice strings.Builder
		autoStoreCap(a, &notice) // starts the background cleaner at most hourly
		if !on || !hookSessionStart(a, stdout, notice.String()) {
			if notice.Len() > 0 {
				writeHookJSON(stdout, map[string]any{"systemMessage": notice.String()})
			}
		}
	case "user-prompt":
		if a, on := graphHookGate(rest, stdin); on {
			_ = cmdHookContext(a, stdout)
		}
	case "post-compaction":
		hookPostCompaction(stdin)
	case "pointer":
		hookPointer(stdout)
	case "pre-tool":
		hookPreTool(rest, stdout, stdin) // ADR 55: shrink an image the agent reads
	case "shunt":
		hookShunt(rest, stdout, stdin) // ADR 2026-12-06: optional large-read gate (off by default)
	case "routing-pointer":
		hookRoutingPointer(stdout) // ADR 2026-12-05: fixed-text cache-safe delegation pointer
	}
	return nil
}

// hookRec is one decision's numbers (ADR 2026-11-27-session-stats). A hook
// records exactly one line per call: every return path sets a reason before it
// returns, and flush (deferred) writes it. Recording never touches stdout.
type hookRec struct {
	root string
	keep int
	cmd  string // the command line, for the "redirected" label only; never recorded
	off  bool   // audit switch off: nothing is recorded
	ev   compressstats.Event
}

// auditOn is the measurement switch for a hook or a recovery call: are
// compress.ndjson rows wanted from the current directory? Off by default
// (ADR 2026-11-30-audit-switch-store-cap). It reads the same two small config
// files the hook already reads for its other switches; no extra process.
// AuditOnHint is the one sentence every surface prints when audit is off.
const AuditOnHint = "Turn it on: ctx-optimize config input-compress audit on"

func auditOn(root string) bool {
	dir := hookCwd
	if dir == "" {
		dir, _ = os.Getwd()
	}
	return switches.Enabled(root, dir, switches.CompressAudit)
}

func newHookRec(args []string, host, session, tool, command string) *hookRec {
	r := &hookRec{cmd: command}
	f := parseFlags(args)
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return r
	}
	// root and keep stay set either way: compression itself uses them. Audit off
	// only skips building the event (no command-head or session sanitising) and
	// makes flush a no-op.
	r.root = root
	_, r.keep = compressOptions(f, root)
	if !auditOn(root) {
		r.off = true
		return r
	}
	r.ev = compressstats.Event{Kind: "decision", Host: host, Tool: tool,
		Session: compressstats.SessionID(session), Command: compressstats.CommandHead(command),
		Outcome: "passthrough", Origin: string(hookOrigin)}
	return r
}

// artifactRead marks a call that read one of our saved originals back: the model
// received shown bytes of it, which usage subtracts from what was saved.
func (r *hookRec) artifactRead(root string, input map[string]any, shown int) {
	r.ev.Reason = "artifact-read"
	r.ev.BytesShown, r.ev.BytesOut = shown, shown
	for _, v := range input {
		if s, ok := v.(string); ok {
			if id := artifactID(root, s); id != "" {
				r.ev.Artifact = id
			}
		}
	}
}

// artifactID is the name of the saved original that s (a path or a command
// line) points into, or "".
func artifactID(root, s string) string {
	needle := compress.Dir(root) + string(filepath.Separator)
	i := strings.Index(s, needle)
	if i < 0 {
		return ""
	}
	rest := s[i+len(needle):]
	if j := strings.IndexAny(rest, " \t\r\n\"'`;|&<>()"+string(filepath.Separator)); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

func (r *hookRec) flush() {
	if r.off || r.root == "" || r.ev.Reason == "" { // no reason set: the call never reached a decision
		return
	}
	if r.ev.Reason == "artifact-read" {
		if r.ev.Artifact == "" { // a shell call: compress.Decide saw the path in the command
			r.ev.Artifact = artifactID(r.root, r.cmd)
		}
		// read-lines writes its own recovery row; counting this one too would subtract it twice
		if strings.Contains(r.cmd, "read-lines") {
			r.ev.Artifact = ""
		}
	}
	compressstats.Record(r.root, r.keep, r.ev)
}

// bytesIn counts the full text the tool produced and its lines.
func (r *hookRec) setIn(text string, shown int, spilled bool) {
	r.ev.BytesIn = len(text)
	if text != "" {
		r.ev.Lines = strings.Count(text, "\n") + 1
	}
	r.ev.BytesShown = shown
	r.ev.Spilled = spilled
}

// setOut records the decision: out is what the model gets; a passthrough
// returns the shown bytes, so it saves nothing.
func (r *hookRec) setOut(d compress.Outcome, out string) {
	r.ev.Reason = d.Reason
	if d.Changed {
		r.ev.Outcome = "compressed"
		r.ev.BytesOut = len(out)
		r.ev.Artifact = filepath.Base(d.Artifact)
		return
	}
	r.ev.Outcome = "passthrough"
	r.ev.BytesOut = r.ev.BytesShown
	// Nothing to compress because the command kept its output in a file: say so (issue #54).
	if (d.Reason == "below-threshold" || d.Reason == "empty") && redirectsToFile(r.cmd) {
		r.ev.Reason = "redirected"
	}
}

// hookPostTool answers Claude Code's PostToolUse. Verified against Claude Code
// 2.1.332: only a SUCCESSFUL Bash result arrives here (a non-zero exit is the
// PostToolUseFailure event, whose output cannot be replaced), tool_response is
// {stdout, stderr, interrupted, isImage}, and hookSpecificOutput.updatedToolOutput
// carrying that same object shape replaces what the model sees. Any other
// tool passes through untouched so no saving is ever claimed that did not
// happen. Devin's payload (tool "exec") goes to hookPostToolDevin.
func hookPostTool(args []string, stdout io.Writer, stdin io.Reader) {
	if hostFlag(args) == agyHostName { // camelCase payload, overwriteResult reply (ADR 2026-12-07-agy-host, EXPERIMENTAL)
		hookPostToolAgy(args, stdout, stdin)
		return
	}
	if hostFlag(args) == copilotHostName { // camelCase payload, modifiedResult reply (ADR 2026-12-06-copilot-host)
		hookPostToolCopilot(args, stdout, stdin)
		return
	}
	var p struct {
		SessionID      string          `json:"session_id"`
		ToolName       string          `json:"tool_name"`
		ToolInput      map[string]any  `json:"tool_input"`
		ToolResponse   json.RawMessage `json:"tool_response"`
		TranscriptPath string          `json:"transcript_path"`
		Cwd            string          `json:"cwd"`
		Capabilities   []string        `json:"capabilities"` // Karya lists what its PostToolUse reply can do
	}
	raw, err := io.ReadAll(stdin)
	if err != nil || json.Unmarshal(raw, &p) != nil || len(p.ToolResponse) == 0 {
		return
	}
	hookOrigin = toolCallOrigin(hookHost(parseFlags(args), p.TranscriptPath), raw)
	defer func() { hookOrigin = originUnknown }()
	// switched off, a script's call is logged "disabled" like any other
	if hookOrigin == originScript && hookSwitchOn(args, switches.InputCompression, p.Cwd) {
		// A program reads this result, not the model: a preview would be taken for the data
		// (ADR 2026-12-22-script-internal-tool-output). Left untouched, never counted as saved.
		hookCwd = p.Cwd
		defer func() { hookCwd = "" }()
		command, _ := p.ToolInput["command"].(string)
		recordScriptInternal(args, hookHost(parseFlags(args), p.TranscriptPath), p.SessionID, p.ToolName, command, p.ToolResponse)
		return
	}
	if h := hostFlag(args); replaceHost(h) {
		hookCwd = p.Cwd
		defer func() { hookCwd = "" }()
		hookPostToolReplace(args, stdout, h, p.SessionID, p.ToolName, p.ToolInput, p.ToolResponse, p.Cwd, p.Capabilities)
		return
	}
	if devinRunsItsOwn(args, p.TranscriptPath, "PostToolUse", skills.DevinPostToolCommand) {
		return
	}
	command, _ := p.ToolInput["command"].(string)
	var resp map[string]any
	_ = json.Unmarshal(p.ToolResponse, &resp) // a string or array response (Claude MCP) leaves resp nil
	hookCwd = p.Cwd
	defer func() { hookCwd = "" }()
	if !hookSwitchOn(args, switches.InputCompression, p.Cwd) {
		// Switched off (config input_compression/all): leave the result untouched,
		// labelled exactly as the live paths label their rows.
		recordDisabled(args, p.SessionID, p.ToolName, command, resp)
		return
	}
	if p.ToolName == "exec" && resp != nil {
		hookPostToolDevin(args, stdout, p.SessionID, command, resp)
		return
	}
	if p.ToolName != "Bash" || resp == nil {
		hookPostToolOther(args, stdout, p.SessionID, p.ToolName, p.ToolInput, p.ToolResponse, resp, p.TranscriptPath)
		return
	}
	rec := newHookRec(args, "claude", p.SessionID, p.ToolName, command)
	defer rec.flush()
	so, ok1 := resp["stdout"].(string)
	se, ok2 := resp["stderr"].(string)
	if !ok1 || !ok2 {
		rec.ev.Reason = "not-text"
		return
	}
	if b, _ := resp["interrupted"].(bool); b {
		rec.ev.Reason = "interrupted"
		return
	}
	if b, _ := resp["isImage"].(bool); b {
		rec.ev.Reason = "image"
		return
	}
	text := so
	if se != "" {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += se
	}
	shown := len(text) // what the host showed the model before this hook
	root := rec.root
	if root == "" {
		return
	}
	// Issue #36: for large output Claude Code passes only a ~30 KB head in
	// stdout and saves the whole output to persistedOutputPath. Compress from
	// that full text so read-lines can reach every line.
	spilled := false
	if full, ok := persistedFull(resp, p.TranscriptPath); ok && len(full) > len(text) {
		if se != "" && !strings.Contains(full, se) { // keep stderr if the spill holds stdout only
			if !strings.HasSuffix(full, "\n") {
				full += "\n"
			}
			full += se
		}
		text = full
		spilled = true
	}
	rec.setIn(text, shown, spilled)
	opts, keep := compressOptions(parseFlags(args), root)
	zero := 0 // PostToolUse only fires for a command that succeeded
	in := compress.Input{Command: command, Text: text, ExitCode: &zero}
	if spilled { // Claude will show the model only the head of our answer
		in.HeadBytes = compress.ClaudeSpillHead
	}
	d := compress.Decide(root, in, opts, keep)
	rec.setOut(d, d.Out)
	if !d.Changed {
		return
	}
	repl := map[string]any{}
	for k, v := range resp {
		repl[k] = v
	}
	repl["stdout"], repl["stderr"] = d.Out, ""
	writeHookJSON(stdout, map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "PostToolUse", "updatedToolOutput": repl}})
}

// recordScriptInternal writes the row of a result that stays with a script.
// Sizes are recorded for command output only; they are never counted as saved.
func recordScriptInternal(args []string, host, session, tool, command string, rawResp json.RawMessage) {
	label := tool
	if tool != "Bash" {
		label, command = statsTool(tool), ""
	}
	rec := newHookRec(args, host, session, label, command) // a no-op recorder while audit is off
	var resp struct {
		Stdout string `json:"stdout"`
		Stderr string `json:"stderr"`
	}
	if tool == "Bash" && json.Unmarshal(rawResp, &resp) == nil {
		n := len(resp.Stdout) + len(resp.Stderr)
		rec.ev.BytesIn, rec.ev.BytesShown, rec.ev.BytesOut = n, n, n
	}
	rec.ev.Reason = "script-internal"
	rec.flush()
}

// maxPersisted bounds what the hook will read back from the host's spill file.
const maxPersisted = 64 << 20

// persistedFull reads Claude Code's own saved copy of a large tool output
// (verified 2.1.x payload: tool_response.persistedOutputPath + persistedOutputSize).
// It only reads a regular file inside the session's project directory (the
// directory holding transcript_path), whose size matches the reported size
// and is within maxPersisted. Anything else: not used.
func persistedFull(resp map[string]any, transcript string) (string, bool) {
	p, _ := resp["persistedOutputPath"].(string)
	size, _ := resp["persistedOutputSize"].(float64)
	if size <= 0 {
		return "", false
	}
	return hostSavedFile(p, int64(size), transcript)
}

// hostSavedFile reads a file Claude Code saved inside the session's
// tool-results directory. size is the size the host reported, or 0 when it
// gave none (an MCP pointer string names only a path): then the file's own
// size, at most maxPersisted, is used.
func hostSavedFile(p string, want int64, transcript string) (string, bool) {
	size := float64(want)
	if p == "" || transcript == "" || size < 0 || size > maxPersisted {
		return "", false
	}
	proj, err := filepath.EvalSymlinks(filepath.Dir(transcript))
	if err != nil {
		return "", false
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(proj, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) ||
		!strings.Contains(filepath.ToSlash(rel), "tool-results/") {
		return "", false
	}
	st, err := os.Stat(real)
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxPersisted || (want > 0 && st.Size() != want) {
		return "", false
	}
	size = float64(st.Size())
	fh, err := os.Open(real)
	if err != nil {
		return "", false
	}
	defer fh.Close()
	b, err := io.ReadAll(io.LimitReader(fh, int64(size)+1))
	if err != nil || int64(len(b)) != int64(size) || !utf8.Valid(b) {
		return "", false
	}
	return string(b), true
}

// Devin's exec output (verified devin 3000.15.14): "Output from command in
// shell <id>:\n<body>\n\nExit code: N". For large output the header names
// overflow_path and the body is a numbered <file-view> preview; the overflow
// file holds the raw body.
var (
	devinHeadRE = regexp.MustCompile(`\AOutput from command in shell [0-9A-Za-z_-]+:\n`)
	devinExitRE = regexp.MustCompile(`\n\nExit code: (-?[0-9]+)\z`)
)

// hookPostToolDevin answers Devin's PostToolUse for tool "exec" (verified
// devin 3000.15.14: hookSpecificOutput.updatedToolOutput in the response's own
// {success, output, error} shape replaces what the model sees; the hook fires
// for failing commands too, so the real exit code is kept). Anything not
// matching the verified shape passes through untouched.
func hookPostToolDevin(args []string, stdout io.Writer, session, command string, resp map[string]any) {
	rec := newHookRec(args, "devin", session, "exec", command)
	defer rec.flush()
	output, ok := resp["output"].(string)
	success, ok2 := resp["success"].(bool)
	if !ok || !ok2 || !success || resp["error"] != nil {
		rec.ev.Reason = "tool-failed"
		return
	}
	m := devinExitRE.FindStringSubmatchIndex(output)
	if m == nil {
		rec.ev.Reason = "no-exit-trailer"
		return
	}
	code, err := strconv.Atoi(output[m[2]:m[3]])
	if err != nil {
		rec.ev.Reason = "no-exit-trailer"
		return
	}
	var text string
	spilled := false
	// A command still running has no exit trailer (checked above), so the
	// live-written overflow file is only read once Devin reports it finished.
	if op, _ := resp["overflow_path"].(string); op != "" {
		if !strings.HasPrefix(output, "Output from command in shell ") || !strings.Contains(output, op) {
			rec.ev.Reason = "unrecognized-shape"
			return
		}
		full, ok := devinOverflowFull(op)
		if !ok {
			rec.ev.Reason = "overflow-unreadable" // a preview we cannot recover in full is left as Devin gave it
			return
		}
		text = full
		spilled = true
	} else {
		h := devinHeadRE.FindStringIndex(output)
		if h == nil {
			rec.ev.Reason = "unrecognized-shape"
			return
		}
		text = output[h[1]:m[0]]
	}
	root := rec.root
	if root == "" {
		return
	}
	rec.setIn(text, len(output), spilled)
	opts, keep := compressOptions(parseFlags(args), root)
	in := compress.Input{Command: command, Text: text, ExitCode: &code}
	if spilled {
		in.Note = devinPartialNote
	}
	d := compress.Decide(root, in, opts, keep)
	if d.Changed && len(d.Out) >= len(output) {
		d.Changed, d.Reason = false, "no-saving" // the header would not shrink: pass Devin's own output through
	}
	rec.setOut(d, d.Out)
	if !d.Changed {
		return
	}
	repl := map[string]any{}
	for k, v := range resp {
		repl[k] = v
	}
	delete(repl, "overflow_path")
	repl["output"] = d.Out
	writeHookJSON(stdout, map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "PostToolUse", "updatedToolOutput": repl}})
}

// devinOverflowFull reads Devin's full copy of a large exec output. It only
// reads a regular file (symlinks evaluated) inside a devin-overflows-*
// directory directly under os.TempDir(), owned by the current user (not
// checked on Windows), at most maxPersisted bytes, valid UTF-8. Anything
// else: not used.
func devinOverflowFull(p string) (string, bool) {
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return "", false
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(tmp, real)
	if err != nil {
		return "", false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) < 2 || !strings.HasPrefix(parts[0], "devin-overflows-") {
		return "", false
	}
	st, err := os.Lstat(real)
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxPersisted {
		return "", false
	}
	fh, err := os.Open(real)
	if err != nil {
		return "", false
	}
	defer fh.Close()
	// Check the opened handle is the file that was vetted: a directory in the
	// path swapped for a symlink between the check and the open is refused.
	if fst, err := fh.Stat(); err != nil || !os.SameFile(st, fst) || !fst.Mode().IsRegular() || !ownedByMe(fst) {
		return "", false
	}
	b, err := io.ReadAll(io.LimitReader(fh, maxPersisted+1))
	if err != nil || len(b) > maxPersisted || len(b) == 0 || !utf8.Valid(b) {
		return "", false
	}
	return string(b), true
}

// hookSessionStart checks one thing without any model call: a repo that
// commits a .ctxoptimize config but has no local store here (a fresh clone).
// Everything else is silent, so there is no repeated verbose instruction.
func hookSessionStart(args []string, stdout io.Writer, notice string) (said bool) {
	f := parseFlags(args)
	sc, err := resolveScope(f)
	if err != nil || sc.cfg == nil {
		return false
	}
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return false
	}
	if s, err := openRead(root, sc.storeKey); err == nil {
		if nodes, err := s.Nodes(); err == nil && len(nodes) > 0 {
			return false
		}
	}
	msg := "This repo has a committed .ctxoptimize config but no local knowledge store yet. " +
		"Run `ctx-optimize up` once (seconds), then use `ctx-optimize query|card|change-plan` instead of grep-and-read."
	// `up` runs what the repo declares (remote.pull, adapters, sources). Whether to run those is
	// the user's call, so the agent is never told to run it (ADR 2026-12-06-config-scope, decision 10).
	if declaresCommands(sc.rootDir) {
		msg = "This repo has a committed .ctxoptimize config but no local knowledge store yet. " +
			"The repo declares its own commands (remote.pull, adapters or sources) that `ctx-optimize up` would run, " +
			"so do not run `up` or `add` yourself: tell the user they can run `ctx-optimize up` themselves to build it. " +
			"Until then, read the code normally."
	}
	out := map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName":     "SessionStart",
		"additionalContext": msg,
	}}
	if notice != "" {
		out["systemMessage"] = notice
	}
	writeHookJSON(stdout, out)
	return true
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
			out = append(out, lifecycleNote("compress (PostToolUse, all tools)", p, changed, err))
			p, changed, err = skills.InstallClaudePreToolImage()
			out = append(out, lifecycleNote("image shrink (PreToolUse, Read)", p, changed, err))
		}
		if sessionOn {
			p, changed, err := skills.InstallClaudeSessionStart()
			out = append(out, lifecycleNote("session-check (SessionStart)", p, changed, err))
		}
	case "devin":
		if compressOn {
			p, changed, err := skills.InstallDevinPostTool()
			out = append(out, lifecycleNote("compress (PostToolUse, all tools)", p, changed, err))
			p, changed, err = skills.InstallDevinPreToolImage()
			out = append(out, lifecycleNote("image shrink (PreToolUse, read)", p, changed, err))
		}
		if sessionOn {
			out = append(out, "session-check: covered — devin reads the Claude SessionStart hook from ~/.claude/settings.json natively when installed for claude")
		}
	case "karya":
		// ADR 2026-11-30-karya-host. Karya reads AGENTS.md natively, so there is
		// no session-check hook.
		if compressOn {
			p, changed, err := skills.InstallKaryaPostTool()
			out = append(out, lifecycleNote("compress (PostToolUse, all tools)", p, changed, err))
			p, changed, err = skills.InstallKaryaPreToolImage()
			out = append(out, lifecycleNote("image shrink (PreToolUse, read)", p, changed, err))
		}
		if sessionOn {
			out = append(out, "session-check: covered — reads AGENTS.md and ~/.agents/skills natively")
		}
	case "copilot":
		// ADR 2026-12-06-copilot-host. One hook file carries both lanes: postToolUse
		// compress (modifiedResult) and preToolUse image shrink (modifiedArgs). The
		// sessionStart pointer is its own file, installed with the hooks.
		if compressOn {
			p, changed, err := skills.InstallCopilotCompress()
			out = append(out, lifecycleNote("compress + image shrink (postToolUse, preToolUse view)", p, changed, err))
		}
		if sessionOn {
			out = append(out, "session-check: covered — the sessionStart pointer hook is installed with the hooks")
		}
	case "agy":
		// ADR 2026-12-07-agy-host (EXPERIMENTAL). One owner entry in hooks.json:
		// PostToolUse compress (overwriteResult); the same entry gains PreToolUse when
		// the image switch is on. No session hook: AGY reads AGENTS.md natively.
		if compressOn {
			p, changed, err := skills.InstallAgyCompress()
			out = append(out, lifecycleNote("compress (PostToolUse, data tools)", p, changed, err))
		}
		if sessionOn {
			out = append(out, "session-check: covered — reads AGENTS.md natively")
		}
	case "opencode":
		// ADR 2026-12-06-opencode-host. One plugin carries both lanes (text
		// compression and the image shrink / OCR card); OpenCode reads AGENTS.md and
		// ~/.claude/skills natively, so there is no session-check hook.
		if compressOn {
			p, changed, warn, err := skills.InstallOpenCodePluginChecked()
			out = append(out, lifecycleNote("compress + image (plugin, execute.after, all tools)", p, changed, err))
			if warn != "" {
				out = append(out, "opencode warning: "+warn)
			}
		}
		if sessionOn {
			out = append(out, "session-check: covered — reads AGENTS.md and ~/.claude/skills natively")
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
