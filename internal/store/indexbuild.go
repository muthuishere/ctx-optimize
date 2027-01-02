package store

// Building the lookup index (ADR 2026-08-05-query-at-scale; made parallel and
// given the word index by ADR 2026-12-25-fast-update).

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/muthuishere/ctx-optimize/internal/termindex"
)

// keyOff is one index entry before it is written: a key and a line's offset.
type keyOff struct {
	key string
	off int64
}

func cmpKeyOff(a, b keyOff) int {
	if c := strings.Compare(a.key, b.key); c != 0 {
		return c
	}
	switch {
	case a.off < b.off:
		return -1
	case a.off > b.off:
		return 1
	}
	return 0
}

// scanLines cuts an ndjson file at line ends and runs fn over the parts at
// once, returning the results in file order. The bytes handed to fn stay valid.
func scanLines[T any](path string, fn func(line []byte, off int64) T) ([]T, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	parts := runtime.GOMAXPROCS(0)
	if len(data) < 1<<20 {
		parts = 1
	}
	out := make([][]T, parts)
	var wg sync.WaitGroup
	start := 0
	for p := 0; p < parts && start < len(data); p++ {
		end := len(data)
		if p < parts-1 {
			end = max(start, (p+1)*len(data)/parts)
			if i := bytes.IndexByte(data[end:], '\n'); i >= 0 {
				end += i + 1
			} else {
				end = len(data)
			}
		}
		wg.Add(1)
		go func(p, lo, hi int) {
			defer wg.Done()
			for lo < hi {
				line, next := data[lo:hi], hi
				if i := bytes.IndexByte(line, '\n'); i >= 0 {
					line, next = line[:i], lo+i+1
				}
				if len(bytes.TrimSpace(line)) > 0 {
					out[p] = append(out[p], fn(line, int64(lo)))
				}
				lo = next
			}
		}(p, start, end)
		start = end
	}
	wg.Wait()
	return slices.Concat(out...), nil
}

// sortKeys orders entries by key, then offset. Sorted halves are merged, so
// all cores share the work; input already in order (the graph's own key) is
// returned as is.
func sortKeys(xs []keyOff) []keyOff {
	if slices.IsSortedFunc(xs, cmpKeyOff) {
		return xs
	}
	depth := 0
	for p := runtime.GOMAXPROCS(0); p > 1; p /= 2 {
		depth++
	}
	buf := make([]keyOff, len(xs))
	sortHalves(xs, buf, depth)
	return xs
}

func sortHalves(xs, buf []keyOff, depth int) {
	if depth == 0 || len(xs) < 4096 {
		slices.SortFunc(xs, cmpKeyOff)
		return
	}
	m := len(xs) / 2
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); sortHalves(xs[:m], buf[:m], depth-1) }()
	sortHalves(xs[m:], buf[m:], depth-1)
	wg.Wait()
	copy(buf, xs)
	a, b := buf[:m], buf[m:]
	for i := range xs {
		if len(b) == 0 || (len(a) > 0 && cmpKeyOff(a[0], b[0]) <= 0) {
			xs[i], a = a[0], a[1:]
		} else {
			xs[i], b = b[0], b[1:]
		}
	}
}

// writeIndex serializes key -> offsets as sorted plain text, atomically: one
// line per key, its offsets ascending.
func writeIndex(path, header string, xs []keyOff) error {
	xs = sortKeys(xs)
	return writeAtomic(path, func(w *bufio.Writer) error {
		w.WriteString(header)
		w.WriteByte('\n')
		var num []byte
		for i, x := range xs {
			if i == 0 || xs[i-1].key != x.key {
				if i > 0 {
					w.WriteByte('\n')
				}
				// A key containing a tab or newline would break the line format. Such
				// keys exist (kernel config labels carry tabs), so they are stored
				// JSON-quoted and decoded on read — never silently dropped.
				if strings.ContainsAny(x.key, "\t\n") {
					b, _ := json.Marshal(x.key)
					w.Write(b)
				} else {
					w.WriteString(x.key)
				}
			}
			w.WriteByte('\t')
			num = strconv.AppendInt(num[:0], x.off, 10)
			w.Write(num)
		}
		if len(xs) > 0 {
			w.WriteByte('\n')
		}
		return nil // write errors stick to w and surface at its Flush
	})
}

