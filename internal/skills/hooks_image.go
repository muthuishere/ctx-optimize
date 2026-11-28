package skills

import (
	"os"
	"path/filepath"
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
	return installEventHook(filepath.Join(home, ".claude", "settings.json"), "PreToolUse", "Read", PreToolCommand, 15)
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
