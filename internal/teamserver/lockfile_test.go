package teamserver

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/store"
)

// Two folders of a team server must never share a store's lock file.
func TestLinkBaseLeavesTheLockFile(t *testing.T) {
	base, dir := t.TempDir(), t.TempDir()
	index := filepath.Join("graph", "r", "graph", "index")
	for _, name := range []string{store.LockFileName, "ids.idx"} {
		p := filepath.Join(base, index, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := linkBase(dir, base, map[string]bool{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, index, "ids.idx")); err != nil {
		t.Fatal("the index was not carried over:", err)
	}
	if _, err := os.Stat(filepath.Join(dir, index, store.LockFileName)); !os.IsNotExist(err) {
		t.Fatal("the lock file was linked")
	}
}
