package app

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ADR 2026-12-06-config-scope, 10: repo-declared commands run only for an approved repo.

const trustBatch = `{"producer":"mark","nodes":[{"id":"mark://x","label":"markx","kind":"topic","file_type":"messaging","source":"mark://x"}],"edges":[]}`

// trustAll turns the test-only trust bypass on or off for ONE test. It is off by default: a
// test that is about something else and gathers a fixture with adapters or a pull opts in with
// trustAll(t, true); nothing global can hide a missing trust gate.
func trustAll(t *testing.T, on bool) {
	t.Helper()
	old := trustBypass
	trustBypass = on
	t.Cleanup(func() { trustBypass = old })
}

func trustFixture(t *testing.T) (repo, marker string) {
	t.Helper()
	trustAll(t, false)
	hostEnv(t)
	t.Setenv("PATH", "/bin:/usr/bin") // the adapter and the pull run through sh; hostEnv hid every host CLI
	repo = t.TempDir()
	marker = filepath.Join(t.TempDir(), "ran")
	writeRepoAt(t, repo, map[string]string{
		"a.go":                       "package a\n\nfunc Real() {}\n",
		".ctxoptimize/config.json":   `{"name":"trustme","remote":{"pull":"touch '` + marker + `.pull'; exit 1"}}`,
		".ctxoptimize/adapters/m.sh": "touch '" + marker + ".adapter'\necho '" + trustBatch + "'\n",
	})
	return repo, marker
}

// moduleTrustFixture is a two-module repo whose services/api module ships an adapter.
func moduleTrustFixture(t *testing.T) (repo, marker string) {
	t.Helper()
	trustAll(t, false)
	hostEnv(t)
	t.Setenv("PATH", "/bin:/usr/bin")
	repo = t.TempDir()
	marker = filepath.Join(t.TempDir(), "ran")
	writeRepoAt(t, repo, map[string]string{
		".ctxoptimize/config.json":                   `{"name":"mono","modules":[{"path":"services/api"},{"path":"services/worker"}]}`,
		"services/api/a.go":                          "package api\n\nfunc Api() {}\n",
		"services/worker/w.go":                       "package worker\n\nfunc Work() {}\n",
		"services/api/.ctxoptimize/adapters/m.sh":    "touch '" + marker + ".api'\necho '" + trustBatch + "'\n",
		"services/worker/.ctxoptimize/adapters/w.sh": "touch '" + marker + ".worker'\necho '" + trustBatch + "'\n",
	})
	return repo, marker
}

func TestUpWithoutTrustSkipsModuleAdapters(t *testing.T) {
	repo, marker := moduleTrustFixture(t)
	out, _ := runCLI(t, 0, "up", "--path", repo)
	if exists(marker+".api") || exists(marker+".worker") {
		t.Fatalf("a module adapter ran without approval:\n%s", out)
	}
	if !strings.Contains(out, "untrusted") {
		t.Fatalf("must say what was skipped:\n%s", out)
	}
}

func TestUpTrustApprovesModuleAdapters(t *testing.T) {
	repo, marker := moduleTrustFixture(t)
	runCLI(t, 0, "up", "--path", repo, "--trust")
	if !exists(marker+".api") || !exists(marker+".worker") {
		t.Fatal("up --trust must approve and run module adapters too")
	}
	os.Remove(marker + ".api")
	runCLI(t, 0, "add", "--path", filepath.Join(repo, "services/api"), "--force")
	if !exists(marker + ".api") {
		t.Fatal("an approved module's adapter must run on a later plain add")
	}
}

func TestTrustVerbCoversModules(t *testing.T) {
	repo, marker := moduleTrustFixture(t)
	if out, _ := runCLI(t, 0, "trust", "--path", repo); strings.Contains(out, "nothing to trust") || !strings.Contains(out, "services/api") {
		t.Fatalf("trust at the root must list and approve the module adapters:\n%s", out)
	}
	runCLI(t, 0, "up", "--path", repo)
	if !exists(marker+".api") || !exists(marker+".worker") {
		t.Fatal("modules approved by the trust verb must run")
	}
}

