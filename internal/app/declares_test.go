package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Muthu's decision 2026-12-06 (no trust system): up, add and adapters run run what the repo
// declares when the USER types them, as in v0.20.0; an agent is simply never told to.

const declBatch = `{"producer":"mark","nodes":[{"id":"mark://x","label":"markx","kind":"topic","file_type":"messaging","source":"mark://x"}],"edges":[]}`

func declaringRepo(t *testing.T) (repo, marker string) {
	t.Helper()
	hostEnv(t)
	t.Setenv("PATH", "/bin:/usr/bin")
	repo = t.TempDir()
	marker = filepath.Join(t.TempDir(), "ran")
	writeRepoAt(t, repo, map[string]string{
		"a.go":                       "package a\n\nfunc Real() {}\n",
		".ctxoptimize/config.json":   `{"name":"declares","remote":{"pull":"touch '` + marker + `.pull'; exit 1"}}`,
		".ctxoptimize/adapters/m.sh": "touch '" + marker + ".adapter'\necho '" + declBatch + "'\n",
	})
	return repo, marker
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestUpAndAddAndAdaptersRunExecuteDeclaredCommandsWithoutAnyApproval(t *testing.T) {
	repo, marker := declaringRepo(t)
	runCLI(t, 0, "up", "--path", repo)
	if !exists(marker+".pull") || !exists(marker+".adapter") {
		t.Fatal("up must run the declared pull and adapter, as in v0.20.0")
	}
	os.Remove(marker + ".adapter")
	runCLI(t, 0, "add", "--path", repo, "--force")
	if !exists(marker + ".adapter") {
		t.Fatal("add must run the declared adapter")
	}
	os.Remove(marker + ".adapter")
	runCLI(t, 0, "adapters", "run", "--path", repo)
	if !exists(marker + ".adapter") {
		t.Fatal("adapters run must run the declared adapter")
	}
}

func TestThereIsNoTrustVerbOrFlag(t *testing.T) {
	repo, _ := declaringRepo(t)
	runCLI(t, 2, "trust", "--path", repo)
	runCLI(t, 2, "up", "--path", repo, "--trust")
}

// The session-start hint is read by the agent: with commands declared it must not tell it to run up.
func TestSessionStartHintNeverTellsAnAgentToRunUpWhenTheRepoDeclaresCommands(t *testing.T) {
	repo, marker := declaringRepo(t)
	t.Chdir(repo)
	out := runHookRaw(t, `{"hook_event_name":"SessionStart"}`, "session-start")
	if strings.Contains(out, "Run `ctx-optimize up`") || !strings.Contains(out, "do not run") || !strings.Contains(out, "tell the user") {
		t.Fatalf("the hint must hand the decision to the user: %q", out)
	}
	if exists(marker+".pull") || exists(marker+".adapter") {
		t.Fatal("a hook ran a repo command")
	}
}

func TestSessionStartHintIsUnchangedForARepoWithoutCommands(t *testing.T) {
	hostEnv(t)
	repo := scopeRepo(t, map[string]string{"a.go": "package a\n\nfunc Real() {}\n", ".ctxoptimize/config.json": `{"name":"plain"}`})
	t.Chdir(repo)
	out := runHookRaw(t, `{"hook_event_name":"SessionStart"}`, "session-start")
	if !strings.Contains(out, "Run `ctx-optimize up` once") {
		t.Fatalf("a repo without commands keeps today's hint: %q", out)
	}
}

// status and fresh are read by agents: with commands declared they say "ask the user", never "run".
func TestStatusAndFreshAskTheUserToRerunWhenTheRepoDeclaresCommands(t *testing.T) {
	repo, _ := declaringRepo(t)
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q")
	git("add", "-A")
	git("commit", "-q", "-m", "one")
	runCLI(t, 0, "up", "--path", repo)
	os.WriteFile(filepath.Join(repo, "b.go"), []byte("package a\n\nfunc More() {}\n"), 0o644)
	git("add", "-A")
	git("commit", "-q", "-m", "two")
	out, _ := runCLI(t, 0, "status", "--path", repo)
	if !strings.Contains(out, "STALE") {
		t.Fatalf("the fixture must be stale:\n%s", out)
	}
	if !strings.Contains(out, "ask the user to run: ctx-optimize add .") || strings.Contains(out, "; run: ctx-optimize") {
		t.Fatalf("status must hand the re-run to the user:\n%s", out)
	}
	var fresh, errb strings.Builder
	if rc := Run([]string{"fresh", "--path", repo}, &fresh, &errb); rc != 1 || !strings.Contains(fresh.String(), "ask the user to run") {
		t.Fatalf("fresh: rc=%d %q", rc, fresh.String())
	}
}

func TestDeclaresCommands(t *testing.T) {
	cases := map[string]map[string]string{
		"pull":    {".ctxoptimize/config.json": `{"remote":{"pull":"make pull"}}`},
		"source":  {".ctxoptimize/config.json": `{"sources":["PG_URL"]}`},
		"adapter": {".ctxoptimize/adapters/x.sh": "echo"},
		"decl":    {".ctxoptimize/config.json": `{"adapters":[{"name":"x","run":"node x.js"}]}`},
	}
	for name, files := range cases {
		dir := t.TempDir()
		writeRepoAt(t, dir, files)
		if !declaresCommands(dir) {
			t.Errorf("%s: must count as declaring commands", name)
		}
	}
	dir := t.TempDir()
	writeRepoAt(t, dir, map[string]string{".ctxoptimize/config.json": `{"name":"x","wiki":true}`})
	if declaresCommands(dir) {
		t.Error("a config with no commands declares none")
	}
}
