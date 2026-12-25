package store

import (
	"bufio"
	"os"

	"github.com/muthuishere/ctx-optimize/internal/schema"
	"github.com/muthuishere/ctx-optimize/internal/termindex"
)

// Words is a read session over the word index and the node records it points
// at. The graph file is opened once and held, so a gather that replaces it
// mid-answer cannot mix two graphs.
type Words struct {
	*termindex.Index
	s     *Store
	nodes *os.File
	r     *bufio.Reader
}

// OpenWordSession returns ok=false when the word index is absent or stale; the
// caller then reads the whole graph.
func (s *Store) OpenWordSession() (*Words, bool) {
	f, err := os.Open(s.nodesPath())
	if err != nil {
		return nil, false
	}
	ix, ok := s.OpenWords()
	if !ok {
		f.Close()
		return nil, false
	}
	return &Words{Index: ix, s: s, nodes: f, r: bufio.NewReaderSize(f, 8*1024)}, true
}

func (w *Words) Close() {
	w.Index.Close()
	w.nodes.Close()
}

// Node reads the node with this ordinal.
func (w *Words) Node(ord uint32) (schema.Node, error) {
	off, err := w.Offset(ord)
	if err != nil {
		return schema.Node{}, err
	}
	ns, err := readAtOpen[schema.Node](w.nodes, w.r, []int64{off})
	if err != nil {
		return schema.Node{}, err
	}
	return ns[0], nil
}

func (w *Words) EdgesTouchingOrdered(id string) ([]schema.Edge, bool, error) {
	return w.s.EdgesTouchingOrdered(id)
}

// Empty reports whether the store holds no graph file at all: a module that
// was never gathered reads as an empty graph, not as a missing index.
func (s *Store) Empty() bool {
	_, n := os.Stat(s.nodesPath())
	_, e := os.Stat(s.edgesPath())
	return os.IsNotExist(n) && os.IsNotExist(e)
}
