package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An upgraded extractor must re-gather an unchanged tree, exactly once.
func TestExtractorVersionBumpRegathersOnce(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n\nfunc A() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runCLI(t, 0, "init", "--path", repo)
	runCLI(t, 0, "add", "--path", repo)
	skipped := func() bool {
		out, _ := runCLI(t, 0, "add", "--path", repo)
		return strings.Contains(out, "unchanged — source tree matches")
	}
	if !skipped() {
		t.Fatal("same extractor, same tree: want a skip")
	}
	old := extractorVersion
	t.Cleanup(func() { extractorVersion = old })
	extractorVersion = old + 1
	if skipped() {
		t.Fatal("newer extractor: the unchanged tree must be re-gathered")
	}
	if !skipped() {
		t.Fatal("the re-gather must happen once, not on every run")
	}
}