// writeAtomic writes a file beside path and renames it into place.
func writeAtomic(path string, fill func(w *bufio.Writer) error) error {
	f, err := createTemp(path) // unique per writer — see store.go createTemp
	if err != nil {
		return err
	}
	tmp := f.Name()
	w := bufio.NewWriterSize(f, 1<<20)
	err = fill(w)
	if ferr := w.Flush(); err == nil {
		err = ferr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

var metadataKey = []byte(`"metadata":{`)

func wordRec(line []byte, off int64) termindex.Rec {
	// Metadata may hold any key, so the node's own fields are read before it.
	// Inside a JSON string these quotes would be escaped, so the cut is exact.
	head, meta := line, []byte(nil)
	if i := bytes.Index(line, metadataKey); i >= 0 {
		head, meta = line[:i], line[i:]
	}
	return termindex.Rec{
		ID: jsonField(head, "id"), Label: jsonField(head, "label"), Kind: jsonField(head, "kind"),
		Source: jsonField(head, "source"), Identifier: jsonField(meta, "identifier"), Off: off,
	}
}

// BuildIndex rebuilds every index for this store from the graph on disk.
// Called after a gather writes the graph; safe to call any time.
func (s *Store) BuildIndex() error {
	return s.Locked(func(s *Store) error { return s.buildIndex() })
}

func (s *Store) buildIndex() error {
	if err := os.MkdirAll(s.indexDir(), 0o755); err != nil {
		return err
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); errs[0] = s.indexNodes() }()
	go func() { defer wg.Done(); errs[1] = s.indexEdges() }()
	wg.Wait()
	if errs[0] != nil {
		return errs[0]
	}
	return errs[1]
}

// together runs the writers at once and returns the first error, in order.
func together(fns ...func() error) error {
	errs := make([]error, len(fns))
	var wg sync.WaitGroup
	for i, fn := range fns {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = fn() }()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) indexNodes() error {
	if _, err := os.Stat(s.nodesPath()); err != nil {
		return nil
	}
	hdr, err := buildStamp(s.nodesPath())
	if err != nil {
		return err
	}
	recs, err := scanLines(s.nodesPath(), wordRec)
	if err != nil {
		return err
	}
	return together(
		func() error {
			// Labels are keyed LOWERCASED because ResolveVia matches them with
			// strings.EqualFold. A case-sensitive index would silently fail to
			// resolve `alpha` -> `Alpha` — findable by the old path, unfindable by
			// the new one, which is a changed answer.
			xs := make([]keyOff, 0, len(recs))
			for i := range recs {
				if l := recs[i].Label; l != "" {
					xs = append(xs, keyOff{strings.ToLower(l), recs[i].Off})
				}
			}
			return writeIndex(filepath.Join(s.indexDir(), labelsIndex), hdr, xs)
		},
		func() error {
			// IDs are case-SENSITIVE: ResolveVia's first tier is `ID == name`.
			xs := make([]keyOff, 0, len(recs))
			for i := range recs {
				if id := recs[i].ID; id != "" {
					xs = append(xs, keyOff{id, recs[i].Off})
				}
			}
			return writeIndex(filepath.Join(s.indexDir(), idsIndex), hdr, xs)
		},
		func() error {
			return writeAtomic(filepath.Join(s.indexDir(), wordsIndex), func(w *bufio.Writer) error {
				return termindex.Write(w, wordsHeader(hdr), recs)
			})
		},
	)
}

func (s *Store) indexEdges() error {
	if _, err := os.Stat(s.edgesPath()); err != nil {
		return nil
	}
	hdr, err := buildStamp(s.edgesPath())
	if err != nil {
		return err
	}
	type ends struct {
		src, tgt string
		off      int64
	}
	recs, err := scanLines(s.edgesPath(), func(line []byte, off int64) ends {
		return ends{jsonField(line, "source"), jsonField(line, "target"), off}
	})
	if err != nil {
		return err
	}
	by := func(name string, key func(*ends) string) func() error {
		return func() error {
			xs := make([]keyOff, 0, len(recs))
			for i := range recs {
				if k := key(&recs[i]); k != "" {
					xs = append(xs, keyOff{k, recs[i].off})
				}
			}
			return writeIndex(filepath.Join(s.indexDir(), name), hdr, xs)
		}
	}
	return together(
		by(edgesBySrc, func(e *ends) string { return e.src }),
		by(edgesByTgt, func(e *ends) string { return e.tgt }),
	)
}

// OpenWords opens the word index, or ok=false when it is absent or does not
// match the graph on disk.
func (s *Store) OpenWords() (*termindex.Index, bool) {
	hdr, ok := readStamp(s.nodesPath())
	if !ok {
		return nil, false
	}
	return termindex.Open(filepath.Join(s.indexDir(), wordsIndex), wordsHeader(hdr))
}
