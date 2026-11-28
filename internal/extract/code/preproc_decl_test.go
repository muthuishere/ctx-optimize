package code

import (
	"os"
	"path/filepath"
	"testing"
)

// Issue #16: a preprocessor directive between a declaration's name and its
// body must never become the declaration. C#'s #if/: Base/#endif idiom put the
// symbol (HAVE_ASYNC_DISPOSABLE) in the class's place and hung its members off
// a class that does not exist. C and C++ get the same shapes below: both keep
// the right name. (tree-sitter-cpp cannot parse a directive inside a class
// header, so it yields a bare `class Shape` and drops the body's members; that
// is a grammar limit, not a name trap, and is not asserted here.)
func TestPreprocBetweenNameAndBody(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"Reader.cs": "namespace App {\n  public abstract partial class JsonReader\n#if HAVE_ASYNC_DISPOSABLE\n    : IAsyncDisposable\n#endif\n  {\n    public void Close() {}\n  }\n}\n",
		"pt.c":      "struct point\n#ifdef HAVE_PACKED\n__attribute__((packed))\n#endif\n{ int x; };\n\nint area(int w) { return w; }\n",
		"shape.cpp": "class Shape\n#if HAVE_BASE\n  : public Base\n#endif\n{\npublic:\n  int area() { return 1; }\n};\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	batch, err := Extract(root)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, n := range batch.Nodes {
		ids[n.ID] = true
		t.Logf("node %s (%s)", n.ID, n.Kind)
	}
	for _, id := range []string{"Reader.cs::App.JsonReader", "Reader.cs::App.JsonReader.Close", "pt.c::point", "shape.cpp::Shape"} {
		if !ids[id] {
			t.Errorf("missing node %q", id)
		}
	}
	for id := range ids {
		for _, bad := range []string{"HAVE_ASYNC_DISPOSABLE", "HAVE_PACKED", "HAVE_BASE"} {
			if len(id) >= len(bad) && contains(id, bad) {
				t.Errorf("preprocessor symbol became a declaration: %q", id)
			}
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
