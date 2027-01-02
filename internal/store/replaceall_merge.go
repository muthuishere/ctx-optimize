package store

// ReplaceAll by ordered merge (ADR 2026-12-25-fast-update).
//
// The map version puts every record of the graph in a Go map, applies the
// batches, then orders the maps again: on go-kubernetes (334k nodes, 646k
// edges) that was 3.6 s of a one-file update, on one core. But the file on disk
// is already ordered, and what happens to ONE key depends only on that key's
// old record and the records the batches carry for it. So the key space is cut
// into shards, each shard merges its slice of the old file with its slice of
// every batch, and encodes the survivors straight to bytes. No maps, no second
// sort, all cores.
//
// replaceAllMaps stays: it is the definition of the answer (the tests hold the
// two byte-identical) and the fallback for anything this path will not vouch
// for: a file that is not strictly ordered, an id holding a NUL byte (the key
// separator), or a batch that trips the shrink guard.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/muthuishere/ctx-optimize/internal/schema"
)

func cmpNode(a, b *schema.Node) int { return strings.Compare(a.ID, b.ID) }

func cmpEdge(a, b *schema.Edge) int {
	if c := strings.Compare(a.Source, b.Source); c != 0 {
		return c
	}
	if c := strings.Compare(a.Target, b.Target); c != 0 {
		return c
	}
	return strings.Compare(a.Relation, b.Relation)
}

func nodeHasNUL(n *schema.Node) bool { return strings.IndexByte(n.ID, 0) >= 0 }
func edgeHasNUL(e *schema.Edge) bool {
	return strings.IndexByte(e.Source, 0) >= 0 || strings.IndexByte(e.Target, 0) >= 0 || strings.IndexByte(e.Relation, 0) >= 0
}

// mergeKind is what the merge needs to know about a record type.
type mergeKind[T any] struct {
	cmp    func(a, b *T) int
	hasNUL func(*T) bool
	meta   func(*T) *map[string]string
}

var nodeKind = mergeKind[schema.Node]{cmpNode, nodeHasNUL, func(n *schema.Node) *map[string]string { return &n.Metadata }}
var edgeKind = mergeKind[schema.Edge]{cmpEdge, edgeHasNUL, func(e *schema.Edge) *map[string]string { return &e.Metadata }}

// parallelRanges runs fn over [0,n) cut into up to GOMAXPROCS contiguous parts.
func parallelRanges(n int, fn func(part, lo, hi int)) {
	parts := runtime.GOMAXPROCS(0)
	if n < 4096 {
		parts = 1
	}
	chunk := (n + parts - 1) / max(parts, 1)
	var wg sync.WaitGroup
	for p := 0; p*chunk < n; p++ {
		wg.Add(1)
		go func(p int) {
			defer wg.Done()
			fn(p, p*chunk, min((p+1)*chunk, n))
		}(p)
	}
	wg.Wait()
}

// strictlyOrdered reports whether xs is ordered by key with no repeats and no
// key holds a NUL byte.
func (k mergeKind[T]) strictlyOrdered(xs []T) bool {
	var bad atomic.Bool
	parallelRanges(len(xs), func(_, lo, hi int) {
		for i := lo; i < hi; i++ {
			if k.hasNUL(&xs[i]) || (i > 0 && k.cmp(&xs[i-1], &xs[i]) >= 0) {
				bad.Store(true)
				return
			}
		}
	})
	return !bad.Load()
}

// ordered returns xs ordered by key, equal keys in input order (the last one
// wins, as it does in a map). ok=false when a key holds a NUL byte.
func (k mergeKind[T]) ordered(xs []T) ([]T, bool) {
	var nul, unsorted atomic.Bool
	parallelRanges(len(xs), func(_, lo, hi int) {
		for i := lo; i < hi; i++ {
			if k.hasNUL(&xs[i]) {
				nul.Store(true)
				return
			}
			if i > 0 && k.cmp(&xs[i-1], &xs[i]) > 0 {
				unsorted.Store(true)
			}
		}
	})
	if nul.Load() {
		return nil, false
	}
	if !unsorted.Load() {
		return xs, true
	}
	// Sort positions, not records: a record is ten words wide.
	idx := make([]int32, len(xs))
	for i := range idx {
		idx[i] = int32(i)
	}
	slices.SortFunc(idx, func(a, b int32) int {
		if c := k.cmp(&xs[a], &xs[b]); c != 0 {
			return c
		}
		return int(a - b)
	})
	out := make([]T, len(xs))
	for i, j := range idx {
		out[i] = xs[j]
	}
	return out, true
}

