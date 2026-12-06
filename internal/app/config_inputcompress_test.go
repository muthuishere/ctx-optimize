package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hostEnv points every host config at temp dirs: install and config never
// touch the real ~/.claude or ~/.config/devin.
func hostEnv(t *testing.T) (home string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	// no claude or devin binary is ever found through PATH: a host exists only
	// when the test creates its config dir (CI runners have neither CLI).
	t.Setenv("PATH", t.TempDir())
	return home
}

func withClaudeDir(t *testing.T, home string) {
	t.Helper()
	os.MkdirAll(filepath.Join(home, ".claude"), 0o755)
}

func readFileStr(p string) string { b, _ := os.ReadFile(p); return string(b) }

// ---- the dark default, on every hook path ----

func TestDefaultIsOffOnEveryHookPath(t *testing.T) {
	big := manyLines(900)
	cases := []struct{ name, host, tool, payload string }{
		{"claude bash", "claude", "Bash", claudeBashPayload("go build ./...", big, "", nil)},
		{"claude read", "claude", "Read", toolPayload("Read", map[string]any{"file_path": "/x/a.txt"}, map[string]any{"type": "text", "file": map[string]any{"filePath": "/x/a.txt", "content": big, "numLines": 900, "startLine": 1, "totalLines": 900}}, nil)},
		{"claude mcp", "claude", "mcp", toolPayload("mcp__srv__fetch", map[string]any{}, big, nil)},
		{"devin exec", "devin", "exec", devinPayload("go build ./...", devinWrap(big, "0"), nil)},
	}
	for _, c := range cases {
		root := t.TempDir()
		t.Setenv("CTX_OPTIMIZE_STORE", root)
		cwd := t.TempDir()
		if out := runHookDefault(t, withCwd(c.payload, cwd), "post-tool"); out != "" {
			t.Fatalf("%s: nothing set must pass through, got %.200q", c.name, out)
		}
		rows := disabledRows(t, root)
		if len(rows) != 1 || rows[0]["host"] != c.host || rows[0]["tool"] != c.tool {
			t.Fatalf("%s: want one disabled row, got %v", c.name, rows)
		}
	}
}

func TestDefaultIsOffForImageShrink(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	dir := t.TempDir()
	img := bigPNG(t, dir, "shot.png", 1920, 1080)
	if out := runHookDefault(t, preToolPayload("Read", "file_path", img, dir), "pre-tool"); out != "" {
		t.Fatalf("nothing set: image must pass through: %q", out)
	}
}

func TestStatusShowsSwitchesOffByDefault(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	repo := t.TempDir()
	os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n"), 0o644)
	runCLI(t, 0, "add", repo)
	out, _ := runCLI(t, 0, "status", "--path", repo)
	if !strings.Contains(out, "switches:") || !strings.Contains(out, "input-compress-text=off") || !strings.Contains(out, "off by default") {
		t.Fatalf("status must say compression is off by default:\n%s", out)
	}
}

// ---- install: still installs, never flips, prints the hint ----

func TestInstallCompressPrintsOffHintAndDoesNotFlip(t *testing.T) {
	home := hostEnv(t)
	rc, out, errb := runWithStdin(t, "", "install", "--claude", "--compress")
	if rc != 0 {
		t.Fatalf("rc=%d %s", rc, errb)
	}
	if !strings.Contains(out, "compression is installed but OFF") || !strings.Contains(out, "ctx-optimize config input-compress on") {
		t.Fatalf("missing the off hint:\n%s", out)
	}
	if !strings.Contains(readFileStr(filepath.Join(home, ".claude", "settings.json")), "hook post-tool") {
		t.Fatal("hooks must still be installed")
	}
	if strings.Contains(readFileStr(filepath.Join(os.Getenv("CTX_OPTIMIZE_STORE"), "config.json")), "input_compression") {
		t.Fatal("install must not flip the switch")
	}
}

func TestInstallCompressNoHintOnceOn(t *testing.T) {
	hostEnv(t)
	runCLI(t, 0, "config", "input-compress", "on")
	_, out, _ := runWithStdin(t, "", "install", "--claude", "--compress")
	if strings.Contains(out, "installed but OFF") {
		t.Fatalf("already on, no hint expected:\n%s", out)
	}
}

