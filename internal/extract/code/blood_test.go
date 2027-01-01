package code

import (
	"os"
	"path/filepath"
	"testing"
)

// Blood (ADR 2027-01-01-blood-embedded-language): names, owners, signatures,
// line ranges, and what a call may and may not resolve to.
func TestBloodDeclarationsAndCalls(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"a.blood": "namespace app\n" +
			"\n" +
			"/// Adds.\n" +
			"@derive(Copy)\n" +
			"struct Stack { n: u64 }\n" +
			"fn Stack.push(mut s: Stack, v: u64) { s.n += v }\n" +
			"fn len() -> u64 { 0 }\n" +
			"fn helper() -> u64 { len() }\n" +
			"fn typed(mut s: Stack, v: Vec<u64>) {\n" +
			"    s.push(v.len())\n" +
			"    make().len()\n" +
			"}\n" +
			"impl Show for Stack { fn show(self: Stack) -> str { \"\" } }\n" +
			"fn untyped(x: u64) -> str { x.show() }\n" +
			"impl Show for std.sys.Addr<u64> { fn dotted(self: Self) {} }\n",
		"b.blood": "namespace other\n" +
			"fn qualified() -> u64 { app.helper() }\n" +
			"fn text() -> str { \"n=${app.len()}\" }\n" +
			"fn turbofish() -> u64 { app.helper<u64>() }\n",
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	batch, err := Extract(root)
	if err != nil {
		t.Fatal(err)
	}
	at := map[string]string{}
	for _, n := range batch.Nodes {
		at[n.ID] = n.Kind + " " + n.Location
		if n.ID == "a.blood::Stack" {
			if n.Metadata["signature"] != "struct Stack { n: u64 }" || n.Metadata["doc"] != "/// Adds." {
				t.Errorf("Stack signature/doc = %q / %q", n.Metadata["signature"], n.Metadata["doc"])
			}
		}
	}
	for id, want := range map[string]string{
		"a.blood::Stack":       "struct L4-L5",
		"a.blood::Stack.push":  "function L6-L6",
		"a.blood::Stack.show":  "function L13-L13",
		"a.blood::typed":       "function L9-L12",
		"a.blood::Addr.dotted": "function L15-L15",
	} {
		if at[id] != want {
			t.Errorf("%s = %q, want %q", id, at[id], want)
		}
	}
	calls := map[string]string{}
	for _, e := range batch.Edges {
		if e.Relation == "calls" {
			calls[e.Source+" > "+e.Target] = e.Confidence
		}
	}
	for edge, want := range map[string]string{
		"a.blood::helper > a.blood::len":         "INFERRED",  // unqualified
		"a.blood::typed > a.blood::Stack.push":   "INFERRED",  // receiver type named
		"a.blood::typed > a.blood::len":          "AMBIGUOUS", // v.len() is not len()
		"a.blood::untyped > a.blood::Stack.show": "AMBIGUOUS",
		"b.blood::qualified > a.blood::helper":   "INFERRED", // namespace.fn
		"b.blood::text > a.blood::len":           "INFERRED", // inside interpolation
		"b.blood::turbofish > a.blood::helper":   "INFERRED",
	} {
		if calls[edge] != want {
			t.Errorf("%s = %q, want %q", edge, calls[edge], want)
		}
	}
}
