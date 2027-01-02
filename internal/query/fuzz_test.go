package query_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/query"
	"github.com/muthuishere/ctx-optimize/internal/schema"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// Property: a lookup answered from the word index on disk is the full scan's
// answer, byte for byte. Unlike TestWordsAnswerEqualsScan this goes through
// the real store files (write, build the index, open, read back by offset), and
// Go's fuzzer picks the graph.

var pieces = []string{"refund", "Refunds", "store", "Store", "merge", "get", "HTTPServer", "test", "é", "İ", "K", "K", "ſ",
	"_", ".", " ", "-", "/", "\"", "\\", "\t", "<", "&", "::", "#", "\u2028", "go", "v1", "x", "the", "on", ""}

var kinds = []string{"function", "method", "struct", "file", "section", "config_key", "port", "dependency"}

// bytesIn reads the fuzzer's bytes; past the end it gives zeros, so a shorter
// input is a simpler graph.
type bytesIn struct{ b []byte }

func (in *bytesIn) next(n int) int {
	if len(in.b) == 0 {
		return 0
	}
	v := int(in.b[0]) % n
	in.b = in.b[1:]
	return v
}

func (in *bytesIn) word() (w string) {
	for range 1 + in.next(3) {
		w += pieces[in.next(len(pieces))]
	}
	return w
}

func graphFrom(data []byte) *schema.Batch {
	in := &bytesIn{data}
	b := &schema.Batch{Producer: "fuzz"}
	seen := map[string]bool{}
	for range 1 + in.next(24) {
		src := []string{"src", "tests", "pkg/test"}[in.next(3)] + "/" + pieces[in.next(8)] + []string{".go", "_test.go", ".md"}[in.next(3)]
		label := in.word()
		n := schema.Node{ID: src + "::" + label, Label: label, Kind: kinds[in.next(len(kinds))], FileType: "code", Source: src, Location: "L1"}
		if in.next(6) == 0 {
			n.Metadata = map[string]string{"identifier": in.word(), "signature": "func " + in.word()}
		}
		if label != "" && !seen[n.ID] {
			seen[n.ID] = true
			b.Nodes = append(b.Nodes, n)
		}
	}
	for range in.next(48) {
		if len(b.Nodes) == 0 {
			break
		}
		b.Edges = append(b.Edges, schema.Edge{Source: b.Nodes[in.next(len(b.Nodes))].ID, Target: b.Nodes[in.next(len(b.Nodes))].ID,
			Relation: []string{"calls", "contains"}[in.next(2)], Confidence: schema.Inferred})
	}
	return b
}

func FuzzWordIndexAnswersLikeTheScan(f *testing.F) {
	f.Add([]byte{3, 0, 0, 1, 0, 0, 0, 0, 1, 2, 1, 1, 0, 2, 1}, "refund store", 0)
	f.Add([]byte("a graph from some bytes, long enough for a few nodes and edges"), "HTTPServer get", 150)
	f.Add([]byte{9, 1, 1, 2, 2, 8, 9, 3, 1, 1, 2, 10, 11, 4}, "İ K ſ", 100000)
	// found and shrunk by the fuzzer while hunting two planted bugs
	f.Add([]byte("111"), "ref", 0)
	f.Add([]byte("001"), "0", 0)
	f.Fuzz(func(t *testing.T, data []byte, question string, budget int) {
		s, err := store.Open(t.TempDir(), "k")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Replace(graphFrom(data), true); err != nil {
			t.Skip(err) // the schema door refused the batch
		}
		if err := s.BuildIndex(); err != nil {
			t.Fatal(err)
		}
		nodes, err := s.Nodes()
		if err != nil {
			t.Fatal(err)
		}
		edges, err := s.Edges()
		if err != nil {
			t.Fatal(err)
		}
		if len(nodes) == 0 {
			t.Skip("empty graph")
		}
		w, ok := s.OpenWordSession()
		if !ok {
			t.Fatal("the index just built does not open")
		}
		defer w.Close()
		// also ask for a node by its own name, which random text rarely does
		own := nodes[len(data)%len(nodes)].Label
		for _, q := range []string{question, own, strings.ToUpper(own), nodes[0].ID} {
			want, _ := json.Marshal(query.Run(nodes, edges, q, budget))
			res, ok := query.RunWords([]query.Part{{Words: w}}, q, budget)
			if !ok {
				t.Fatalf("one store, index just built, and the index lane refused %q", q)
			}
			if got, _ := json.Marshal(res); string(got) != string(want) {
				t.Fatalf("question %q budget %d\n scan  %s\n index %s", q, budget, want, got)
			}
		}
	})
}