// The dashboard stashes a custom grayscale menu in compress.image_gray_off while the toggle is
// off; a CLI config write must not delete it (review fix 9).
func TestCLIConfigWriteKeepsTheGrayscaleStash(t *testing.T) {
	hostEnv(t)
	cfg := filepath.Join(os.Getenv("CTX_OPTIMIZE_STORE"), "config.json")
	os.MkdirAll(filepath.Dir(cfg), 0o755)
	os.WriteFile(cfg, []byte(`{"compress":{"image_gray_off":"30,60","lines":10}}`), 0o644)
	runCLI(t, 0, "config", "input-compress", "audit", "on") // a switch write: measurement only, installs nothing
	runCLI(t, 0, "config", "input-compress", "max-lines", "40")
	if got := readFileStr(cfg); !strings.Contains(got, `"image_gray_off": "30,60"`) {
		t.Fatalf("a CLI config write dropped the dashboard's grayscale stash:\n%s", got)
	}
}

func TestCLIConfigWriteSurvivesABoolGrayscaleStash(t *testing.T) {
	hostEnv(t)
	cfg := filepath.Join(os.Getenv("CTX_OPTIMIZE_STORE"), "config.json")
	os.MkdirAll(filepath.Dir(cfg), 0o755)
	os.WriteFile(cfg, []byte(`{"compress":{"image_gray_off":true,"lines":10}}`), 0o644)
	_, errOut := runCLI(t, 0, "config", "input-compress", "max-lines", "40")
	if !strings.Contains(errOut, "image_gray_off") {
		t.Fatalf("must warn on stderr: %q", errOut)
	}
	if got := readFileStr(cfg); !strings.Contains(got, `"max_lines": 40`) {
		t.Fatalf("the write must land:\n%s", got)
	}
}

// ---- the one command ----

func TestConfigInputCompressOnInstallsHooksAndTurnsOn(t *testing.T) {
	home := hostEnv(t)
	withClaudeDir(t, home)
	os.MkdirAll(filepath.Join(home, ".config", "devin"), 0o755)
	out, _ := runCLI(t, 0, "config", "input-compress", "on")
	for _, want := range []string{"input-compress text = on", "input-compress image = on", "claude", "devin"} {
		if !strings.Contains(out, want) {
			t.Fatalf("lacks %q:\n%s", want, out)
		}
	}
	cs := readFileStr(filepath.Join(home, ".claude", "settings.json"))
	if !strings.Contains(cs, "ctx-optimize hook post-tool") || !strings.Contains(cs, "ctx-optimize hook pre-tool") {
		t.Fatalf("claude hooks missing:\n%s", cs)
	}
	if ds := readFileStr(filepath.Join(home, ".config", "devin", "config.json")); !strings.Contains(ds, "hook post-tool") {
		t.Fatalf("devin hooks missing:\n%s", ds)
	}
	// idempotent
	out, _ = runCLI(t, 0, "config", "input-compress", "on")
	if strings.Count(readFileStr(filepath.Join(home, ".claude", "settings.json")), "ctx-optimize hook post-tool") != 1 || !strings.Contains(out, "already installed") {
		t.Fatalf("not idempotent:\n%s", out)
	}
	// audited
	if a := readFileStr(filepath.Join(os.Getenv("CTX_OPTIMIZE_STORE"), "audit.ndjson")); !strings.Contains(a, "config.hooks claude") {
		t.Fatalf("hook install not audited: %s", a)
	}
	// and the hook now compresses
	if out := runHookDefault(t, switchPayload(t.TempDir()), "post-tool"); !strings.Contains(out, "updatedToolOutput") {
		t.Fatalf("on must compress: %q", out)
	}
}

func TestConfigInputCompressOffKeepsHooksAsPassThrough(t *testing.T) {
	home := hostEnv(t)
	withClaudeDir(t, home)
	runCLI(t, 0, "config", "input-compress", "on")
	out, _ := runCLI(t, 0, "config", "input-compress", "off")
	if !strings.Contains(out, "pass through") {
		t.Fatalf("off must say hooks stay: %s", out)
	}
	if !strings.Contains(readFileStr(filepath.Join(home, ".claude", "settings.json")), "hook post-tool") {
		t.Fatal("hooks must stay installed")
	}
	if out := runHookDefault(t, switchPayload(t.TempDir()), "post-tool"); out != "" {
		t.Fatalf("off must pass through: %q", out)
	}
	if len(disabledRows(t, os.Getenv("CTX_OPTIMIZE_STORE"))) != 1 {
		t.Fatal("no disabled row")
	}
}

