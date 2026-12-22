package code

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/schema"
)

// TypeScript lets a type and a value share a name. The type was there first:
// the bound function must not take its node.
func TestConstBoundNeverReplacesADeclaration(t *testing.T) {
	root := t.TempDir()
	src := "export interface Printable { p(): void }\nexport const Printable = () => 1\n" +
		"var SomeClass = function () {}\nclass SomeClass {}\n"
	if err := os.WriteFile(filepath.Join(root, "m.ts"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	batch, err := Extract(root)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string][]string{}
	for _, n := range batch.Nodes {
		kinds[n.Label] = append(kinds[n.Label], n.Kind)
	}
	for label, want := range map[string]string{"Printable": "interface", "SomeClass": "class"} {
		if got := kinds[label]; len(got) != 1 || got[0] != want {
			t.Errorf("%s = %v, want [%s]", label, got, want)
		}
	}
}

// Functions bound to a name in TS/JS/TSX (ADR 2026-12-22-const-bound-functions).
func TestConstBoundFunctions(t *testing.T) {
	const js = `// addOne adds one.
export const addOne = (x) => {
  const inner = (y) => y
  return helper(x)
}
const twice = function (x) { return x }
export const gen = function* () {}
var legacy = async () => 1
let a = 1, b = () => 2
function helper(x) { return x }
const value = helper(1)
const { picked } = () => 1
describe("s", () => { const local = () => 1 })
const wrapped = memo(() => 1)
const api = { get: () => 1 }
if (value) { const hidden = () => 1 }
class Box {
  open = () => helper(1)
  size = 1
}
`
	for _, ext := range []string{".js", ".ts", ".tsx"} {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "m"+ext), []byte(js), 0o644); err != nil {
			t.Fatal(err)
		}
		batch, err := Extract(root)
		if err != nil {
			t.Fatal(err)
		}
		byLabel := map[string]schema.Node{}
		for _, n := range batch.Nodes {
			byLabel[n.Label] = n
		}
		for label, kind := range map[string]string{
			"addOne": "function", "twice": "function", "gen": "function",
			"legacy": "function", "b": "function", "helper": "function", "Box.open": "method",
		} {
			if got := byLabel[label].Kind; got != kind {
				t.Errorf("%s: %q kind = %q, want %q", ext, label, got, kind)
			}
		}
		for _, label := range []string{"a", "inner", "local", "hidden", "value", "picked", "wrapped", "api", "get", "Box.size", "addOne.inner"} {
			if n, ok := byLabel[label]; ok {
				t.Errorf("%s: %q must not be a node: %+v", ext, label, n)
			}
		}
		one := byLabel["addOne"]
		if one.Metadata["doc"] != "// addOne adds one." {
			t.Errorf("%s: doc = %q", ext, one.Metadata["doc"])
		}
		if one.Metadata["signature"] != "export const addOne = (x) =>" {
			t.Errorf("%s: signature = %q", ext, one.Metadata["signature"])
		}
		if one.Location != "L2-L5" {
			t.Errorf("%s: location = %q", ext, one.Location)
		}
		// Nodes only: no call edge starts or ends at a bound function, and
		// calls written inside one stay where they were (file, class).
		if one.Metadata["calls"] != "untracked" || byLabel["helper"].Metadata["calls"] != "" {
			t.Errorf("%s: untracked marks: %v %v", ext, one.Metadata, byLabel["helper"].Metadata)
		}
		calls := map[string]bool{}
		for _, e := range batch.Edges {
			if e.Relation != "calls" {
				continue
			}
			calls[e.Source+" "+e.Target] = true
			for _, id := range []string{e.Source, e.Target} {
				for _, n := range batch.Nodes {
					if n.ID == id && n.Metadata["calls"] == "untracked" {
						t.Errorf("%s: call edge touches a bound function: %+v", ext, e)
					}
				}
			}
		}
		for _, want := range []string{"m" + ext, "m" + ext + "::Box"} {
			if !calls[want+" m"+ext+"::helper"] {
				t.Errorf("%s: %s -> helper call missing: %v", ext, want, calls)
			}
		}
	}
}
