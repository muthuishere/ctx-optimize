package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// card, affected and change-plan answer a name the same way (ADR
// 2026-12-22-bare-member-name-resolve).
func TestResolutionIsConsistentAcrossVerbs(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	src := "package m\n\ntype Box struct{}\n\nfunc (b Box) Open() {}\n\nfunc addTwo() { Box{}.Open() }\n"
	if err := os.WriteFile(filepath.Join(repo, "m.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	runCLI(t, 0, "add", repo, "--path", repo)
	for _, verb := range []string{"card", "affected", "change-plan"} {
		out, _ := runCLI(t, 0, verb, "Open", "--path", repo)
		if !strings.Contains(out, "[resolved via member-name → m.go::Box.Open]") {
			t.Errorf("%s Open: %s", verb, out)
		}
		// A missing identifier: exit 1, candidates, and nothing on stdout.
		out, errOut := runCLI(t, 1, verb, "addOne", "--path", repo)
		if out != "" || !strings.Contains(errOut, `no node matching "addOne"`) || !strings.Contains(errOut, "m.go::addTwo") {
			t.Errorf("%s addOne: stdout=%q stderr=%q", verb, out, errOut)
		}
		out, _ = runCLI(t, 0, verb, "addOne", "--fuzzy", "--path", repo)
		if !strings.Contains(out, "[resolved via fuzzy → m.go::addTwo]") {
			t.Errorf("%s addOne --fuzzy: %s", verb, out)
		}
	}
}
