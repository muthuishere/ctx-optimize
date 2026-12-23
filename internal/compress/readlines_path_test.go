package compress

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ADR 2026-12-23-fewer-calls item 3a: a source path is refused as "not a saved output",
// relative or absolute; a saved output that is gone is still "not found".
func TestOpenSaysASourcePathIsNotASavedOutput(t *testing.T) {
	root := t.TempDir()
	if _, err := SaveSidecar(root, "a\nb\n", "", 1, 64); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "main.go")
	if err := os.WriteFile(src, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"internal/app/app.go", "main.go", src, filepath.Join(filepath.Dir(src), "gone.go")} {
		_, err := Open(root, p)
		if err == nil || !strings.Contains(err.Error(), "not a saved output") || !strings.Contains(err.Error(), "Original:") {
			t.Errorf("%s: %v", p, err)
		}
	}
	for _, p := range []string{"0000000000000000.txt", filepath.Join(Dir(root), "0000000000000000.txt")} {
		if _, err := Open(root, p); err == nil || !strings.Contains(err.Error(), "artifact not found") {
			t.Errorf("%s: %v", p, err)
		}
	}
	if got, err := Open(root, PathFor(root, "a\nb\n")); err != nil || got != "a\nb\n" {
		t.Errorf("saved output: %q %v", got, err)
	}
}
