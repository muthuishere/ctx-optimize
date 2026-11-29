package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/schema"
)

func seededSource(t *testing.T) *Store {
	t.Helper()
	src, err := Open(t.TempDir(), "src")
	if err != nil {
		t.Fatal(err)
	}
	b := &schema.Batch{Producer: "code", Nodes: []schema.Node{
		{ID: "a.go", Label: "a.go", Kind: "file", FileType: "code", Source: "a.go"},
		{ID: "a.go::F", Label: "F", Kind: "function", FileType: "code", Source: "a.go"},
	}, Edges: []schema.Edge{{Source: "a.go", Target: "a.go::F", Relation: "contains", Confidence: "EXTRACTED"}}}
	if _, _, err := src.Replace(b, true); err != nil {
		t.Fatal(err)
	}
	if err := src.BuildIndex(); err != nil {
		t.Fatal(err)
	}
	// Files that must NEVER cross.
	for _, rel := range []string{"usage.ndjson", "manifest.json", "source.json", "cards/c1.md", "wiki/index.md"} {
		p := filepath.Join(src.Dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(src.Dir, "sources.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return src
}

func TestSeedFromLinksGraphAndIndexOnly(t *testing.T) {
	src := seededSource(t)
	dst, _ := Open(t.TempDir(), "dst")
	mode, err := dst.SeedFrom(src, true)
	if err != nil || mode != "linked" {
		t.Fatalf("SeedFrom = %q, %v; want linked", mode, err)
	}
	same := func(rel string) bool {
		a, e1 := os.Stat(filepath.Join(src.Dir, rel))
		b, e2 := os.Stat(filepath.Join(dst.Dir, rel))
		return e1 == nil && e2 == nil && os.SameFile(a, b)
	}
	for _, rel := range []string{"graph/nodes.ndjson", "graph/edges.ndjson"} {
		if !same(rel) {
			t.Errorf("%s must be a hardlink", rel)
		}
	}
	if !dst.IndexCurrent() {
		t.Error("a linked index must be current for the seeded graph")
	}
	if same("sources.json") {
		t.Error("sources.json is rewritten in place and must be copied, not linked")
	}
	if _, err := os.Stat(filepath.Join(dst.Dir, "sources.json")); err != nil {
		t.Errorf("sources.json not copied: %v", err)
	}
	for _, rel := range []string{"usage.ndjson", "manifest.json", "source.json", "cards/c1.md", "wiki/index.md"} {
		if _, err := os.Stat(filepath.Join(dst.Dir, rel)); err == nil {
			t.Errorf("%s belongs to one checkout and must not be seeded", rel)
		}
	}
}

func TestSeedFromCopyKeepsAValidIndex(t *testing.T) {
	src := seededSource(t)
	dst, _ := Open(t.TempDir(), "dst")
	mode, err := dst.SeedFrom(src, false)
	if err != nil || mode != "copied" {
		t.Fatalf("SeedFrom = %q, %v; want copied", mode, err)
	}
	a, _ := os.Stat(filepath.Join(src.Dir, "graph", "nodes.ndjson"))
	b, _ := os.Stat(filepath.Join(dst.Dir, "graph", "nodes.ndjson"))
	if os.SameFile(a, b) {
		t.Fatal("a copy must not share an inode")
	}
	if !dst.IndexCurrent() {
		t.Fatal("a copied index must still be current (its stamp is checked against size and mtime)")
	}
	nodes, err := dst.Nodes()
	if err != nil || len(nodes) != 2 {
		t.Fatalf("copied graph: %d nodes, %v", len(nodes), err)
	}
}

// A later gather in either store replaces by rename: the other side keeps its bytes.
func TestLinkedGraphSurvivesARewriteOfTheSource(t *testing.T) {
	src := seededSource(t)
	dst, _ := Open(t.TempDir(), "dst")
	if _, err := dst.SeedFrom(src, true); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(dst.Dir, "graph", "nodes.ndjson"))
	b := &schema.Batch{Producer: "code", Nodes: []schema.Node{
		{ID: "b.go", Label: "b.go", Kind: "file", FileType: "code", Source: "b.go"},
	}}
	if _, _, err := src.Replace(b, true); err != nil {
		t.Fatal(err)
	}
	if err := src.BuildIndex(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := src.Merge(&schema.Batch{Producer: "adapter:x", Nodes: []schema.Node{
		{ID: "m.go", Label: "m.go", Kind: "file", FileType: "code", Source: "m.go"},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := src.ReplaceAll([]*schema.Batch{{Producer: "git-history", Edges: []schema.Edge{
		{Source: "b.go", Target: "m.go", Relation: "co_changed_with", Confidence: "INFERRED"},
	}}}, true); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(filepath.Join(dst.Dir, "graph", "nodes.ndjson"))
	if string(before) != string(after) {
		t.Fatal("rewriting the source's graph changed the linked store: a writer is writing in place")
	}
	if e, _ := os.ReadFile(filepath.Join(dst.Dir, "graph", "edges.ndjson")); strings.Contains(string(e), "co_changed_with") {
		t.Fatal("a ReplaceAll in the source reached the linked store's edges")
	}
	if !dst.IndexCurrent() {
		t.Fatal("the linked store's index must stay current while the source moves on")
	}
}

func TestBreakLinksGivesPrivateCopies(t *testing.T) {
	src := seededSource(t)
	dst, _ := Open(t.TempDir(), "dst")
	if _, err := dst.SeedFrom(src, true); err != nil {
		t.Fatal(err)
	}
	n, err := BreakLinks(dst.Dir)
	if err != nil || n == 0 {
		t.Fatalf("BreakLinks = %d, %v; want some files unlinked", n, err)
	}
	for _, rel := range []string{"graph/nodes.ndjson", "graph/edges.ndjson"} {
		fi, _ := os.Stat(filepath.Join(dst.Dir, rel))
		if linkCount(fi) > 1 {
			t.Errorf("%s still has %d links", rel, linkCount(fi))
		}
	}
	// writing in place now cannot reach the source
	if err := os.WriteFile(filepath.Join(dst.Dir, "graph", "nodes.ndjson"), []byte("junk\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if nodes, err := src.Nodes(); err != nil || len(nodes) != 2 {
		t.Fatalf("source graph damaged by a write into the unlinked copy: %d nodes, %v", len(nodes), err)
	}
}

func TestDirUsageCountsSharedFilesAsNotFreed(t *testing.T) {
	src := seededSource(t)
	dst, _ := Open(t.TempDir(), "dst")
	if _, err := dst.SeedFrom(src, true); err != nil {
		t.Fatal(err)
	}
	total, freed := DirUsage(dst.Dir)
	if total == 0 || freed >= total {
		t.Fatalf("DirUsage = %d total, %d freed: linked graph files must not count as freed", total, freed)
	}
}