func TestConfigInputCompressTextAndImageAreIndependent(t *testing.T) {
	hostEnv(t)
	runCLI(t, 0, "config", "input-compress", "image", "on")
	if o, _ := runCLI(t, 0, "config", "input-compress", "text"); strings.TrimSpace(o) != "off" {
		t.Fatalf("text: %q", o)
	}
	if o, _ := runCLI(t, 0, "config", "input-compress", "image"); strings.TrimSpace(o) != "on" {
		t.Fatalf("image: %q", o)
	}
	if out := runHookDefault(t, switchPayload(t.TempDir()), "post-tool"); out != "" {
		t.Fatalf("text still off: %q", out)
	}
}

// A project setting never edits the machine-wide host config (ADR 2026-12-06-config-scope, 6):
// it prints what a global on would install and the command that does it.
func TestConfigInputCompressProjectOnDoesNotInstallHooks(t *testing.T) {
	home := hostEnv(t)
	withClaudeDir(t, home)
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, ".ctxoptimize"), 0o755)
	os.WriteFile(filepath.Join(repo, ".ctxoptimize", "config.json"), []byte("{}\n"), 0o644)
	out, _ := runCLI(t, 0, "config", "input-compress", "on", "--project", "--path", repo)
	if strings.Contains(readFileStr(filepath.Join(home, ".claude", "settings.json")), "hook post-tool") {
		t.Fatal("hooks are machine-wide: --project must not install them")
	}
	if !strings.Contains(out, "machine-wide") || !strings.Contains(out, "ctx-optimize config input-compress on") {
		t.Fatalf("--project on must say what a global on installs and how: %q", out)
	}
	if !strings.Contains(readFileStr(filepath.Join(repo, ".ctxoptimize", "config.json")), "input_compression") {
		t.Fatal("project file not written")
	}
	if strings.Contains(readFileStr(filepath.Join(os.Getenv("CTX_OPTIMIZE_STORE"), "config.json")), "input_compression") {
		t.Fatal("--project must not touch the global file")
	}
	if out := runHookDefault(t, switchPayload(repo), "post-tool"); !strings.Contains(out, "updatedToolOutput") {
		t.Fatalf("on in this repo: %q", out)
	}
	if out := runHookDefault(t, switchPayload(t.TempDir()), "post-tool"); out != "" {
		t.Fatalf("every other repo passes through: %q", out)
	}
}

func TestConfigInputCompressHonoursHooksNone(t *testing.T) {
	home := hostEnv(t)
	runCLI(t, 0, "config", "hooks", "NONE")
	out, _ := runCLI(t, 0, "config", "input-compress", "on")
	if !strings.Contains(out, "hooks = NONE") || !strings.Contains(out, "install --claude --compress") {
		t.Fatalf("must say it wrote nothing and print the manual command:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "settings.json")); err == nil {
		t.Fatal("hooks=NONE must not write hook files")
	}
}

func TestPlainConfigIsReadOnly(t *testing.T) {
	home := hostEnv(t)
	runCLI(t, 0, "config")
	runCLI(t, 0, "config", "input-compress")
	runCLI(t, 0, "config", "input-compress", "text")
	if _, err := os.Stat(filepath.Join(home, ".claude")); err == nil {
		t.Fatal("a read created host files")
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("CTX_OPTIMIZE_STORE"), "config.json")); err == nil {
		t.Fatal("a read wrote the global config")
	}
}

// ---- words, scopes, tuning ----

func TestConfigInputCompressBadWordListsValidOnes(t *testing.T) {
	hostEnv(t)
	_, e := runCLI(t, 1, "config", "input-compress", "txt", "on")
	for _, w := range []string{"on", "off", "text", "image", "max-lines", "image-max-edge"} {
		if !strings.Contains(e, w) {
			t.Fatalf("error must list %q: %s", w, e)
		}
	}
}

