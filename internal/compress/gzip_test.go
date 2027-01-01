package compress

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestCompactGzipsOnlyOldBigOutputsAndEveryReaderKeepsWorking(t *testing.T) {
	root := t.TempDir()
	big := strings.Repeat("the same line of tool output\n", 500)
	old := time.Now().Add(-96 * time.Hour)
	recent := time.Now().Add(-48 * time.Hour) // still inside the three plain days
	path, err := SaveSidecar(root, big, "[\n]\n"+big, 7, 0)
	if err != nil {
		t.Fatal(err)
	}
	pretty := PrettyPathFor(root, big)
	small, _ := Save(root, "one block\n", 7)
	young, _ := Save(root, big+"young\n", 7)
	if err := os.Chtimes(young, recent, recent); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, pretty, small} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	Compact(root)
	for _, p := range []string{path, pretty} {
		st, err := os.Stat(p + ".gz")
		if err != nil || !st.ModTime().Equal(old.Truncate(0)) && st.ModTime().Unix() != old.Unix() {
			t.Fatalf("%s.gz: %v, mtime must be kept", p, err)
		}
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s is still there", p)
		}
	}
	for _, p := range []string{small, young} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s must stay plain: %v", p, err)
		}
	}
	for _, name := range []string{path, path + ".gz", path[strings.LastIndexByte(path, os.PathSeparator)+1:]} {
		if got, err := Open(root, name); err != nil || got != big {
			t.Fatalf("Open(%s): %d bytes, %v", name, len(got), err)
		}
	}
	if files, _ := Usage(root); files != 4 {
		t.Fatalf("Usage counts %d files, want 4", files)
	}
	// the same output again is stored once, plain, under the printed path
	if _, err := Save(root, big, 7); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".gz"); !os.IsNotExist(err) {
		t.Fatal("stale .gz left beside the plain file")
	}
	// age pruning still removes gzipped outputs
	Enforce(root, 1, 0)
	if _, err := os.Stat(pretty + ".gz"); !os.IsNotExist(err) {
		t.Fatal("old .gz was not pruned")
	}
}
