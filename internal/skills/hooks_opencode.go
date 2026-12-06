package skills

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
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

// openCodeVersionTimeout caps one `opencode --version` probe, including a background child that holds its
// stdout. A variable so tests do not depend on wall-clock speed.
var openCodeVersionTimeout = 3 * time.Second

// SetOpenCodeProbeTimeout changes the probe cap and returns a function that restores it. For tests, which must not
// depend on how fast a loaded machine starts a process.
func SetOpenCodeProbeTimeout(d time.Duration) (restore func()) {
	old := openCodeVersionTimeout
	openCodeVersionTimeout = d
	return func() { openCodeVersionTimeout = old }
}

// openCodeVersionMaxBytes is all of a probe's stdout that is ever read: a real version line is a few bytes.
const openCodeVersionMaxBytes = 4096

// probeVersion runs `bin --version` and returns what it printed first (at most openCodeVersionMaxBytes), or
// ok=false when it failed, printed more than the cap (not a version line), or printed nothing in time.
// stdout goes to our own pipe, so a background child holding it cannot stall us: when the command ends (or the
// cap or the timeout hits) the whole process group is killed, which closes the pipe.
func probeVersion(bin string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), openCodeVersionTimeout)
	defer cancel()
	pr, pw, err := os.Pipe()
	if err != nil {
		return "", false
	}
	defer pr.Close()
	cmd := exec.CommandContext(ctx, bin, "--version")
	cmd.Stdout = pw
	ownProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		pw.Close()
		return "", false
	}
	pw.Close()
	type res struct {
		b        []byte
		overflow bool
	}
	got := make(chan res, 1)
	go func() {
		b, _ := io.ReadAll(io.LimitReader(pr, openCodeVersionMaxBytes+1))
		over := len(b) > openCodeVersionMaxBytes
		if over {
			cancel() // chatty binary: stop it now (kills the group)
		}
		got <- res{b, over}
	}()
	werr := cmd.Wait()
	timedOut := ctx.Err() != nil
	killGroup(cmd) // a background child may still hold the pipe
	r := <-got
	if r.overflow || (werr != nil && !timedOut && !errors.Is(werr, exec.ErrWaitDelay)) {
		return "", false // a failing or chatty binary says nothing; a timeout or a lingering child keeps what it printed first
	}
	return strings.TrimSpace(string(r.b)), true
}

// OpenCodeMajor runs `opencode --version` on each candidate and returns the HIGHEST major, so a 1.x that
// shadows a v2 binary on PATH does not block the install. ok is false when there is no binary or no probe
// produced a version. DECISION (documented in docs/hooks.md): an unknown version installs the plugin
// with a warning, because the plugin does nothing on a 1.x runtime (it checks for ctx.tool.hook); only a
// machine whose HIGHEST version is below 2 is refused.
func OpenCodeMajor() (major int, raw string, ok bool) {
	for _, bin := range openCodeCandidates() {
		r, good := probeVersion(bin)
		if !good {
			continue
		}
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

// ErrOpenCodeV1 is returned when the installed OpenCode is a 1.x runtime. The version text in the message is
// the first line only, capped.
func openCodeV1Error(raw string) error {
	if i := strings.IndexAny(raw, "\r\n"); i >= 0 {
		raw = raw[:i]
	}
	if len(raw) > 40 {
		raw = raw[:40] + "..."
	}
	return fmt.Errorf("OpenCode %s is a 1.x runtime: it loads plugins as an object of tool.execute.* hooks, while this plugin uses the v2 API (ctx.tool.hook); not installed. Upgrade OpenCode to 2.x, or see docs/hooks.md#opencode-adr-2026-12-06-opencode-host", raw)
}

// OpenCodePluginSource is the embedded plugin text (for tests and doc checks).
func OpenCodePluginSource() []byte { return append([]byte(nil), openCodePlugin...) }

// InstallOpenCodePlugin writes the plugin. Idempotent: identical content is a
// no-op, an older managed copy is replaced, a file without our marker is never
// touched (the user's own plugin of that name).
func InstallOpenCodePlugin() (string, bool, error) {
	p, changed, _, err := InstallOpenCodePluginChecked()
	return p, changed, err
}

// InstallOpenCodePluginChecked is InstallOpenCodePlugin plus a warning when an opencode binary exists but its
// version could not be read (timed out, failed, or printed no version): the plugin is installed anyway, because it
// does nothing on a 1.x runtime, and the caller says so.
func InstallOpenCodePluginChecked() (path string, changed bool, warn string, err error) {
	p, err := OpenCodePluginPath()
	if err != nil {
		return "", false, "", err
	}
	major, raw, ok := OpenCodeMajor()
	if ok && major < 2 {
		return p, false, "", openCodeV1Error(raw)
	}
	if !ok {
		if c := openCodeCandidates(); len(c) > 0 {
			warn = "could not read the version of " + c[0] + " (timed out or no version printed): plugin installed anyway; it does nothing on a 1.x runtime"
		}
	}
	path, changed, err = writeOpenCodePlugin(p)
	return path, changed, warn, err
}

func writeOpenCodePlugin(p string) (string, bool, error) {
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
