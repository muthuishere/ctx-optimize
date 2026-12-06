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

func trustFixture(t *testing.T) (repo, marker string) {
	t.Helper()
	trustBypass = false
	t.Cleanup(func() { trustBypass = true })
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
	trustBypass = false
	t.Cleanup(func() { trustBypass = true })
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
