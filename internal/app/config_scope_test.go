package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ADR 2026-12-06-config-scope: scope semantics through the real CLI and the real hooks.

func scopeRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	repo := t.TempDir()
	writeRepoAt(t, repo, files)
	return repo
}

func globalCfgPath() string { return filepath.Join(os.Getenv("CTX_OPTIMIZE_STORE"), "config.json") }

// The corrupted-config warning goes to the writer Run was given, not to os.Stderr.
func TestConfigWarningUsesTheStderrWriterPassedToRun(t *testing.T) {
	hostEnv(t)
	os.WriteFile(globalCfgPath(), []byte(`{"compress":{"image_gray":false,"smart_test_run":true}}`), 0o644)
	_, e := runCLI(t, 0, "config")
	if !strings.Contains(e, "warning:") || !strings.Contains(e, "image_gray") {
		t.Fatalf("warning not on the passed stderr: %q", e)
	}
}

func TestSingleKeyReadShowsValueOnStdoutAndSourceOnStderr(t *testing.T) {
	hostEnv(t)
	repo := scopeRepo(t, map[string]string{".ctxoptimize/config.json": "{}"})
	out, e := runCLI(t, 0, "config", "input-compress", "text", "--path", repo)
	if strings.TrimSpace(out) != "off" || !strings.Contains(e, "source: default") {
		t.Fatalf("default: %q / %q", out, e)
	}
	runCLI(t, 0, "config", "input-compress", "text", "on")
	out, e = runCLI(t, 0, "config", "input-compress", "text", "--path", repo)
	if strings.TrimSpace(out) != "on" || !strings.Contains(e, "source: global") {
		t.Fatalf("global: %q / %q", out, e)
	}
	runCLI(t, 0, "config", "input-compress", "text", "off", "--project", "--path", repo)
	out, e = runCLI(t, 0, "config", "input-compress", "text", "--path", repo)
	if strings.TrimSpace(out) != "off" || !strings.Contains(e, "source: project") || !strings.Contains(e, ".ctxoptimize") {
		t.Fatalf("project: %q / %q", out, e)
	}
	// A flagged read is that ONE file: the global file still says on, the project says off.
	if o, _ := runCLI(t, 0, "config", "input-compress", "text", "--global", "--path", repo); strings.TrimSpace(o) != "on" {
		t.Fatalf("--global read: %q", o)
	}
}

func TestUnsetInheritRemovesOnlyThatKeyInThatFile(t *testing.T) {
	hostEnv(t)
	repo := scopeRepo(t, map[string]string{".ctxoptimize/config.json": "{}"})
	runCLI(t, 0, "config", "input-compress", "text", "on")
	runCLI(t, 0, "config", "input-compress", "text", "off", "--project", "--path", repo)
	runCLI(t, 0, "config", "input-compress", "image", "on", "--project", "--path", repo)
	proj := filepath.Join(repo, ".ctxoptimize", "config.json")
	globalBefore := readFileStr(globalCfgPath())
	runCLI(t, 0, "config", "input-compress", "text", "unset", "--project", "--path", repo)
	p := readFileStr(proj)
	if strings.Contains(p, "input_compression") || !strings.Contains(p, "image_compression") {
		t.Fatalf("unset must remove only text from the project file:\n%s", p)
	}
	if readFileStr(globalCfgPath()) != globalBefore {
		t.Fatal("editing the project file changed the global file")
	}
	if o, _ := runCLI(t, 0, "config", "input-compress", "text", "--path", repo); strings.TrimSpace(o) != "on" {
		t.Fatalf("after unset the project inherits global on: %q", o)
	}
	// inherit is a synonym, and works on the global file and on shunt/graph-injection too.
	runCLI(t, 0, "config", "input-compress", "text", "inherit")
	if strings.Contains(readFileStr(globalCfgPath()), "input_compression") {
		t.Fatalf("global unset: %s", readFileStr(globalCfgPath()))
	}
	runCLI(t, 0, "config", "shunt", "on", "--project", "--path", repo)
	if !strings.Contains(readFileStr(proj), "\"shunt_mode\": \"route\"") {
		t.Fatalf("shunt on --project must store compress.shunt_mode=route:\n%s", readFileStr(proj))
	}
	runCLI(t, 0, "config", "shunt", "unset", "--project", "--path", repo)
	if strings.Contains(readFileStr(proj), "shunt_mode") {
		t.Fatalf("shunt unset:\n%s", readFileStr(proj))
	}
}

