package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/testpin"
)

func openCodeDir(t *testing.T) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), "oc")
	t.Setenv("OPENCODE_CONFIG_DIR", d)
	t.Setenv("PATH", t.TempDir())      // hermetic: never run a real opencode --version
	setProbeTimeout(t, 30*time.Second) // a probe that must succeed never races a loaded machine's clock
	return d
}

func setProbeTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	old := openCodeVersionTimeout
	openCodeVersionTimeout = d
	t.Cleanup(func() { openCodeVersionTimeout = old })
}

func TestOpenCodeConfigDirResolution(t *testing.T) {
	t.Setenv("OPENCODE_CONFIG_DIR", "")
	home, _ := os.UserHomeDir()
	x := filepath.Join(t.TempDir(), "xdg")
	t.Setenv("XDG_CONFIG_HOME", x)
	if d, _ := OpenCodeConfigDir(); d != filepath.Join(x, "opencode") {
		t.Fatalf("XDG fallback: %s", d)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	if d, _ := OpenCodeConfigDir(); d != filepath.Join(home, ".config", "opencode") {
		t.Fatalf("home fallback: %s", d)
	}
	explicit := openCodeDir(t)
	if d, _ := OpenCodeConfigDir(); d != explicit {
		t.Fatalf("explicit: %s", d)
	}
	p, _ := OpenCodePluginPath()
	if p != filepath.Join(explicit, "plugins", "ctx-optimize.js") {
		t.Fatalf("plugin path: %s", p)
	}
	t.Setenv("OPENCODE_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(testpin.Root, "xdg"))
	if p, err := OpenCodePluginPath(); err != nil {
		t.Fatal(err)
	} else {
		testpin.Inside(t, "OpenCodePluginPath", p)
	}
}

func TestOpenCodePluginInstallIsIdempotentAndManaged(t *testing.T) {
	d := openCodeDir(t)
	p, changed, err := InstallOpenCodePlugin()
	if err != nil || !changed {
		t.Fatalf("first install: changed=%v err=%v", changed, err)
	}
	if p != filepath.Join(d, "plugins", "ctx-optimize.js") {
		t.Fatalf("wrong path %s", p)
	}
	b, _ := os.ReadFile(p)
	s := string(b)
	for _, want := range []string{OpenCodePluginMarker, `id: "ctx-optimize"`, `ctx.tool.hook("execute.after"`, "--host", "opencode", "CTX_OPTIMIZE_BIN"} {
		if !strings.Contains(s, want) {
			t.Fatalf("plugin lacks %q", want)
		}
	}
	if _, changed, err := InstallOpenCodePlugin(); err != nil || changed {
		t.Fatalf("second install must be a no-op: changed=%v err=%v", changed, err)
	}
	// an older managed copy is replaced
	if err := os.WriteFile(p, []byte("// "+OpenCodePluginMarker+" v0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, changed, err := InstallOpenCodePlugin(); err != nil || !changed {
		t.Fatalf("an old managed copy must be upgraded: changed=%v err=%v", changed, err)
	}
	if b, _ := os.ReadFile(p); string(b) != string(OpenCodePluginSource()) {
		t.Fatal("upgrade did not write the embedded plugin")
	}
}

func TestOpenCodePluginNeverOverwritesOrRemovesAUserFile(t *testing.T) {
	openCodeDir(t)
	p, _ := OpenCodePluginPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	const mine = "export default { id: 'mine', setup() {} }\n"
	if err := os.WriteFile(p, []byte(mine), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, changed, err := InstallOpenCodePlugin(); err == nil || changed {
		t.Fatalf("must refuse a user file: changed=%v err=%v", changed, err)
	}
	if _, removed, err := RemoveOpenCodePlugin(); err != nil || removed {
		t.Fatalf("must not remove a user file: removed=%v err=%v", removed, err)
	}
	if _, err := RemoveHooks(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != mine {
		t.Fatal("the user's plugin was touched")
	}
}

func TestOpenCodeUninstallRemovesOurPluginOnly(t *testing.T) {
	d := openCodeDir(t)
	p, _, err := InstallOpenCodePlugin()
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(d, "plugins", "klark-agent-state.js")
	if err := os.WriteFile(other, []byte("// not ours\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	removed, err := RemoveHooks()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range removed {
		found = found || r == p
	}
	if !found {
		t.Fatalf("RemoveHooks must report the plugin, got %v", removed)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("our plugin is still there")
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("a neighbouring user plugin was removed")
	}
}

func TestOpenCodeFoundAndHookPlatforms(t *testing.T) {
	d := openCodeDir(t)
	t.Setenv("PATH", t.TempDir()) // no opencode on PATH
	if OpenCodeFound() {
		t.Fatal("nothing present: must not be found")
	}
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if !OpenCodeFound() {
		t.Fatal("the config dir marks the host as present")
	}
	for choice, want := range map[string]bool{"": true, "ALL": true, "CLAUDE": false, "AGENTS": false, "NONE": false} {
		m, err := HookPlatforms(choice)
		if err != nil || m["opencode"] != want {
			t.Fatalf("HookPlatforms(%q)[opencode] = %v, want %v (err %v)", choice, m["opencode"], want, err)
		}
	}
	if dir, err := SkillDirFor("opencode"); err != nil || !strings.Contains(dir, ".claude") {
		t.Fatalf("OpenCode reads ~/.claude/skills: %s %v", dir, err)
	}
}

func fakeOpenCode(t *testing.T, version string) {
	t.Helper()
	bin := t.TempDir()
	script := "#!/bin/sh\necho '" + version + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
}

func TestOpenCodeV1RuntimeIsRefusedWithAClearMessage(t *testing.T) {
	d := openCodeDir(t)
	fakeOpenCode(t, "1.17.5")
	_, changed, err := InstallOpenCodePlugin()
	if err == nil || changed || !strings.Contains(err.Error(), "1.x runtime") || !strings.Contains(err.Error(), "1.17.5") {
		t.Fatalf("a 1.x runtime must be refused clearly: changed=%v err=%v", changed, err)
	}
	if _, err := os.Stat(filepath.Join(d, "plugins", "ctx-optimize.js")); err == nil {
		t.Fatal("nothing may be written for a 1.x runtime")
	}
}

func TestOpenCodeV2OrUnknownRuntimeIsInstalled(t *testing.T) {
	for name, v := range map[string]string{"v2": "opencode v2.3.0", "plain v2": "2.0.1", "no version in output": "garbage"} {
		t.Run(name, func(t *testing.T) {
			openCodeDir(t)
			fakeOpenCode(t, v)
			if _, changed, err := InstallOpenCodePlugin(); err != nil || !changed {
				t.Fatalf("changed=%v err=%v", changed, err)
			}
		})
	}
	t.Run("no binary", func(t *testing.T) {
		openCodeDir(t)
		t.Setenv("PATH", t.TempDir())
		if _, changed, err := InstallOpenCodePlugin(); err != nil || !changed {
			t.Fatalf("a config dir alone must not block the install: changed=%v err=%v", changed, err)
		}
	})
}

// A Homebrew 1.x ahead on PATH must not block the install when the installer's own v2 binary is present.
func TestOpenCodeV2InDotOpencodeBeatsAShadowing1xOnPath(t *testing.T) {
	d := openCodeDir(t)
	fakeOpenCode(t, "1.18.30") // PATH = a dir holding only a 1.x opencode
	home := t.TempDir()
	t.Setenv("HOME", home)
	v2 := filepath.Join(home, ".opencode", "bin")
	if err := os.MkdirAll(v2, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2, "opencode"), []byte("#!/bin/sh\necho opencode v2.3.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if major, raw, ok := OpenCodeMajor(); !ok || major != 2 || !strings.Contains(raw, "2.3.0") {
		t.Fatalf("the highest version must win: %d %q %v", major, raw, ok)
	}
	if _, changed, err := InstallOpenCodePlugin(); err != nil || !changed {
		t.Fatalf("v2 is present: changed=%v err=%v", changed, err)
	}
	if _, err := os.Stat(filepath.Join(d, "plugins", "ctx-optimize.js")); err != nil {
		t.Fatal(err)
	}
}

// A relative PATH entry (or an empty one) must never be executed: exec.LookPath refuses it, and so must the probe.
func TestOpenCodeVersionProbeNeverRunsARelativePathEntry(t *testing.T) {
	openCodeDir(t)
	work := t.TempDir()
	marker := filepath.Join(work, "ran")
	if err := os.MkdirAll(filepath.Join(work, "rel"), 0o755); err != nil {
		t.Fatal(err)
	}
	planted := "#!/bin/sh\ntouch " + marker + "\necho 9.0.0\n"
	if err := os.WriteFile(filepath.Join(work, "rel", "opencode"), []byte(planted), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(work)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", "rel::/usr/bin")
	if major, raw, ok := OpenCodeMajor(); ok {
		t.Fatalf("nothing real is installed, yet a version was reported: %d %q", major, raw)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the planted ./rel/opencode was executed")
	}
}

// A binary that backgrounds a long sleep (holding its stdout open) must not stretch the 3 s cap.
func TestOpenCodeVersionProbeIsCappedEvenWithABackgroundChild(t *testing.T) {
	openCodeDir(t) // generous probe timeout: the result must come from the process ending, not from the cap, so load cannot flip it
	bin := t.TempDir()
	script := "#!/bin/sh\nsleep 60 &\necho opencode v2.3.0\n"
	if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	start := time.Now()
	major, raw, ok := OpenCodeMajor()
	if took := time.Since(start); took > 20*time.Second {
		t.Fatalf("the probe waited for the background sleep: %v", took)
	}
	if !ok || major != 2 || !strings.Contains(raw, "2.3.0") {
		t.Fatalf("the version it printed before the timeout must count: %d %q %v", major, raw, ok)
	}
}

// A binary that hangs without printing anything is killed at the cap (process group included).
func TestOpenCodeVersionProbeKillsAHangingBinaryAtTheCap(t *testing.T) {
	openCodeDir(t)
	setProbeTimeout(t, 600*time.Millisecond)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte("#!/bin/sh\nsleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	start := time.Now()
	if _, _, ok := OpenCodeMajor(); ok {
		t.Fatal("a binary that printed nothing has no version")
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Fatalf("the probe took %v; it must be killed at its cap", took)
	}
}

// A binary that never stops printing is read for 4 KB at most and killed at once (not buffered, not waited for).
func TestOpenCodeVersionProbeReadsAtMost4KBAndKillsAChattyBinary(t *testing.T) {
	openCodeDir(t)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte("#!/bin/sh\nexec yes 1.2.3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	start := time.Now()
	if major, raw, ok := OpenCodeMajor(); ok {
		t.Fatalf("endless output is not a version line: %d %d bytes", major, len(raw))
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("a chatty binary must be killed at the cap, took %v", took)
	}
}

// The refusal message carries the first line of the version text, capped, never the whole output.
func TestOpenCodeV1ErrorCapsTheVersionText(t *testing.T) {
	long := "1.17.5 " + strings.Repeat("x", 5000) + "\nsecond line"
	msg := openCodeV1Error(long).Error()
	if len(msg) > 600 || strings.Contains(msg, "second line") || !strings.Contains(msg, "1.17.5") {
		t.Fatalf("message must show a capped first line only (%d bytes)", len(msg))
	}
}

// DECISION: an opencode whose version cannot be read installs the plugin WITH A WARNING (the plugin does nothing on a
// 1.x runtime); it is not refused and not silent.
func TestOpenCodeUnreadableVersionInstallsWithAWarning(t *testing.T) {
	d := openCodeDir(t)
	setProbeTimeout(t, 500*time.Millisecond)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte("#!/bin/sh\nsleep 12\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	_, changed, warn, err := InstallOpenCodePluginChecked()
	if err != nil || !changed || !strings.Contains(warn, "could not read the version") {
		t.Fatalf("changed=%v warn=%q err=%v", changed, warn, err)
	}
	if _, err := os.Stat(filepath.Join(d, "plugins", "ctx-optimize.js")); err != nil {
		t.Fatal(err)
	}
}