func TestConfigInputCompressScopes(t *testing.T) {
	hostEnv(t)
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, ".ctxoptimize"), 0o755)
	os.WriteFile(filepath.Join(repo, ".ctxoptimize", "config.json"), []byte("{}\n"), 0o644)
	root := os.Getenv("CTX_OPTIMIZE_STORE")
	// default is global
	runCLI(t, 0, "config", "input-compress", "text", "on", "--path", repo)
	if !strings.Contains(readFileStr(filepath.Join(root, "config.json")), "input_compression") {
		t.Fatal("default must write the global file")
	}
	// explicit --global is the same
	runCLI(t, 0, "config", "input-compress", "image", "on", "--global", "--path", repo)
	if !strings.Contains(readFileStr(filepath.Join(root, "config.json")), "image_compression") {
		t.Fatal("--global must write the global file")
	}
	// --project overrides, and reads are scoped
	runCLI(t, 0, "config", "input-compress", "text", "off", "--project", "--path", repo)
	if o, _ := runCLI(t, 0, "config", "input-compress", "text", "--path", repo); strings.TrimSpace(o) != "off" {
		t.Fatalf("effective: project beats global: %q", o)
	}
	if o, _ := runCLI(t, 0, "config", "input-compress", "text", "--global", "--path", repo); strings.TrimSpace(o) != "on" {
		t.Fatalf("--global read shows only the global file: %q", o)
	}
	if o, _ := runCLI(t, 0, "config", "input-compress", "image", "--project", "--path", repo); strings.TrimSpace(o) != "unset" {
		t.Fatalf("--project read shows only the project file: %q", o)
	}
	// both flags
	_, e := runCLI(t, 1, "config", "input-compress", "on", "--project", "--global", "--path", repo)
	if !strings.Contains(e, "mutually exclusive") {
		t.Fatalf("both flags: %q", e)
	}
	if _, e := runCLI(t, 1, "config", "input-compress", "keep-days", "50", "--project", "--path", repo); !strings.Contains(e, "global") {
		t.Fatalf("store-wide tuning is global only: %q", e)
	}
}

func TestConfigInputCompressTuningKeysAndDottedBackCompat(t *testing.T) {
	hostEnv(t)
	runCLI(t, 0, "config", "input-compress", "max-lines", "60")
	if o, _ := runCLI(t, 0, "config", "compress.max_lines"); strings.TrimSpace(o) != "60" {
		t.Fatalf("dotted read: %q", o)
	}
	runCLI(t, 0, "config", "compress.max_lines", "70") // the released dotted form keeps working
	if o, _ := runCLI(t, 0, "config", "input-compress", "max-lines"); strings.TrimSpace(o) != "70" {
		t.Fatalf("hyphen read: %q", o)
	}
	if _, e := runCLI(t, 1, "config", "input-compress", "max-lines", "-3"); !strings.Contains(e, "whole number") {
		t.Fatalf("same validation: %q", e)
	}
	b, _ := os.ReadFile(filepath.Join(os.Getenv("CTX_OPTIMIZE_STORE"), "audit.ndjson"))
	if !strings.Contains(string(b), "config.set compress.max_lines=60") {
		t.Fatalf("tuning set not audited: %s", b)
	}
}

// One table feeds help, the bare listing, the error and the accepted words.
func TestInputCompressTableAgrees(t *testing.T) {
	hostEnv(t)
	out, _ := runCLI(t, 0, "config", "input-compress")
	help := usageText()
	if !strings.Contains(out, "ctx-optimize usage --compress") || !strings.Contains(out, "ctx-optimize status") {
		t.Fatalf("no results pointer:\n%s", out)
	}
	for _, k := range tuningKeys {
		if !strings.Contains(out, "input-compress "+k.word) {
			t.Errorf("no-arg output lacks %s", k.word)
		}
		if !strings.Contains(help, k.word) {
			t.Errorf("help lacks %s", k.word)
		}
		if _, e := runCLI(t, 1, "config", "input-compress", "zzz"); !strings.Contains(e, k.word) {
			t.Errorf("error lacks %s", k.word)
		}
		args := []string{"config", "input-compress", k.word}
		if o, _ := runCLI(t, 0, args...); strings.TrimSpace(o) == "" {
			t.Errorf("%s not readable", k.word)
		}
	}
	for _, f := range []string{"--project", "--global"} {
		if !strings.Contains(out, f) || !strings.Contains(help, f) {
			t.Errorf("%s missing from usage/help", f)
		}
	}
}

