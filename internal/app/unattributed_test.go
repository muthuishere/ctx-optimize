package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func gatheredRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	repo := t.TempDir()
	for name, src := range files {
		p := filepath.Join(repo, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runCLI(t, 0, "add", repo, "--path", repo)
	return repo
}

// A test file reached on a fact and also holding an unattributed site is listed once, as certain.
func TestChangePlanListsACertainTestFileOnce(t *testing.T) {
	repo := gatheredRepo(t, map[string]string{
		"go.mod":      "module example.com/r\n\ngo 1.22\n",
		"a/a.go":      "package a\n\nfunc Parse(s string) string { return s }\n\nfunc Use() string { return Parse(\"x\") }\n",
		"a/a_test.go": "package a\n\nimport \"testing\"\n\nfunc TestParse(t *testing.T) { Parse(\"y\") }\n\nfunc TestUse(t *testing.T) { Use() }\n",
		"b/b.go":      "package b\n\nfunc Parse(s string) string { return s }\n",
		"b/b_test.go": "package b\n\nimport \"testing\"\n\nfunc TestParseB(t *testing.T) { Parse(\"z\") }\n",
	})
	for _, verb := range []string{"change-plan", "affected"} {
		out, _ := runCLI(t, 0, verb, "a/a.go::Parse", "--path", repo)
		if !strings.Contains(out, "TestUse") || !strings.Contains(out, "NOT confirmed): b/b_test.go\n") {
			t.Errorf("%s:\n%s", verb, out)
		}
	}
}

// Calls to a bound TS function are not tracked: "none reachable" would be a claim the graph cannot make.
func TestChangePlanUntrackedCallersAreNeverNone(t *testing.T) {
	// With the import the test file itself is reached; without it nothing is. Both must say INCOMPLETE.
	for _, head := range []string{"import { parse } from \"./p\"\n", ""} {
		repo := gatheredRepo(t, map[string]string{
			"src/p.ts":      "export const parse = (s: string) => s\n",
			"src/p.test.ts": head + "function checks() { parse(\"x\") }\n",
		})
		out, _ := runCLI(t, 0, "change-plan", "src/p.ts::parse", "--path", repo)
		if !strings.Contains(out, "tests to run: INCOMPLETE: callers of this kind of function are not all tracked\n  confirm: grep -rn '\\bparse\\b' .") ||
			strings.Contains(out, "none reachable") {
			t.Errorf("import %q:\n%s", head, out)
		}
	}
}

// The reported repro: two packages define Parse, so calls to it are unattributed. change-plan and affected
// must say so and never claim there are no tests.
func TestChangePlanAndAffectedSayUnattributed(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	repo := t.TempDir()
	for name, src := range map[string]string{
		"go.mod":      "module example.com/r\n\ngo 1.22\n",
		"a/a.go":      "package a\n\nfunc Parse(s string) string { return s }\n\nfunc Use() string { return Parse(\"x\") }\n\nfunc Only() {}\n\nfunc Lonely() {}\n",
		"a/a_test.go": "package a\n\nimport \"testing\"\n\nfunc TestParse(t *testing.T) { Parse(\"y\") }\n\nfunc TestOnly(t *testing.T) { Only() }\n",
		"b/b.go":      "package b\n\nfunc Parse(s string) string { return s }\n",
		"b/b_test.go": "package b\n\nimport \"testing\"\n\nfunc TestParseB(t *testing.T) { Parse(\"z\") }\n",
	} {
		p := filepath.Join(repo, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runCLI(t, 0, "add", repo, "--path", repo)
	run := func(args ...string) string {
		out, _ := runCLI(t, 0, append(args, "--path", repo)...)
		return out
	}
	has := func(out string, wants ...string) {
		t.Helper()
		for _, w := range wants {
			if !strings.Contains(out, w) {
				t.Errorf("missing %q in:\n%s", w, out)
			}
		}
	}
	const notice = "unattributed callers: 2 — the name is defined more than once"
	const possible = "tests to run: INCOMPLETE — possible tests (unattributed call sites, NOT confirmed): a/a_test.go, b/b_test.go"

	has(run("card", "a/a.go::Parse"), notice)
	plan := run("change-plan", "a/a.go::Parse")
	has(plan, notice, possible)
	if strings.Contains(plan, "none reachable") || strings.Contains(plan, "tests to run (") {
		t.Errorf("an unattributed site must be neither 'none' nor certain:\n%s", plan)
	}
	has(run("affected", "a/a.go::Parse"), notice, possible)                       // index path
	has(run("affected", "a/a.go::Parse", "--kind", "function"), notice, possible) // full-load path
	for _, verb := range []string{"change-plan", "affected"} {
		has(run(verb, "a/a.go::Parse", "--json"), `"ambiguous_callers": 2`, `"tests_incomplete": true`, `"b/b_test.go"`)
	}
	has(run("change-plan", "a/a.go::Parse", "--include-ambiguous"), "(a/a_test.go)  ? AMBIGUOUS: possible, not confirmed")

	// A unique name: nothing new is said.
	for _, args := range [][]string{{"change-plan", "a/a.go::Only"}, {"change-plan", "a/a.go::Lonely"}, {"affected", "a/a.go::Only"}} {
		for _, out := range []string{run(args...), run(append(args, "--json")...)} {
			if strings.Contains(out, "unattributed") || strings.Contains(out, "INCOMPLETE") {
				t.Errorf("%v should be unchanged:\n%s", args, out)
			}
		}
	}
	has(run("change-plan", "a/a.go::Only"), "tests to run (2):", "TestOnly  (a/a_test.go)")
	has(run("change-plan", "a/a.go::Lonely"), "tests to run: none reachable in the graph — check conventions outside this module")
}
