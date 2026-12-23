package skills

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// InstallClaudeHook wires `ctx-optimize hook-context` into Claude Code's
// UserPromptSubmit hooks (~/.claude/settings.json) — the one CLI of the
// supported set with a real hook API. The hook fires once per prompt, before
// any tool runs, and prints a store pointer only when the cwd repo has a
// populated store; everywhere else it is silent. The merge is surgical:
// existing settings and hooks are preserved byte-for-byte at the JSON level,
// and a second install is a no-op.
const hookCommand = "ctx-optimize hook-context"

func InstallClaudeHook() (string, bool, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false, err
	}
	return installPromptHook(ClaudeSettingsPath(home), hookCommand)
}

// InstallCodexHook writes the same Claude-format UserPromptSubmit hook into
// ~/.codex/hooks.json — Codex adopted the identical schema and output
// contract. One difference: Codex requires the user to trust the hook once
// (`/hooks` inside codex, hash-recorded).
func InstallCodexHook() (string, bool, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false, err
	}
	return installPromptHook(filepath.Join(home, ".codex", "hooks.json"), hookCommand)
}

// InstallCopilotHook writes a self-contained hook file into
// ~/.copilot/hooks/ — Copilot's userPromptSubmitted cannot inject context,
// so the pointer rides sessionStart (fires once per session) with Copilot's
// own {additionalContext} contract.
func InstallCopilotHook() (string, bool, error) {
	dir, err := CopilotHooksDir()
	if err != nil {
		return "", false, err
	}
	p := filepath.Join(dir, copilotSessionFile)
	out, err := json.MarshalIndent(copilotSessionDoc(), "", "  ")
	if err != nil {
		return p, false, err
	}
	out = append(out, '\n')
	if old, err := os.ReadFile(p); err == nil && string(old) == string(out) {
		return p, false, nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return p, false, err
	}
	return p, true, os.WriteFile(p, out, 0o644)
}

// marshalSettings renders settings JSON for a human-edited file: two-space
// indent, trailing newline, and NO HTML escaping (a user's "a && b" or "<x>"
// must not become \u0026 / \u003c).
func marshalSettings(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// writeSettings replaces p atomically and keeps the file's existing mode (a
// 0600 settings.json stays 0600); a new file is 0644.
func writeSettings(p string, data []byte) error {
	// A settings.json that is itself a symlink must stay one: write through to
	// its target instead of replacing the link with a regular file.
	if real, err := filepath.EvalSymlinks(p); err == nil {
		p = real
	}
	mode := os.FileMode(0o644)
	if info, err := os.Stat(p); err == nil {
		mode = info.Mode().Perm()
	}
	tmp := p + ".ctxoptimize.tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil { // WriteFile is subject to umask
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, p)
}

// dropOurs removes the hooks whose command contains marker from a hook event's
// matcher groups. It filters INSIDE each group: a user's hook that shares a
// group with ours stays; a group left with no hooks is dropped.
func dropOurs(entries []any, marker string) []any {
	kept := []any{}
	for _, e := range entries {
		group, ok := e.(map[string]any)
		if !ok {
			kept = append(kept, e)
			continue
		}
		inner, ok := group["hooks"].([]any)
		if !ok {
			if b, _ := json.Marshal(e); strings.Contains(string(b), marker) {
				continue // a flat entry that is ours
			}
			kept = append(kept, e)
			continue
		}
		rest := []any{}
		for _, h := range inner {
			if b, _ := json.Marshal(h); !strings.Contains(string(b), marker) {
				rest = append(rest, h)
			}
		}
		if len(rest) == len(inner) {
			kept = append(kept, e)
		} else if len(rest) > 0 {
			group["hooks"] = rest
			kept = append(kept, group)
		}
	}
	return kept
}

// Opt-in lifecycle hooks (issue #26, ADR 40). Verified against Claude Code
// 2.1.332, a PostToolUse hook can REPLACE a successful Bash result with
// `updatedToolOutput`; Devin ignored replacement up to 2026.8.18 and honours it
// from 3000.15.14 (tool "exec", spike #51), so both are wired.
const (
	PostToolCommand     = "ctx-optimize hook post-tool"
	SessionStartCommand = "ctx-optimize hook session-start"
	lifecyclePrefix     = "ctx-optimize hook "
	// Devin only (ADR 42): SessionStart does not re-fire after /compact and the
	// PostCompaction hook's own context is ignored, so the flag is written
	// there and the NEXT prompt injects the fixed pointer once.
	PostCompactionCommand = "ctx-optimize hook post-compaction"
	PointerCommand        = "ctx-optimize hook pointer"
)