// ---- CLAUDE_CONFIG_DIR ----

func TestClaudeConfigDirIsHonoured(t *testing.T) {
	home := hostEnv(t)
	dir := filepath.Join(t.TempDir(), "claude-cfg")
	os.MkdirAll(dir, 0o755)
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	out, _ := runCLI(t, 0, "config", "input-compress", "on")
	if strings.Contains(out, "claude   host not found") {
		t.Fatalf("claude host must be found through CLAUDE_CONFIG_DIR:\n%s", out)
	}
	if !strings.Contains(readFileStr(filepath.Join(dir, "settings.json")), "hook post-tool") {
		t.Fatalf("hooks must land in CLAUDE_CONFIG_DIR/settings.json:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude")); err == nil {
		t.Fatal("HOME/.claude must not be created when CLAUDE_CONFIG_DIR is set")
	}
	if a := readFileStr(filepath.Join(os.Getenv("CTX_OPTIMIZE_STORE"), "audit.ndjson")); !strings.Contains(a, "claude-cfg") {
		t.Fatalf("audit target must be the settings file in the custom dir: %s", a)
	}
	// the manual path and uninstall use the same place
	rc, _, errb := runWithStdin(t, "", "install", "--claude", "--compress")
	if rc != 0 || errb != "" && strings.Contains(errb, "settings") {
		t.Fatalf("install: %d %s", rc, errb)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "settings.json")); err == nil {
		t.Fatal("install wrote HOME/.claude/settings.json although CLAUDE_CONFIG_DIR is set")
	}
	if rc, _, _ := runWithStdin(t, "", "uninstall"); rc != 0 {
		t.Fatal("uninstall failed")
	}
	if strings.Contains(readFileStr(filepath.Join(dir, "settings.json")), "ctx-optimize hook post-tool") {
		t.Fatal("uninstall must clean CLAUDE_CONFIG_DIR/settings.json")
	}
}

func TestClaudeConfigDirUnsetKeepsHomeClaude(t *testing.T) {
	home := hostEnv(t)
	withClaudeDir(t, home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	runCLI(t, 0, "config", "input-compress", "on")
	if !strings.Contains(readFileStr(filepath.Join(home, ".claude", "settings.json")), "hook post-tool") {
		t.Fatal("unset: hooks go to HOME/.claude/settings.json as before")
	}
}

// ---- echo words and per-repo tuning ----

func TestTuningEchoesTheNewWord(t *testing.T) {
	hostEnv(t)
	o, _ := runCLI(t, 0, "config", "input-compress", "max-lines", "60")
	if strings.TrimSpace(o) != "input-compress max-lines = 60" {
		t.Fatalf("echo: %q", o)
	}
	o, _ = runCLI(t, 0, "config", "input-compress", "smart-listing", "off")
	if strings.TrimSpace(o) != "input-compress smart-listing = false" {
		t.Fatalf("smart echo: %q", o)
	}
	o, _ = runCLI(t, 0, "config", "compress.max_lines", "61") // the old dotted form keeps its own echo
	if strings.TrimSpace(o) != "compress.max_lines = 61" {
		t.Fatalf("dotted echo: %q", o)
	}
}

func TestTuningProjectBeatsGlobalAndHookUsesIt(t *testing.T) {
	hostEnv(t)
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, ".ctxoptimize"), 0o755)
	os.WriteFile(filepath.Join(repo, ".ctxoptimize", "config.json"), []byte("{}\n"), 0o644)
	runCLI(t, 0, "config", "input-compress", "on")
	runCLI(t, 0, "config", "input-compress", "lines", "40")
	o, _ := runCLI(t, 0, "config", "input-compress", "lines", "5000", "--project", "--path", repo)
	if !strings.Contains(o, "input-compress lines") || !strings.Contains(o, "project") {
		t.Fatalf("project echo: %q", o)
	}
	if v, _ := runCLI(t, 0, "config", "input-compress", "lines", "--path", repo); strings.TrimSpace(v) != "5000" {
		t.Fatalf("effective: project beats global: %q", v)
	}
	if v, _ := runCLI(t, 0, "config", "input-compress", "lines", "--global", "--path", repo); strings.TrimSpace(v) != "40" {
		t.Fatalf("--global read: %q", v)
	}
	if v, _ := runCLI(t, 0, "config", "input-compress", "lines", "--project", "--path", repo); strings.TrimSpace(v) != "5000" {
		t.Fatalf("--project read: %q", v)
	}
	if !strings.Contains(readFileStr(filepath.Join(repo, ".ctxoptimize", "config.json")), "\"lines\": 5000") {
		t.Fatal("not stored in the project file")
	}
	// 600 lines: the repo's 5000 lets it pass whole; elsewhere the global 40 compresses it
	if out := runHookDefault(t, switchPayload(repo), "post-tool"); out != "" {
		t.Fatalf("project lines=5000 must let 600 lines through: %.120q", out)
	}
	if out := runHookDefault(t, switchPayload(t.TempDir()), "post-tool"); !strings.Contains(out, "updatedToolOutput") {
		t.Fatalf("outside the repo the global lines=40 applies: %.120q", out)
	}
	// a project edit leaves the rest of the project file intact
	if !strings.Contains(readFileStr(filepath.Join(repo, ".ctxoptimize", "config.json")), "compress") {
		t.Fatal("compress block missing")
	}
}