func TestProjectWriteFromNestedDirGoesToRepoRootAndHookReadsIt(t *testing.T) {
	hostEnv(t)
	repo := scopeRepo(t, map[string]string{"sub/deep/x.txt": "x"})
	os.MkdirAll(filepath.Join(repo, ".git"), 0o755)
	deep := filepath.Join(repo, "sub", "deep")
	runCLI(t, 0, "config", "input-compress", "text", "on", "--project", "--path", deep)
	if _, err := os.Stat(filepath.Join(repo, ".ctxoptimize", "config.json")); err != nil {
		t.Fatalf("the write must land at the repo root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(deep, ".ctxoptimize")); err == nil {
		t.Fatal("the write invented a .ctxoptimize/ in the subdirectory")
	}
	if _, err := os.Stat(globalCfgPath()); err == nil && strings.Contains(readFileStr(globalCfgPath()), "input_compression") {
		t.Fatal("--project touched the global file")
	}
	// The file the write went to is the file the hook reads, from the nested cwd.
	if out := runHookDefault(t, switchPayload(deep), "post-tool"); out == "" {
		t.Fatal("hook from the nested directory did not see the project's on")
	}
}

func TestNestedLinkedWorktreeDoesNotInheritTheMainCheckoutsSwitches(t *testing.T) {
	hostEnv(t)
	main := scopeRepo(t, map[string]string{".ctxoptimize/config.json": `{"input_compression":"on"}`})
	wtGit := filepath.Join(main, ".git", "worktrees", "wt1")
	writeRepoAt(t, wtGit, map[string]string{"commondir": "../..\n"})
	wt := filepath.Join(main, "nested", "wt1")
	writeRepoAt(t, wt, map[string]string{".git": "gitdir: " + wtGit + "\n", "pkg/a.txt": "a"})
	if out := runHookDefault(t, switchPayload(main), "post-tool"); out == "" {
		t.Fatal("control: the main checkout's own on must compress")
	}
	if out := runHookDefault(t, switchPayload(filepath.Join(wt, "pkg")), "post-tool"); out != "" {
		t.Fatalf("a nested linked worktree inherited its parent's config: %.120q", out)
	}
}

func TestCompressDottedKeyProjectNeverWritesGlobal(t *testing.T) {
	hostEnv(t)
	repo := scopeRepo(t, map[string]string{".ctxoptimize/config.json": "{}"})
	runCLI(t, 0, "config", "compress.lines", "5", "--project", "--path", repo)
	if !strings.Contains(readFileStr(filepath.Join(repo, ".ctxoptimize", "config.json")), "\"lines\": 5") {
		t.Fatalf("project file:\n%s", readFileStr(filepath.Join(repo, ".ctxoptimize", "config.json")))
	}
	if b := readFileStr(globalCfgPath()); strings.Contains(b, "lines") {
		t.Fatalf("--project wrote the GLOBAL config: %s", b)
	}
	out, e := runCLI(t, 0, "config", "compress.lines", "--path", repo)
	if strings.TrimSpace(out) != "5" || !strings.Contains(e, "source: project") {
		t.Fatalf("effective read: %q / %q", out, e)
	}
	runCLI(t, 0, "config", "compress.lines", "9") // a flagless set still means global
	if !strings.Contains(readFileStr(globalCfgPath()), "\"lines\": 9") {
		t.Fatalf("global set: %s", readFileStr(globalCfgPath()))
	}
	// A store-wide key refuses --project, as before.
	runCLI(t, 1, "config", "compress.keep_days", "3", "--project", "--path", repo)
}

func TestSettingAProjectOnUnderAllOffExplainsItStaysOff(t *testing.T) {
	hostEnv(t)
	repo := scopeRepo(t, map[string]string{".ctxoptimize/config.json": "{}"})
	runCLI(t, 0, "config", "all", "off")
	out, _ := runCLI(t, 0, "config", "input-compress", "text", "on", "--project", "--path", repo)
	if !strings.Contains(out, "note: effective value stays off") || !strings.Contains(out, "all=off") {
		t.Fatalf("no explanation:\n%s", out)
	}
	list, _ := runCLI(t, 0, "config", "--path", repo)
	if !strings.Contains(list, "input-compress text = off  (all, global)") {
		t.Fatalf("the listing must name the cause:\n%s", list)
	}
}

func TestMachineVetoIsExplainedAndHonouredByTheAuditHook(t *testing.T) {
	hostEnv(t)
	repo := scopeRepo(t, map[string]string{".ctxoptimize/config.json": "{}"})
	runCLI(t, 0, "config", "input-compress", "audit", "off")
	out, _ := runCLI(t, 0, "config", "input-compress", "audit", "on", "--project", "--path", repo)
	if !strings.Contains(out, "machine veto") {
		t.Fatalf("veto not explained:\n%s", out)
	}
	if o, _ := runCLI(t, 0, "config", "input-compress", "audit", "--path", repo); strings.TrimSpace(o) != "off" {
		t.Fatalf("effective audit must stay off: %q", o)
	}
	runCLI(t, 0, "config", "input-compress", "audit", "unset") // the user lifts the veto
	// Lifting the veto is not enough: audit writes, so a repo can only turn it on when the global says on.
	if o, e := runCLI(t, 0, "config", "input-compress", "audit", "--path", repo); strings.TrimSpace(o) != "off" || !strings.Contains(e, "machine setting is not on") {
		t.Fatalf("a project's audit on over an unset global must be ignored with a warning: %q %q", o, e)
	}
	runCLI(t, 0, "config", "input-compress", "audit", "on") // the user turns it on for the machine
	if o, _ := runCLI(t, 0, "config", "input-compress", "audit", "--path", repo); strings.TrimSpace(o) != "on" {
		t.Fatalf("with the global on the project on applies: %q", o)
	}
}

func TestProjectShuntOnDoesNotInstallTheGateHook(t *testing.T) {
	home := hostEnv(t)
	withClaudeDir(t, home)
	repo := scopeRepo(t, map[string]string{".ctxoptimize/config.json": "{}"})
	out, _ := runCLI(t, 0, "config", "shunt", "on", "--project", "--path", repo)
	if b := readFileStr(filepath.Join(home, ".claude", "settings.json")); strings.Contains(b, "hook shunt") {
		t.Fatalf("a project setting installed a machine-wide hook:\n%s", b)
	}
	if !strings.Contains(out, "machine-wide") || !strings.Contains(out, "ctx-optimize config shunt on") {
		t.Fatalf("must say how to install:\n%s", out)
	}
}

func TestAutosyncAndWikiKeys(t *testing.T) {
	hostEnv(t)
	repo := scopeRepo(t, map[string]string{".ctxoptimize/config.json": "{}"})
	runCLI(t, 0, "config", "autosync", "lazy")
	runCLI(t, 0, "config", "autosync", "block", "--project", "--path", repo)
	if o, e := runCLI(t, 0, "config", "autosync", "--path", repo); strings.TrimSpace(o) != "block" || !strings.Contains(e, "source: project") {
		t.Fatalf("autosync effective: %q / %q", o, e)
	}
	runCLI(t, 0, "config", "autosync", "unset", "--project", "--path", repo)
	if o, _ := runCLI(t, 0, "config", "autosync", "--path", repo); strings.TrimSpace(o) != "lazy" {
		t.Fatalf("autosync after unset: %q", o)
	}
	runCLI(t, 1, "config", "autosync", "sometimes")
	runCLI(t, 1, "config", "wiki", "on") // per-repo only
	runCLI(t, 0, "config", "wiki", "on", "--project", "--path", repo)
	if o, _ := runCLI(t, 0, "config", "wiki", "--path", repo); strings.TrimSpace(o) != "on" {
		t.Fatalf("wiki: %q", o)
	}
	list, _ := runCLI(t, 0, "config", "--path", repo)
	if !strings.Contains(list, "wiki = on  (project)") || !strings.Contains(list, "autosync = lazy  (global)") {
		t.Fatalf("listing:\n%s", list)
	}
}

// The graph pointer hooks resolve graph_injection from the PAYLOAD's cwd. The test
// process's own cwd has no .ctxoptimize, so any output proves the payload cwd was used.
func TestGraphInjectionSwitchHonouredFromPayloadCwd(t *testing.T) {
	hostEnv(t)
	repo := scopeRepo(t, map[string]string{"a.go": "package a\n\nfunc Real() {}\n"})
	runCLI(t, 0, "up", "--path", repo)
	payload := `{"hook_event_name":"UserPromptSubmit","cwd":"` + repo + `"}`
	on := runHookRaw(t, payload, "user-prompt")
	if !strings.Contains(on, "ctx-optimize") {
		t.Fatalf("control: the pointer must print by default, got %q", on)
	}
	runCLI(t, 0, "config", "graph-injection", "off", "--project", "--path", repo)
	if out := runHookRaw(t, payload, "user-prompt"); out != "" {
		t.Fatalf("project graph-injection off must silence the user-prompt hook, got %q", out)
	}
	runCLI(t, 0, "config", "graph-injection", "unset", "--project", "--path", repo)
	runCLI(t, 0, "config", "all", "off")
	if out := runHookRaw(t, payload, "user-prompt"); !strings.Contains(out, "ctx-optimize") {
		t.Fatalf("all=off never covered the graph pointer and must not now, got %q", out)
	}
	runCLI(t, 0, "config", "all", "unset")
	runCLI(t, 0, "config", "graph-injection", "off")
	runCLI(t, 0, "config", "graph-injection", "on", "--project", "--path", repo)
	if out := runHookRaw(t, payload, "user-prompt"); !strings.Contains(out, "ctx-optimize") {
		t.Fatalf("a project on beats a global off for the graph pointer, got %q", out)
	}
}