type mergeInput[T any] struct {
	producer string
	items    []T
}

// batchCounts is what the caller reports and guards on, per batch.
type batchCounts struct{ prev, added, pruned int }

// mergeShards applies the batches in order and returns the encoded survivors,
// shard by shard. Inputs must be ordered (see ordered/strictlyOrdered).
func mergeShards[T any](k mergeKind[T], old []T, batches []mergeInput[T]) ([]*bytes.Buffer, []batchCounts, error) {
	// Cut points come from the longest list, so shards are even where the work is.
	longest := old
	for _, b := range batches {
		if len(b.items) > len(longest) {
			longest = b.items
		}
	}
	shards := runtime.GOMAXPROCS(0)
	if len(longest) < 4096 {
		shards = 1
	}
	// cuts[s] holds, per list, where shard s starts.
	lists := append([][]T{old}, make([][]T, len(batches))...)
	for i, b := range batches {
		lists[i+1] = b.items
	}
	cuts := make([][]int, shards+1)
	for s := range cuts {
		cuts[s] = make([]int, len(lists))
		for l := range lists {
			switch s {
			case 0:
			case shards:
				cuts[s][l] = len(lists[l])
			default:
				at := &longest[s*len(longest)/shards]
				pos, _ := slices.BinarySearchFunc(lists[l], at, func(x T, t *T) int { return k.cmp(&x, t) })
				// BinarySearchFunc returns the FIRST position that is >= at, so
				// every copy of a key lands in one shard.
				cuts[s][l] = pos
			}
		}
	}

	bufs := make([]*bytes.Buffer, shards)
	counts := make([][]batchCounts, shards)
	errs := make([]error, shards)
	var wg sync.WaitGroup
	for s := 0; s < shards; s++ {
		wg.Add(1)
		go func(s int) {
			defer wg.Done()
			bufs[s], counts[s], errs[s] = mergeShard(k, lists, batches, cuts[s], cuts[s+1])
		}(s)
	}
	wg.Wait()
	total := make([]batchCounts, len(batches))
	for s := range counts {
		if errs[s] != nil {
			return nil, nil, errs[s]
		}
		for b, c := range counts[s] {
			total[b].prev += c.prev
			total[b].added += c.added
			total[b].pruned += c.pruned
		}
	}
	return bufs, total, nil
}

func mergeShard[T any](k mergeKind[T], lists [][]T, batches []mergeInput[T], from, to []int) (*bytes.Buffer, []batchCounts, error) {
	buf := &bytes.Buffer{}
	enc := json.NewEncoder(buf)
	counts := make([]batchCounts, len(batches))
	pos := slices.Clone(from)
	// An edge or node with no metadata gets only the producer: share that map.
	bare := make([]map[string]string, len(batches))
	for b := range batches {
		bare[b] = map[string]string{"producer": batches[b].producer}
	}
	for {
		// The smallest key any list still holds.
		var key *T
		for l := range lists {
			if pos[l] < to[l] {
				if x := &lists[l][pos[l]]; key == nil || k.cmp(x, key) < 0 {
					key = x
				}
			}
		}
		if key == nil {
			return buf, counts, nil
		}
		// Replay the batches for this one key, exactly as the maps would.
		var cur T
		live, known, producer := false, false, ""
		if pos[0] < to[0] && k.cmp(&lists[0][pos[0]], key) == 0 {
			cur, live, known = lists[0][pos[0]], true, true
			producer = (*k.meta(&cur))["producer"]
			pos[0]++
		}
		for b := range batches {
			l, has := b+1, -1
			for pos[l] < to[l] && k.cmp(&lists[l][pos[l]], key) == 0 {
				has = pos[l] // the last copy wins
				pos[l]++
			}
			if live && producer == batches[b].producer {
				counts[b].prev++
				live = false
				if has < 0 {
					counts[b].pruned++
				}
			}
			if has < 0 {
				continue
			}
			if !known {
				counts[b].added++
				known = true
			}
			cur, live = lists[l][has], true
			m := k.meta(&cur)
			if p := (*m)["producer"]; p != "" {
				producer = p
				continue
			}
			producer = batches[b].producer
			if len(*m) == 0 {
				*m = bare[b]
				continue
			}
			// A copy: the batch's map may be shared, and shards run in parallel.
			stamped := make(map[string]string, len(*m)+1)
			for mk, mv := range *m {
				stamped[mk] = mv
			}
			stamped["producer"] = producer
			*m = stamped
		}
		if live {
			if err := enc.Encode(&cur); err != nil {
				return nil, nil, err
			}
		}
	}
}

