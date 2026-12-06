package skills

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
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

// OpenCodeBinary is the opencode executable: PATH first, then the installer's own ~/.opencode/bin.
func OpenCodeBinary() string {
	if p, err := exec.LookPath("opencode"); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil {
		p := filepath.Join(home, ".opencode", "bin", "opencode")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

var openCodeVersionRE = regexp.MustCompile(`v?(\d+)\.(\d+)\.(\d+)`)

// openCodeCandidates lists the opencode executables worth asking for a version: what exec.LookPath
// resolves (it refuses a relative PATH entry, so a planted ./opencode is never run) and the installer's
// own ~/.opencode/bin/opencode (a Homebrew 1.x can shadow the v2 binary on PATH). Only absolute paths.
func openCodeCandidates() []string {
	var out []string
	add := func(p string) {
		if !filepath.IsAbs(p) {
			return
		}
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			for _, q := range out {
				if q == p {
					return
				}
			}
			out = append(out, p)
		}
	}
	if p, err := exec.LookPath("opencode"); err == nil {
		add(p)
	}
	if home, err := os.UserHomeDir(); err == nil {
		add(filepath.Join(home, ".opencode", "bin", "opencode"))
	}
	return out
}

// openCodeVersionTimeout caps one `opencode --version` probe, including a background child that holds its stdout.
const openCodeVersionTimeout = 3 * time.Second

// OpenCodeMajor runs `opencode --version` (3 s cap each, whole process group killed on timeout) on each
// candidate and returns the HIGHEST major, so a 1.x that shadows a v2 binary on PATH does not block the
// install. ok is false when there is no binary or no output has a version; the plugin is then
// installed (a config directory alone is not evidence of a 1.x runtime). The decision is documented in
// docs/hooks.md: this adapter supports the v2 plugin API only and REFUSES a 1.x-only machine.
func OpenCodeMajor() (major int, raw string, ok bool) {
	for _, bin := range openCodeCandidates() {
		ctx, cancel := context.WithTimeout(context.Background(), openCodeVersionTimeout)
		cmd := exec.CommandContext(ctx, bin, "--version")
		ownProcessGroup(cmd)
		out, err := cmd.Output()
		timedOut := ctx.Err() != nil
		cancel()
		if err != nil && !timedOut && !errors.Is(err, exec.ErrWaitDelay) { // a failing binary says nothing; a timeout or a lingering child still leaves the version it printed first
			continue
		}
		r := strings.TrimSpace(string(out))
		m := openCodeVersionRE.FindStringSubmatch(r)
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		if !ok || n > major {
			major, raw, ok = n, r, true
		}
	}
	return major, raw, ok
}

// ErrOpenCodeV1 is returned when the installed OpenCode is a 1.x runtime.
func openCodeV1Error(raw string) error {
	return fmt.Errorf("OpenCode %s is a 1.x runtime: it loads plugins as an object of tool.execute.* hooks, while this plugin uses the v2 API (ctx.tool.hook); not installed. Upgrade OpenCode to 2.x, or see docs/hooks.md#opencode-adr-2026-12-06-opencode-host", raw)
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
	if major, raw, ok := OpenCodeMajor(); ok && major < 2 {
		return p, false, openCodeV1Error(raw)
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
