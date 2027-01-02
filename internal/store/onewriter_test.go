package store

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/schema"
)

func oneNode(id string) *schema.Batch {
	return &schema.Batch{Producer: "p",
		Nodes: []schema.Node{{ID: id, Label: id, Kind: "function", FileType: "code", Source: "a.go"}},
		Edges: []schema.Edge{{Source: id, Target: id, Relation: "calls", Confidence: schema.Extracted}}}
}

// Nodes and edges are renamed into place one after the other: without a lock
// over both, one writer's nodes can end up beside the other's edges (ADR
// 2027-01-02-one-writer-per-store). Every kind of graph write is raced.
func TestTwoWritersNeverTearTheGraph(t *testing.T) {
	writers := map[string]func(*Store, *schema.Batch) error{
		"ReplaceAll": func(s *Store, b *schema.Batch) error { _, err := s.ReplaceAll([]*schema.Batch{b}, true); return err },
		"Replace":    func(s *Store, b *schema.Batch) error { _, _, err := s.Replace(b, true); return err },
	}
	for name, write := range writers {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for round := range 300 {
				var wg sync.WaitGroup
				for _, id := range []string{"a", "b"} {
					wg.Add(1)
					go func() {
						defer wg.Done()
						s, err := Open(dir, "k")
						if err == nil {
							err = write(s, oneNode(id))
						}
						if err != nil {
							t.Error(err)
						}
					}()
				}
				wg.Wait()
				if t.Failed() {
					return
				}
				s := Handle(dir, "k")
				n, err := s.Nodes()
				if err != nil {
					t.Fatal(err)
				}
				e, err := s.Edges()
				if err != nil {
					t.Fatal(err)
				}
				if len(n) != 1 || len(e) != 1 || n[0].ID != e[0].Source {
					t.Fatalf("round %d: nodes %v beside edges %v", round, n, e)
				}
			}
		})
	}
}

// Merge is an upsert: two of them at once must keep both.
func TestTwoMergesKeepBoth(t *testing.T) {
	for round := range 200 {
		dir := t.TempDir()
		var wg sync.WaitGroup
		for _, id := range []string{"a", "b"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				s, err := Open(dir, "k")
				if err == nil {
					_, _, err = s.Merge(oneNode(id))
				}
				if err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		n, err := Handle(dir, "k").Nodes()
		if err != nil || len(n) != 2 {
			t.Fatalf("round %d: %d nodes after two merges (%v)", round, len(n), err)
		}
	}
}

// files is every file of a store and what it holds, the machine-local index aside.
func graphBytes(t *testing.T, s *Store) string {
	t.Helper()
	n, err := os.ReadFile(s.nodesPath())
	if err != nil {
		t.Fatal(err)
	}
	e, err := os.ReadFile(s.edgesPath())
	if err != nil {
		t.Fatal(err)
	}
	return string(n) + "\x00" + string(e)
}

func noTemps(t *testing.T, dir string) {
	t.Helper()
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && strings.Contains(d.Name(), ".tmp") {
			t.Errorf("temp file left behind: %s", p)
		}
		return nil
	})
}

func TestSeedingNeverSharesTheLockFile(t *testing.T) {
	root := t.TempDir()
	src, _ := Open(root, "src")
	if _, _, err := src.Replace(oneNode("a"), true); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(src.Dir, "graph", "index", "write.lock")
	os.MkdirAll(filepath.Dir(lock), 0o755)
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	dst, _ := Open(root, "dst")
	if _, err := dst.SeedFrom(src, true); err != nil {
		t.Fatal(err)
	}
	a, err := os.Stat(lock)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.Stat(filepath.Join(dst.Dir, "graph", "index", "write.lock")); err == nil && os.SameFile(a, b) {
		t.Fatal("two stores share one lock file")
	}
}
