package e2e_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/muthuishere/ctx-optimize"

// The engine must know nothing about ctx-optimize: every file under internal/e2e may import only
// the standard library and other packages under internal/e2e. This is what makes extraction a move.
func TestEngineImportsNothingFromThisModuleOutsideItself(t *testing.T) {
	n := 0
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		n++
		for _, im := range f.Imports {
			path, _ := strconv.Unquote(im.Path.Value)
			if strings.HasPrefix(path, module) && !strings.HasPrefix(path, module+"/internal/e2e") {
				t.Errorf("%s imports %s: the engine must not depend on ctx-optimize", p, path)
			}
			if strings.Contains(path, ".") && !strings.HasPrefix(path, module) {
				t.Errorf("%s imports third-party %s: the engine is stdlib-only", p, path)
			}
		}
		return nil
	})
	if err != nil || n < 20 {
		t.Fatalf("walked %d files: %v", n, err)
	}
}

// The main binary must not link the e2e engine or the ctx scenarios (it must not grow).
func TestMainBinaryDoesNotLinkTheEngine(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go toolchain")
	}
	root, _ := filepath.Abs("../..")
	for _, cmd := range []string{"./cmd/ctx-optimize", "./cmd/ctx-optimize-adapters"} {
		c := exec.Command("go", "list", "-deps", cmd)
		c.Dir = root
		c.Env = append(os.Environ(), "GOFLAGS=-mod=mod")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("go list %s: %v\n%s", cmd, err, out)
		}
		for _, l := range strings.Split(string(out), "\n") {
			if strings.Contains(l, "/internal/e2e") || strings.Contains(l, "/internal/ctxe2e") {
				t.Errorf("%s links %s", cmd, l)
			}
		}
	}
}