// DevinConfigPath is Devin's native config file (XDG_CONFIG_HOME aware).
func DevinConfigPath() (string, error) {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "devin", "config.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "devin", "config.json"), nil
}

// InstallDevinHooks merges the post-compaction flag hook and the one-shot
// pointer hook into Devin's config.json under the same rules as settings.json:
// only if the file parses, user entries kept, symlink followed, mode kept.
func InstallDevinHooks() (string, bool, error) {
	p, err := DevinConfigPath()
	if err != nil {
		return "", false, err
	}
	_, c1, err := installEventHook(p, "PostCompaction", "", PostCompactionCommand, 10)
	if err != nil {
		return p, false, err
	}
	_, c2, err := installEventHook(p, "UserPromptSubmit", "", PointerCommand, 10)
	return p, c1 || c2, err
}

// InstallDevinPostTool registers the catch-all compression hook (matcher "*",
// ADR 54; devin 3000.15.14 honours updatedToolOutput) in Devin's config.json.
func InstallDevinPostTool() (string, bool, error) {
	p, err := DevinConfigPath()
	if err != nil {
		return "", false, err
	}
	return installCatchAllPostTool(p, DevinPostToolCommand)
}

// ClaudeSettingsPath is where Claude Code reads user settings: $CLAUDE_CONFIG_DIR/settings.json when that
// variable is set and non-empty, else ~/.claude/settings.json (home is the resolved home directory).
func ClaudeSettingsPath(home string) string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return filepath.Join(d, "settings.json")
	}
	return filepath.Join(home, ".claude", "settings.json")
}

// InstallClaudePostTool registers the catch-all compression hook (matcher "*").
func InstallClaudePostTool() (string, bool, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false, err
	}
	return installCatchAllPostTool(ClaudeSettingsPath(home), PostToolCommand)
}

// InstallClaudeSessionStart registers the once-per-session capability check.
func InstallClaudeSessionStart() (string, bool, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false, err
	}
	return installEventHook(ClaudeSettingsPath(home), "SessionStart", "", SessionStartCommand, 10)
}

// installEventHook merges one command hook into settings.json under event,
// leaving every other setting and hook untouched; a second call is a no-op.
func installEventHook(p, event, matcher, command string, timeout int) (string, bool, error) {
	settings := map[string]any{}
	if data, err := os.ReadFile(p); err == nil {
		if err := json.Unmarshal(data, &settings); err != nil {
			return p, false, fmt.Errorf("parse %s: %w (not touching it)", p, err)
		}
	} else if !os.IsNotExist(err) {
		return p, false, err
	}
	hooks, _ := settings["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
	}
	entries, _ := hooks[event].([]any)
	for _, e := range entries {
		if b, _ := json.Marshal(e); strings.Contains(string(b), command) {
			return p, false, nil
		}
	}
	entry := map[string]any{"hooks": []any{map[string]any{"type": "command", "command": command, "timeout": timeout}}}
	if matcher != "" {
		entry["matcher"] = matcher
	}
	hooks[event] = append(entries, entry)
	settings["hooks"] = hooks
	out, err := marshalSettings(settings)
	if err != nil {
		return p, false, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return p, false, err
	}
	return p, true, writeSettings(p, out)
}

// removeLifecycleHooks drops every ctx-optimize lifecycle entry from the
// Claude settings (PostToolUse, SessionStart), keeping all else.
func removeLifecycleHooks(p string) (bool, error) {
	data, err := os.ReadFile(p)
	if err != nil {
		return false, nil
	}
	root := map[string]any{}
	if json.Unmarshal(data, &root) != nil {
		return false, nil
	}
	hooks, _ := root["hooks"].(map[string]any)
	changed := false
	for _, event := range []string{"PostToolUse", "PreToolUse", "SessionStart", "PostCompaction", "UserPromptSubmit"} {
		entries, _ := hooks[event].([]any)
		if len(entries) == 0 {
			continue
		}
		before, _ := json.Marshal(entries)
		kept := dropOurs(entries, lifecyclePrefix)
		if after, _ := json.Marshal(kept); string(before) == string(after) {
			continue
		}
		changed = true
		if len(kept) == 0 {
			delete(hooks, event)
		} else {
			hooks[event] = kept
		}
	}
	if !changed {
		return false, nil
	}
	root["hooks"] = hooks
	out, err := marshalSettings(root)
	if err != nil {
		return false, err
	}
	return true, writeSettings(p, out)
}

