package skills

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// Image-shrink hook installs (ADR 55): a PreToolUse hook on the host's file-read
// tool. Kept in its own file, on top of installEventHook, so hooks.go
// changes by one word (the uninstall event list).

// PreToolCommand is the shared PreToolUse command (image shrink today).
const PreToolCommand = "ctx-optimize hook pre-tool"

// InstallClaudePreToolImage registers the image hook on Claude Code's Read tool.
func InstallClaudePreToolImage() (string, bool, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false, err
	}
	p := filepath.Join(home, ".claude", "settings.json")
	moved, err := upgradePreToolMatcher(p)
	if err != nil {
		return p, false, err
	}
	p, changed, err := installEventHook(p, "PreToolUse", ClaudeImageMatcher, PreToolCommand, 15)
	return p, changed || moved, err
}

// ClaudeImageMatcher is Claude's matcher for the image hook. Devin also runs
// the hooks in ~/.claude/settings.json but matches case-sensitively, so its
// tool "read" needs the lowercase alternative: with only the Claude hooks
// installed Devin still shrinks (ADR 2026-11-28-image-status). With Devin's
// own entry installed too, the --host devin guard keeps it to one decision.
const ClaudeImageMatcher = "Read|read"

// upgradePreToolMatcher rewrites an older "Read" matcher on our PreToolUse
// entry to ClaudeImageMatcher. No file, no entry, or any other matcher: untouched.
func upgradePreToolMatcher(p string) (bool, error) {
	data, err := os.ReadFile(p)
	if err != nil {
		return false, nil
	}
	settings := map[string]any{}
	if json.Unmarshal(data, &settings) != nil {
		return false, nil
	}
	hooks, _ := settings["hooks"].(map[string]any)
	entries, _ := hooks["PreToolUse"].([]any)
	moved := false
	for _, e := range entries {
		g, _ := e.(map[string]any)
		if g == nil || g["matcher"] != "Read" {
			continue
		}
		if b, _ := json.Marshal(g["hooks"]); strings.Contains(string(b), PreToolCommand) {
			g["matcher"] = ClaudeImageMatcher
			moved = true
		}
	}
	if !moved {
		return false, nil
	}
	out, err := marshalSettings(settings)
	if err != nil {
		return false, err
	}
	return true, writeSettings(p, out)
}

// InstallDevinPreToolImage registers it on Devin's "read" tool (the name verified on
// 3000.15.14); the binary still passes anything that is not an image read through.
func InstallDevinPreToolImage() (string, bool, error) {
	p, err := DevinConfigPath()
	if err != nil {
		return "", false, err
	}
	return installEventHookExact(p, "PreToolUse", "read", PreToolCommand, DevinPreToolCommand, 15)
}
