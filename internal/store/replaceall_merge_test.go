package store

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"reflect"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/schema"
)

func randomBatch(r *rand.Rand, producer string, ids int) *schema.Batch {
	b := &schema.Batch{Producer: producer}
	id := func() string { return fmt.Sprintf("p/%c.go::F%d", 'a'+r.Intn(4), r.Intn(ids)) }
	meta := func() map[string]string {
		switch r.Intn(5) {
		case 0:
			return nil
		case 1:
			return map[string]string{}
		case 2: // stamped by someone else: an upsert must not re-own it
			return map[string]string{"producer": fmt.Sprintf("p%d", r.Intn(3)), "k": "v"}
		}
		return map[string]string{"doc": fmt.Sprintf("<b>%d</b> & \u2028 é", r.Intn(9))}
	}
	for i := r.Intn(ids); i > 0; i-- {
		n := schema.Node{ID: id(), Label: "F", Kind: "function", FileType: "code", Source: "s", Location: fmt.Sprint(r.Intn(3)), Metadata: meta()}
		if r.Intn(60) == 0 {
			n.Label = "" // quarantined
		}
		b.Nodes = append(b.Nodes, n)
	}
	for i := r.Intn(ids * 2); i > 0; i-- {
		b.Edges = append(b.Edges, schema.Edge{Source: id(), Target: id(), Relation: []string{"calls", "contains"}[r.Intn(2)],
			Confidence: schema.Inferred, Weight: float64(r.Intn(3)), Metadata: meta()})
	}
	return b
}

// The ordered merge must write the bytes, and report the counts, that the map
// version does: random graphs, repeated keys, foreign producer stamps, refused
// batches, emptied producers.
func TestReplaceAllMergeEqualsMaps(t *testing.T) {
	merged := 0
	for seed := int64(0); seed < 300; seed++ {
		r := rand.New(rand.NewSource(seed))
		a, b := &Store{Dir: t.TempDir()}, &Store{Dir: t.TempDir()}
		for _, s := range []*Store{a, b} {
			if err := os.MkdirAll(s.Dir+"/graph", 0o755); err != nil {
				t.Fatal(err)
			}
		}
		ids := 5 + r.Intn(60)
		if seed%50 == 0 {
			ids = 9000 // enough for several shards
		}
		for round := 0; round < 4; round++ {
			var batches []*schema.Batch
			for p := 0; p < 1+r.Intn(4); p++ {
				batches = append(batches, randomBatch(r, fmt.Sprintf("p%d", p), ids))
			}
			force := r.Intn(2) == 0
			var checked []checkedBatch
			for _, x := range batches {
				checked = append(checked, checkBatch(x))
			}
			nodes, _ := a.Nodes()
			edges, _ := a.Edges()
			// Merge first: it must not modify the batches it was given.
			gotRes, ok, err := a.replaceAllMerge(nodes, edges, checked, force)
			if err != nil {
				t.Fatal(err)
			}
			nodes, _ = b.Nodes()
			edges, _ = b.Edges()
			wantRes, err := b.replaceAllMaps(nodes, edges, checked, force)
			if err != nil {
				t.Fatal(err)
			}
			if !ok { // refused by the guard: keep the two stores level
				for _, n := range []string{"nodes", "edges"} {
					data, err := os.ReadFile(b.Dir + "/graph/" + n + ".ndjson")
					if err == nil {
						err = os.WriteFile(a.Dir+"/graph/"+n+".ndjson", data, 0o644)
					}
					if err != nil && !os.IsNotExist(err) {
						t.Fatal(err)
					}
				}
				continue
			}
			merged++
			if !reflect.DeepEqual(errText(gotRes), errText(wantRes)) {
				t.Fatalf("seed %d round %d: results\n got %+v\nwant %+v", seed, round, gotRes, wantRes)
			}
			for _, n := range []string{"nodes", "edges"} {
				x, _ := os.ReadFile(a.Dir + "/graph/" + n + ".ndjson")
				y, _ := os.ReadFile(b.Dir + "/graph/" + n + ".ndjson")
				if !bytes.Equal(x, y) {
					t.Fatalf("seed %d round %d: %s differ (%d vs %d bytes)", seed, round, n, len(x), len(y))
				}
			}
		}
	}
	if merged < 300 {
		t.Fatalf("the merge path ran only %d times: the comparison proves little", merged)
	}
}

func errText(rs []ReplaceResult) []string {
	var out []string
	for _, r := range rs {
		out = append(out, fmt.Sprintf("%s %d %d %v", r.Producer, r.Added, r.Pruned, r.Err))
	}
	return out
}

func TestReplaceAllMergeRefusesNULAndUnordered(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	n := func(id string) schema.Node {
		return schema.Node{ID: id, Label: "l", Kind: "k", FileType: "code", Source: "s"}
	}
	c := []checkedBatch{checkBatch(&schema.Batch{Producer: "p", Nodes: []schema.Node{n("a\x00b")}})}
	if _, ok, _ := s.replaceAllMerge(nil, nil, c, false); ok {
		t.Fatal("a NUL in an id breaks the key order; the merge must refuse")
	}
	c = []checkedBatch{checkBatch(&schema.Batch{Producer: "p", Nodes: []schema.Node{n("a")}})}
	if _, ok, _ := s.replaceAllMerge([]schema.Node{n("z"), n("b")}, nil, c, false); ok {
		t.Fatal("an unordered file must take the map path")
	}
}
