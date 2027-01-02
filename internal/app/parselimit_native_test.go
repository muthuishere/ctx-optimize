//go:build nativets && cgo

package app

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A file skipped for its size is not remembered as read: a higher limit takes
// it in though the tree did not change, and a lower one takes it out again.
func TestChangedParseLimitReadsSkippedFilesAgain(t *testing.T) {
	repo, st := t.TempDir(), t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", st)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	deep := "A" + strings.Repeat("<A", 5000) + strings.Repeat(">", 5000) + " x;\n"
	for name, src := range map[string]string{"deep.cpp": deep, "ok.cpp": "int main() { return 0; }\n"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	has := func(mb, file string) bool {
		t.Setenv("CTX_OPTIMIZE_PARSE_MAX_MB", mb)
		if code := Run([]string{"add", repo, "--path", repo}, io.Discard, io.Discard); code != 0 {
			t.Fatalf("add: exit %d", code)
		}
		found := false
		filepath.WalkDir(st, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.Name() == "nodes.ndjson" {
				b, _ := os.ReadFile(p)
				found = found || strings.Contains(string(b), `"id":"`+file+`"`)
			}
			return nil
		})
		return found
	}
	if !has("1", "ok.cpp") || has("1", "deep.cpp") {
		t.Fatal("under 1 MB: want ok.cpp and not deep.cpp")
	}
	if !has("1000", "deep.cpp") {
		t.Fatal("under 1000 MB deep.cpp was still left out")
	}
}
