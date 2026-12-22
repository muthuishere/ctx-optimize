package app

import (
	"strings"
	"testing"
)

// A bare name defined in two packages is refused by every single-target verb, on the index path too.
func TestSameNameDefinitionsAreRefused(t *testing.T) {
	repo := gatheredRepo(t, map[string]string{
		"go.mod": "module example.com/r\n\ngo 1.22\n",
		"a/a.go": "package a\n\nfunc Parse() {}\n\nfunc Use() { Parse() }\n\nfunc Only() {}\n",
		"b/b.go": "package b\n\nfunc Parse() {}\n",
		// non-test beats test, as for member names
		"a/a_test.go": "package a\n\nfunc Only2() {}\n",
		"c/c.go":      "package c\n\nfunc Only2() {}\n",
	})
	for _, args := range [][]string{{"card"}, {"change-plan"}, {"affected"}, {"affected", "--kind", "function"}, {"explain"}} {
		cmd := append([]string{args[0], "Parse", "--path", repo}, args[1:]...)
		out, errOut := runCLI(t, 1, cmd...)
		if all := out + errOut; !strings.Contains(all, `"Parse" names several definitions`) ||
			!strings.Contains(all, "a/a.go::Parse") || !strings.Contains(all, "b/b.go::Parse") {
			t.Errorf("%v:\n%s", args, all)
		}
		if out, _ := runCLI(t, 0, append(cmd, "--fuzzy")...); args[0] != "explain" && !strings.Contains(out, "Use") && !strings.Contains(out, "a/a.go") {
			t.Errorf("%v --fuzzy must take the first:\n%s", args, out)
		}
	}
	if out, _ := runCLI(t, 0, "card", "Only2", "--path", repo); !strings.Contains(out, "c/c.go") {
		t.Errorf("non-test must win:\n%s", out)
	}
	runCLI(t, 0, "card", "a/a.go::Parse", "--path", repo)
}

// A qualified name in two files is refused like a bare one; path does not offer a flag it rejects; verify never
// says ok to the first of several.
func TestSameQualifiedNamePathAndVerify(t *testing.T) {
	repo := gatheredRepo(t, map[string]string{
		"a/c.ts": "export class Client { get() {} }\nexport function only() {}\n",
		"b/c.ts": "export class Client { get() {} }\n",
	})
	refused := func(args ...string) string {
		out, errOut := runCLI(t, 1, append(args, "--path", repo)...)
		all := out + errOut
		if !strings.Contains(all, "several definitions") || !strings.Contains(all, "a/c.ts::Client.get") || !strings.Contains(all, "b/c.ts::Client.get") {
			t.Errorf("%v:\n%s", args, all)
		}
		return all
	}
	for _, verb := range []string{"card", "change-plan", "affected"} {
		refused(verb, "Client.get")
	}
	if all := refused("path", "Client.get", "only"); strings.Contains(all, "--fuzzy") {
		t.Errorf("path rejects --fuzzy, so must not offer it:\n%s", all)
	}
	if all := refused("verify", "Client.get"); !strings.Contains(all, "ambiguous") {
		t.Errorf("verify verdict:\n%s", all)
	}
	runCLI(t, 0, "verify", "a/c.ts::Client.get", "--path", repo)
}

// The asked letter case hides the others: "Parse" is not "parse".
func TestSameNameAskedCaseWins(t *testing.T) {
	repo := gatheredRepo(t, map[string]string{
		"go.mod": "module example.com/r\n\ngo 1.22\n",
		"a/a.go": "package a\n\nfunc parse() {}\n",
		"b/b.go": "package b\n\nfunc Parse() {}\n",
	})
	for asked, file := range map[string]string{"Parse": "b/b.go", "parse": "a/a.go"} {
		if out, _ := runCLI(t, 0, "card", asked, "--path", repo); !strings.Contains(out, file) {
			t.Errorf("%s:\n%s", asked, out)
		}
	}
}
