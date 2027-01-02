package store

import (
	"os"
	"sync"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/schema"
)

// Two gathers of one store: concurrent_write_test.go says the graph on disk is
// "always one writer's complete output, never a torn mix". Nodes and edges are
// renamed into place one after the other, so one writer's nodes can end up
// beside the other's edges. Found by sampling, not by a model: Go gives a test
// no way to step between the two renames. Off by default; run with
// CTX_OPTIMIZE_TEST_KNOWN_BUGS=1.
func TestKnownBugTwoWritersTearTheGraph(t *testing.T) {
	if os.Getenv("CTX_OPTIMIZE_TEST_KNOWN_BUGS") == "" {
		t.Skip("known bug, set CTX_OPTIMIZE_TEST_KNOWN_BUGS=1 to see it: two writers can leave one's nodes with the other's edges")
	}
	const rounds = 3000
	for round := range rounds {
		dir := t.TempDir()
		var wg sync.WaitGroup
		for _, w := range []string{"a", "b"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				s, err := Open(dir, "k")
				if err != nil {
					t.Error(err)
					return
				}
				b := &schema.Batch{Producer: "p",
					Nodes: []schema.Node{{ID: w, Label: w, Kind: "function", FileType: "code", Source: "a.go"}},
					Edges: []schema.Edge{{Source: w, Target: w, Relation: "calls", Confidence: schema.Extracted}}}
				if _, err := s.ReplaceAll([]*schema.Batch{b}, true); err != nil { // what a gather calls
					t.Log(err) // Windows can refuse a rename over an open file
				}
			}()
		}
		wg.Wait()
		s := Handle(dir, "k")
		n, err := s.Nodes()
		if err != nil {
			t.Fatal(err)
		}
		e, err := s.Edges()
		if err != nil {
			t.Fatal(err)
		}
		if len(n) == 1 && len(e) == 1 && n[0].ID != e[0].Source {
			t.Fatalf("round %d: nodes of writer %q, edges of writer %q", round, n[0].ID, e[0].Source)
		}
	}
}