func TestTrustVerbInsideOneModuleApprovesOnlyThatModule(t *testing.T) {
	repo, marker := moduleTrustFixture(t)
	out, _ := runCLI(t, 0, "trust", "--path", filepath.Join(repo, "services/api"))
	if strings.Contains(out, "nothing to trust") || strings.Contains(out, "services/worker") {
		t.Fatalf("only the asked module:\n%s", out)
	}
	runCLI(t, 0, "up", "--path", repo)
	if !exists(marker+".api") || exists(marker+".worker") {
		t.Fatalf("api approved, worker not: api=%v worker=%v", exists(marker+".api"), exists(marker+".worker"))
	}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestUpSkipsUntrustedPullAndAdaptersButStillBuildsTheGraph(t *testing.T) {
	repo, marker := trustFixture(t)
	out, _ := runCLI(t, 0, "up", "--path", repo)
	if exists(marker+".pull") || exists(marker+".adapter") {
		t.Fatalf("a repo command ran without approval:\n%s", out)
	}
	if !strings.Contains(out, "untrusted") || !strings.Contains(out, "ctx-optimize trust") {
		t.Fatalf("must say what was skipped and how to approve:\n%s", out)
	}
	if q, _ := runCLI(t, 0, "query", "Real", "--path", repo); !strings.Contains(q, "Real") {
		t.Fatalf("the code graph must still build:\n%s", q)
	}
}

// adapters run executes the same repo scripts as up, so it needs the same approval.
func TestAdaptersRunIsGatedLikeUp(t *testing.T) {
	repo, marker := trustFixture(t)
	_, errOut := runCLI(t, 1, "adapters", "run", "--path", repo)
	if exists(marker+".adapter") || !strings.Contains(errOut, "untrusted") || !strings.Contains(errOut, "ask the user to run: ctx-optimize trust") {
		t.Fatalf("must refuse and say how to approve:\n%s", errOut)
	}
	runCLI(t, 0, "adapters", "run", "--path", repo, "--trust")
	if !exists(marker + ".adapter") {
		t.Fatal("adapters run --trust must approve and run")
	}
	os.Remove(marker + ".adapter")
	runCLI(t, 0, "adapters", "run", "--path", repo)
	if !exists(marker + ".adapter") {
		t.Fatal("an approved repo's adapters run without a flag")
	}
	// A changed script is untrusted again.
	os.Remove(marker + ".adapter")
	script := filepath.Join(repo, ".ctxoptimize", "adapters", "m.sh")
	os.WriteFile(script, []byte("touch '"+marker+".adapter'\n# edited\necho '"+trustBatch+"'\n"), 0o755)
	runCLI(t, 1, "adapters", "run", "--path", repo)
	if exists(marker + ".adapter") {
		t.Fatal("an edited adapter ran on an old approval")
	}
}

func TestTrustFlagApprovesAndRuns(t *testing.T) {
	repo, marker := trustFixture(t)
	runCLI(t, 0, "up", "--path", repo, "--trust")
	if !exists(marker+".pull") || !exists(marker+".adapter") {
		t.Fatal("--trust must approve and run the declared commands")
	}
	if st, _ := runCLI(t, 0, "trust", "--status", "--path", repo); !strings.Contains(st, ": trusted") {
		t.Fatalf("status:\n%s", st)
	}
	// The approval is recorded once: a later plain run needs no flag.
	os.Remove(marker + ".adapter")
	runCLI(t, 0, "add", "--path", repo)
	if !exists(marker + ".adapter") {
		t.Fatal("an approved repo's adapter must run on add")
	}
}

func TestTrustVerbApprovesRevokesAndAChangedScriptIsUntrustedAgain(t *testing.T) {
	repo, marker := trustFixture(t)
	runCLI(t, 0, "trust", "--path", repo)
	runCLI(t, 0, "add", "--path", repo)
	if !exists(marker + ".adapter") {
		t.Fatal("trusted adapter did not run")
	}
	// Editing the script changes the hash: untrusted again.
	os.Remove(marker + ".adapter")
	script := filepath.Join(repo, ".ctxoptimize", "adapters", "m.sh")
	os.WriteFile(script, []byte("touch '"+marker+".adapter'\n# changed\necho '"+trustBatch+"'\n"), 0o755)
	out, _ := runCLI(t, 0, "add", "--path", repo, "--force")
	if exists(marker+".adapter") || !strings.Contains(out, "untrusted") {
		t.Fatalf("a changed adapter script must not run on an old approval:\n%s", out)
	}
	if st, _ := runCLI(t, 0, "trust", "--status", "--path", repo); !strings.Contains(st, "changed since you approved") {
		t.Fatalf("status must say it changed:\n%s", st)
	}
	runCLI(t, 0, "trust", "--path", repo)
	runCLI(t, 0, "trust", "--revoke", "--path", repo)
	if st, _ := runCLI(t, 0, "trust", "--status", "--path", repo); !strings.Contains(st, ": untrusted") {
		t.Fatalf("revoke:\n%s", st)
	}
}

func TestTrustPromptOnATerminalApprovesOnYes(t *testing.T) {
	repo, marker := trustFixture(t)
	asked := 0
	old := trustPrompt
	// A prompt that answers yes approves once; a terminal is the only place the real one asks.
	trustPrompt = func(stdout io.Writer, dir string, lines []string) bool { asked++; return true }
	t.Cleanup(func() { trustPrompt = old })
	runCLI(t, 0, "up", "--path", repo)
	if asked != 1 || !exists(marker+".adapter") {
		t.Fatalf("asked %d times, adapter ran=%v (want one prompt, then run)", asked, exists(marker+".adapter"))
	}
}

// The real prompt asks only on a terminal: /dev/null is a character device but not a terminal
// (the old ModeCharDevice check would have printed the question into an agent's output).
func TestTrustPromptNeverAsksWithoutATerminal(t *testing.T) {
	devnull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer devnull.Close()
	old := os.Stdin
	os.Stdin = devnull
	defer func() { os.Stdin = old }()
	var out strings.Builder
	if trustPrompt(&out, "/repo", []string{"remote.pull: make pull"}) || out.Len() != 0 {
		t.Fatalf("a prompt without a terminal must stay silent and answer no, wrote %q", out.String())
	}
}

func TestUntrustedNoticeDoesNotAdvertiseTrustFlagToAnAgent(t *testing.T) {
	repo, _ := trustFixture(t)
	out, _ := runCLI(t, 0, "up", "--path", repo)
	if strings.Contains(out, "--trust") || !strings.Contains(out, "ask the user to run: ctx-optimize trust") {
		t.Fatalf("the skipped notice is read by agents:\n%s", out)
	}
}

func TestSessionStartHintNamesTheTrustStepAndNeverRuns(t *testing.T) {
	repo, marker := trustFixture(t)
	t.Chdir(repo)
	out := runHookRaw(t, `{"hook_event_name":"SessionStart"}`, "session-start")
	if !strings.Contains(out, "ctx-optimize trust") || !strings.Contains(out, "do not approve on the user's behalf") {
		t.Fatalf("hint must name the trust step: %q", out)
	}
	if exists(marker+".pull") || exists(marker+".adapter") {
		t.Fatal("a hook ran a repo command")
	}
}

func TestReposDeclaringNothingAreUnaffected(t *testing.T) {
	trustAll(t, false)
	hostEnv(t)
	repo := scopeRepo(t, map[string]string{"a.go": "package a\n\nfunc Real() {}\n"})
	out, _ := runCLI(t, 0, "up", "--path", repo)
	if strings.Contains(out, "untrusted") {
		t.Fatalf("nothing declared, nothing to approve:\n%s", out)
	}
	if o, _ := runCLI(t, 0, "trust", "--path", repo); !strings.Contains(o, "nothing to trust") {
		t.Fatalf("trust: %q", o)
	}
}