// stageShards is stageNDJSON for records that are already encoded: same temp
// file, same content hash taken from the bytes on their way out.
func stageShards(path string, bufs []*bytes.Buffer) (staged, error) {
	f, err := createTemp(path)
	if err != nil {
		return staged{}, err
	}
	tmp := f.Name()
	h := sha256.New()
	hashed := make(chan struct{})
	go func() {
		defer close(hashed)
		for _, b := range bufs {
			h.Write(b.Bytes())
		}
	}()
	for _, b := range bufs {
		if _, werr := f.Write(b.Bytes()); werr != nil && err == nil {
			err = werr
		}
	}
	<-hashed
	if cerr := f.Close(); cerr != nil && err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return staged{}, err
	}
	return staged{tmp, path, hex.EncodeToString(h.Sum(nil))}, nil
}

// replaceAllMerge returns ok=false, having written nothing, when it will not
// vouch for the answer; the caller then takes the map path.
func (s *Store) replaceAllMerge(nodes []schema.Node, edges []schema.Edge, checked []checkedBatch, force bool) (results []ReplaceResult, ok bool, err error) {
	var nb []mergeInput[schema.Node]
	var eb []mergeInput[schema.Edge]
	var at []int // merge input -> position in results
	results = make([]ReplaceResult, len(checked))
	for i, c := range checked {
		results[i] = ReplaceResult{Producer: c.batch.Producer, Err: c.err}
		if c.err != nil {
			continue
		}
		at = append(at, i)
		nb = append(nb, mergeInput[schema.Node]{c.batch.Producer, c.accepted.Nodes})
		eb = append(eb, mergeInput[schema.Edge]{c.batch.Producer, c.accepted.Edges})
	}
	if len(at) == 0 {
		return results, true, nil
	}

	var nbufs, ebufs []*bytes.Buffer
	var counts []batchCounts
	var nerr, eerr error
	nok, eok := false, false
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if nok = orderInputs(nodeKind, nodes, nb); nok {
			nbufs, counts, nerr = mergeShards(nodeKind, nodes, nb)
		}
	}()
	go func() {
		defer wg.Done()
		if eok = orderInputs(edgeKind, edges, eb); eok {
			ebufs, _, eerr = mergeShards(edgeKind, edges, eb)
		}
	}()
	wg.Wait()
	if !nok || !eok {
		return nil, false, nil
	}
	if nerr != nil || eerr != nil {
		return nil, false, nil // unencodable record: let the map path report it
	}
	for i, c := range counts {
		if c.prev > 0 && len(nb[i].items)*2 < c.prev && !force {
			return nil, false, nil // refused batches change what later ones see
		}
		results[at[i]].Added, results[at[i]].Pruned = c.added, c.pruned
	}
	var nf, ef staged
	wg.Add(2)
	go func() { defer wg.Done(); nf, nerr = stageShards(s.nodesPath(), nbufs) }()
	go func() { defer wg.Done(); ef, eerr = stageShards(s.edgesPath(), ebufs) }()
	wg.Wait()
	if err := errors.Join(nerr, eerr); err != nil {
		os.Remove(nf.tmp) // the one that worked, if either did ("" is a no-op)
		os.Remove(ef.tmp)
		return nil, true, s.keptOld(err)
	}
	if err := swapBoth(nf, ef); err != nil {
		return nil, true, err
	}
	return results, true, nil
}

func orderInputs[T any](k mergeKind[T], old []T, batches []mergeInput[T]) bool {
	if !k.strictlyOrdered(old) {
		return false
	}
	for i := range batches {
		sorted, ok := k.ordered(batches[i].items)
		if !ok {
			return false
		}
		batches[i].items = sorted
	}
	return true
}
