package query

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/schema"
	"github.com/muthuishere/ctx-optimize/internal/termindex"
)

// memWords serves a real index file over nodes and edges held in memory.
type memWords struct {
	*termindex.Index
	nodes []schema.Node
	fakeNB
}

func (m *memWords) Node(ord uint32) (schema.Node, error) { return m.nodes[ord], nil }

func newMemWords(t *testing.T, nodes []schema.Node, edges []schema.Edge) *memWords {
	t.Helper()
	recs := make([]termindex.Rec, len(nodes))
	for i, n := range nodes {
		recs[i] = termindex.Rec{ID: n.ID, Label: n.Label, Kind: n.Kind, Source: n.Source, Identifier: n.Metadata["identifier"]}
	}
	p := filepath.Join(t.TempDir(), "words.idx")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := termindex.Write(f, "h", recs); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	ix, ok := termindex.Open(p, "h")
	if !ok {
		t.Fatal("the index just written does not open")
	}
	t.Cleanup(ix.Close)
	return &memWords{Index: ix, nodes: nodes, fakeNB: fakeNB{edges: edges, ok: true}}
}

var vocabulary = []string{"refund", "refunds", "refunded", "Refund", "store", "Stores", "storage", "merge", "merged", "checkout",
	"chekout", "handler", "handlers", "test", "tests", "http", "HTTPServer", "api", "get", "kubelet", "Kubelet", "sync", "pod", "İx", "é", "v1", "on"}

func randomGraph(r *rand.Rand, size int) ([]schema.Node, []schema.Edge) {
	word := func() string { return vocabulary[r.Intn(len(vocabulary))] }
	kinds := []string{"function", "method", "struct", "type", "file", "section", "document", "config_key", "port", "module", "dependency"}
	seen := map[string]bool{}
	var nodes []schema.Node
	for len(nodes) < size {
		dir := []string{"src", "tests", "pkg/test", word()}[r.Intn(4)]
		src := dir + "/" + word() + []string{".go", "_test.go", ".md", "Test.java", ".spec.ts"}[r.Intn(5)]
		label := word()
		for r.Intn(2) == 0 {
			label += []string{".", " ", "_", ""}[r.Intn(4)] + word()
		}
		n := schema.Node{ID: src + "::" + label, Label: label, Kind: kinds[r.Intn(len(kinds))], FileType: "code", Source: src, Location: "L1"}
		switch r.Intn(12) {
		case 0:
			n.ID, n.Source = "module://"+label, ""
		case 1:
			n.ID, n.Source = "pg://"+label, "pg://db/"+word()
		case 2:
			n.Metadata = map[string]string{"identifier": word() + ".example.com", "signature": "func " + label}
		}
		if !seen[n.ID] {
			seen[n.ID] = true
			nodes = append(nodes, n)
		}
	}
	slices.SortFunc(nodes, func(a, b schema.Node) int { return strings.Compare(a.ID, b.ID) })
	var edges []schema.Edge
	for range size * 3 {
		edges = append(edges, schema.Edge{Source: nodes[r.Intn(size)].ID, Target: nodes[r.Intn(size)].ID, Relation: []string{"calls", "contains"}[r.Intn(2)], Confidence: schema.Inferred})
	}
	return nodes, edges
}

// The word index must give Run's answer to the last digit and the last
// neighbour: for one store, and for several under module paths.
func TestWordsAnswerEqualsScan(t *testing.T) {
	prefixes := []string{"", "tests/", "apps/refund/", "staging/v1/Kubelet/", "lib/"}
	hits, named := 0, 0
	for seed := int64(0); seed < 150; seed++ {
		r := rand.New(rand.NewSource(seed))
		var all []schema.Node
		var allEdges []schema.Edge
		var parts []Part
		n := 1
		if seed%2 == 1 {
			n = 2 + r.Intn(len(prefixes)-1)
		}
		for i := 0; i < n; i++ {
			nodes, edges := randomGraph(r, 1+r.Intn(120))
			parts = append(parts, Part{Prefix: prefixes[i], Words: newMemWords(t, nodes, edges)})
			for _, x := range nodes {
				x.ID = prefixes[i] + x.ID
				if x.Source != "" && !strings.Contains(x.Source, "://") {
					x.Source = prefixes[i] + x.Source
				}
				all = append(all, x)
			}
			for _, e := range edges {
				e.Source, e.Target = prefixes[i]+e.Source, prefixes[i]+e.Target
				allEdges = append(allEdges, e)
			}
		}
		var questions []string
		for range 12 {
			q := vocabulary[r.Intn(len(vocabulary))]
			for r.Intn(3) > 0 {
				q += " " + vocabulary[r.Intn(len(vocabulary))]
			}
			questions = append(questions, q)
		}
		pick := all[r.Intn(len(all))]
		questions = append(questions, pick.ID, strings.ToUpper(pick.Label), pick.Metadata["identifier"], "", "the on", "zzzzz", "checkoutt handlerz")
		for _, q := range questions {
			for _, budget := range []int{0, 150, 100000} {
				want, _ := json.Marshal(Run(all, allEdges, q, budget))
				res, ok := RunWords(parts, q, budget)
				if !ok {
					if n > 1 && !ascii(q) {
						continue // refused on purpose
					}
					t.Fatalf("seed %d %q: refused", seed, q)
				}
				got, _ := json.Marshal(res)
				if string(got) != string(want) {
					t.Fatalf("seed %d parts %d budget %d %q\n scan  %s\n index %s", seed, n, budget, q, want, got)
				}
				hits += len(res.Hits)
				if len(res.Hits) > 0 && strings.EqualFold(res.Hits[0].Node.ID, q) {
					named++
				}
			}
		}
	}
	if hits < 10000 || named < 100 {
		t.Fatalf("too little was compared: %d hits, %d named", hits, named)
	}
}

// A word is close by the same rule the scan's trigram tier uses.
func TestLikenessIsDice(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	memo := map[string]map[string]bool{}
	word := func() string {
		b := make([]byte, 3+r.Intn(9))
		for i := range b {
			b[i] = "abc"[r.Intn(3)]
		}
		return string(b)
	}
	near := 0
	for range 200000 {
		a, b := word(), word()
		want := len(b) >= 5 && dice(trigrams(a, memo), trigrams(b, memo)) >= 0.5
		if got := newLikeness(a).close(b); got != want {
			t.Fatal(fmt.Sprintf("%q %q: got %v want %v", a, b, got, want))
		}
		if want {
			near++
		}
	}
	if near == 0 {
		t.Fatal("no close pair was tried")
	}
}
