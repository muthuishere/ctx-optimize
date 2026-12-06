package host

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// TraceHooker is implemented by an adapter whose host has a command-hook system the trace can
// record from. InstallTraceHooks adds, beside any hooks a setup already installed, a hook per
// lifecycle event that runs cmd(event) (a recorder that stores the payload and prints nothing, so
// it never changes a decision). It returns the events it registered.
type TraceHooker interface {
	InstallTraceHooks(e *Env, cmd func(event string) string) ([]string, error)
}

// toolEvents get a match-all matcher in Claude-format files.
var toolEvents = map[string]bool{"PreToolUse": true, "PostToolUse": true, "PostToolUseFailure": true}

// mergeClaudeFormat appends one command hook per event to a Claude-format hooks file
// ({"hooks":{Event:[{matcher?,hooks:[{type:"command",command}]}]}}), keeping what is there.
func mergeClaudeFormat(path string, events []string, cmd func(string) string) ([]string, error) {
	doc := map[string]any{}
	if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
		if err := json.Unmarshal(b, &doc); err != nil {
			return nil, err
		}
	}
	hooks, _ := doc["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
	}
	for _, ev := range events {
		entry := map[string]any{"hooks": []any{map[string]any{"type": "command", "command": cmd(ev)}}}
		if toolEvents[ev] {
			entry["matcher"] = "*"
		}
		list, _ := hooks[ev].([]any)
		hooks[ev] = append(list, entry)
	}
	doc["hooks"] = hooks
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	b, _ := json.MarshalIndent(doc, "", "  ")
	return events, os.WriteFile(path, b, 0o644)
}

// Claude Code hook events (2.1.x).
var claudeTraceEvents = []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PostToolUseFailure",
	"SubagentStart", "SubagentStop", "Stop", "SessionEnd"}

func (Claude) InstallTraceHooks(e *Env, cmd func(string) string) ([]string, error) {
	return mergeClaudeFormat(filepath.Join(e.ClaudeDir, "settings.json"), claudeTraceEvents, cmd)
}

// Codex reads Claude-format hooks from CODEX_HOME/hooks.json (trust bypassed by the launch flag).
func (Codex) InstallTraceHooks(e *Env, cmd func(string) string) ([]string, error) {
	return mergeClaudeFormat(filepath.Join(e.CodexHome, "hooks.json"), []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "Stop"}, cmd)
}

// Grok reads Claude-format hook files from ~/.grok/hooks/*.json; a headless -p run trusts them.
func (Grok) InstallTraceHooks(e *Env, cmd func(string) string) ([]string, error) {
	return mergeClaudeFormat(filepath.Join(e.Home, ".grok", "hooks", "ctxe2e-trace.json"), []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PostToolUseFailure", "SubagentStart", "SubagentStop", "Stop"}, cmd)
}

// Copilot reads user-level hook files from COPILOT_HOME/hooks/<name>.json (its own format).
func (Copilot) InstallTraceHooks(e *Env, cmd func(string) string) ([]string, error) {
	events := []string{"sessionStart", "userPromptSubmitted", "preToolUse", "postToolUse", "errorOccurred", "sessionEnd"}
	hooks := map[string]any{}
	for _, ev := range events {
		hooks[ev] = []any{map[string]any{"type": "command", "bash": cmd(ev), "timeoutSec": 10}}
	}
	b, _ := json.MarshalIndent(map[string]any{"version": 1, "hooks": hooks}, "", "  ")
	dir := filepath.Join(e.CopilotHome, "hooks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return events, os.WriteFile(filepath.Join(dir, "ctxe2e-trace.json"), b, 0o644)
}