func TestTuningStoreWideWordsStayGlobalOnly(t *testing.T) {
	hostEnv(t)
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, ".ctxoptimize"), 0o755)
	os.WriteFile(filepath.Join(repo, ".ctxoptimize", "config.json"), []byte("{}\n"), 0o644)
	for _, w := range []string{"keep-days", "max-store-mb"} {
		if _, e := runCLI(t, 1, "config", "input-compress", w, "3", "--project", "--path", repo); !strings.Contains(e, "store-wide") || !strings.Contains(e, "--global") {
			t.Fatalf("%s: %q", w, e)
		}
	}
	out, _ := runCLI(t, 0, "config", "input-compress", "--path", repo)
	if !strings.Contains(out, "repo") || !strings.Contains(out, "machine") {
		t.Fatalf("no-arg output must say which words are repo vs machine:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "input-compress keep-days") && !strings.Contains(line, "machine") || strings.Contains(line, "input-compress max-lines") && !strings.Contains(line, "repo") {
			t.Fatalf("wrong scope label: %s", line)
		}
	}
}

// ---- how a Claude host is found: on PATH, OR its resolved config dir exists ----

func fakeClaudeOnPath(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\n"), 0o755)
	t.Setenv("PATH", bin)
}

func TestClaudeFoundOnPathOnly(t *testing.T) {
	home := hostEnv(t)
	fakeClaudeOnPath(t)
	out, _ := runCLI(t, 0, "config", "input-compress", "on")
	if strings.Contains(out, "claude   host not found") {
		t.Fatalf("claude on PATH must be found:\n%s", out)
	}
	if !strings.Contains(readFileStr(filepath.Join(home, ".claude", "settings.json")), "hook post-tool") {
		t.Fatal("hooks must land in HOME/.claude/settings.json")
	}
}

func TestClaudeFoundByConfigDirOnly(t *testing.T) {
	home := hostEnv(t)
	withClaudeDir(t, home)
	out, _ := runCLI(t, 0, "config", "input-compress", "on")
	if strings.Contains(out, "claude   host not found") {
		t.Fatalf("an existing HOME/.claude must be found without claude on PATH:\n%s", out)
	}
	if !strings.Contains(readFileStr(filepath.Join(home, ".claude", "settings.json")), "hook post-tool") {
		t.Fatal("hooks missing")
	}
}

func TestClaudeNotFoundSkipsButSwitchIsOn(t *testing.T) {
	home := hostEnv(t)
	out, _ := runCLI(t, 0, "config", "input-compress", "on")
	if !strings.Contains(out, "claude   host not found — skipped") || !strings.Contains(out, "devin    host not found — skipped") {
		t.Fatalf("both hosts must be skipped:\n%s", out)
	}
	if o, _ := runCLI(t, 0, "config", "input-compress", "text"); strings.TrimSpace(o) != "on" {
		t.Fatalf("the switch must still be on: %q", o)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude")); err == nil {
		t.Fatal("a missing host must not be created")
	}
}