func installPromptHook(p, command string) (string, bool, error) {
	settings := map[string]any{}
	if data, err := os.ReadFile(p); err == nil {
		if err := json.Unmarshal(data, &settings); err != nil {
			return p, false, fmt.Errorf("parse %s: %w (not touching it)", p, err)
		}
	} else if !os.IsNotExist(err) {
		return p, false, err
	}
	hooks, _ := settings["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
	}
	entries, _ := hooks["UserPromptSubmit"].([]any)
	for _, e := range entries {
		if b, _ := json.Marshal(e); strings.Contains(string(b), command) {
			return p, false, nil // already installed
		}
	}
	entries = append(entries, map[string]any{
		"hooks": []any{map[string]any{"type": "command", "command": command}},
	})
	hooks["UserPromptSubmit"] = entries
	settings["hooks"] = hooks
	out, err := marshalSettings(settings)
	if err != nil {
		return p, false, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return p, false, err
	}
	return p, true, writeSettings(p, out)
}

// RemoveHooks reverses every hook install: filters ctx-optimize entries out
// of the Claude and Codex hook files (deleting hooks.json if it becomes
// empty) and removes the Copilot hook file. Mirrors graphify's reversible
// uninstall discipline.
func RemoveHooks() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	var removed []string
	claude := []string{ClaudeSettingsPath(home)}
	if p := filepath.Join(home, ".claude", "settings.json"); p != claude[0] {
		claude = append(claude, p) // CLAUDE_CONFIG_DIR is set: clean the home folder too
	}
	for _, p := range append(claude[:len(claude):len(claude)], filepath.Join(home, ".codex", "hooks.json")) {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		root := map[string]any{}
		if json.Unmarshal(data, &root) != nil {
			continue
		}
		hooks, _ := root["hooks"].(map[string]any)
		entries, _ := hooks["UserPromptSubmit"].([]any)
		before, _ := json.Marshal(entries)
		kept := dropOurs(entries, hookCommand)
		if after, _ := json.Marshal(kept); string(before) == string(after) {
			continue
		}
		if len(kept) == 0 {
			delete(hooks, "UserPromptSubmit")
		} else {
			hooks["UserPromptSubmit"] = kept
		}
		if len(hooks) == 0 && strings.HasSuffix(p, "hooks.json") {
			if err := os.Remove(p); err == nil {
				removed = append(removed, p)
			}
			continue
		}
		root["hooks"] = hooks
		out, err := marshalSettings(root)
		if err != nil {
			return removed, err
		}
		if err := writeSettings(p, out); err != nil {
			return removed, err
		}
		removed = append(removed, p)
	}
	for _, p := range claude {
		if ok, err := removeLifecycleHooks(p); err != nil {
			return removed, err
		} else if ok {
			removed = append(removed, p)
		}
	}
	if dp, err := DevinConfigPath(); err == nil {
		if ok, err := removeLifecycleHooks(dp); err != nil {
			return removed, err
		} else if ok {
			removed = append(removed, dp)
		}
	}
	if kp, err := KaryaConfigPath(); err == nil {
		if ok, err := removeLifecycleHooks(kp); err != nil {
			return removed, err
		} else if ok {
			removed = append(removed, kp)
		}
	}
	if p, ok, err := RemoveOpenCodePlugin(); err != nil {
		return removed, err
	} else if ok {
		removed = append(removed, p)
	}
	if p, ok, err := RemoveAgyHooks(); err != nil {
		// an agy file we cannot read is the user's to fix: leave it, remove the rest
		fmt.Fprintf(os.Stderr, "warning: agy hooks not removed: %v\n", err)
	} else if ok {
		removed = append(removed, p)
	}
	cps, err := removeCopilotHookFiles()
	removed = append(removed, cps...)
	if err != nil {
		return removed, err
	}
	return removed, nil
}
