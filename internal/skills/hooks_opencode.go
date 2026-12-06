package skills

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// OpenCode host adapter (ADR 2026-12-06-opencode-host). OpenCode v2 has no
// command-hook file: its extension point is a plugin module whose setup()
// registers ctx.tool.hook("execute.after", ...). We write ONE embedded plugin
// that carries no logic: it pipes each completed call to
// "ctx-optimize hook post-tool|pre-tool --host opencode" and applies the reply.

//go:embed opencode_plugin.js
var openCodePlugin []byte

// OpenCodePluginMarker identifies the file as ours so install never overwrites a
// user's plugin of the same name and uninstall never removes one.
const OpenCodePluginMarker = "ctx-optimize:managed:opencode-plugin"

// OpenCodeConfigDir is OpenCode's config directory: $OPENCODE_CONFIG_DIR, else
// $XDG_CONFIG_HOME/opencode, else ~/.config/opencode (all three strings are in
// the v2.3.0 binary).
func OpenCodeConfigDir() (string, error) {
	if d := os.Getenv("OPENCODE_CONFIG_DIR"); d != "" {
		return d, nil
	}
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "opencode"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "opencode"), nil
}

// OpenCodePluginPath is where the plugin lives: OpenCode loads every .js/.ts
// file in <config>/plugins (and plugin) at startup.
func OpenCodePluginPath() (string, error) {
	d, err := OpenCodeConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "plugins", "ctx-optimize.js"), nil
}

// OpenCodeFound reports whether OpenCode is on this machine: on PATH, the
// installer's own ~/.opencode/bin, or its config directory.
func OpenCodeFound() bool {
	if OnPath("opencode") {
		return true
	}
	if home, err := os.UserHomeDir(); err == nil {
		if _, err := os.Stat(filepath.Join(home, ".opencode", "bin", "opencode")); err == nil {
			return true
		}
	}
	d, err := OpenCodeConfigDir()
	if err != nil {
		return false
	}
	st, err := os.Stat(d)
	return err == nil && st.IsDir()
}

// OpenCodePluginSource is the embedded plugin text (for tests and doc checks).
func OpenCodePluginSource() []byte { return append([]byte(nil), openCodePlugin...) }

// InstallOpenCodePlugin writes the plugin. Idempotent: identical content is a
// no-op, an older managed copy is replaced, a file without our marker is never
// touched (the user's own plugin of that name).
func InstallOpenCodePlugin() (string, bool, error) {
	p, err := OpenCodePluginPath()
	if err != nil {
		return "", false, err
	}
	old, err := os.ReadFile(p)
	switch {
	case err == nil:
		if !strings.Contains(string(old), OpenCodePluginMarker) {
			return p, false, fmt.Errorf("%s exists and is not managed by ctx-optimize; leaving it alone", p)
		}
		if string(old) == string(openCodePlugin) {
			return p, false, nil
		}
	case !os.IsNotExist(err):
		return p, false, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return p, false, err
	}
	return p, true, writeSettings(p, openCodePlugin)
}

// RemoveOpenCodePlugin deletes the plugin when it is ours. Reports whether it removed one.
func RemoveOpenCodePlugin() (string, bool, error) {
	p, err := OpenCodePluginPath()
	if err != nil {
		return "", false, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return p, false, nil
	}
	if !strings.Contains(string(b), OpenCodePluginMarker) {
		return p, false, nil
	}
	if err := os.Remove(p); err != nil {
		return p, false, err
	}
	return p, true, nil
}
