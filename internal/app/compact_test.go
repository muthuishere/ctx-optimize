package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMaybeCompactStartsAtMostOnceAnHourAndNotOnANewStore(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	var started int
	old := startCompact
	startCompact = func(string) { started++ }
	t.Cleanup(func() { startCompact = old })

	maybeCompact("") // no artifacts folder: nothing is created
	if _, err := os.Stat(filepath.Join(root, "artifacts")); !os.IsNotExist(err) {
		t.Fatal("a hook created a folder")
	}
	marker := filepath.Join(root, "artifacts", ".compacted")
	if err := os.MkdirAll(filepath.Dir(marker), 0o700); err != nil {
		t.Fatal(err)
	}
	maybeCompact("") // first sight: marker only
	maybeCompact("")
	if started != 0 {
		t.Fatalf("started %d times on a new store", started)
	}
	past := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(marker, past, past); err != nil {
		t.Fatal(err)
	}
	maybeCompact("")
	maybeCompact("")
	if started != 1 {
		t.Fatalf("started %d times, want 1", started)
	}
}
