package code

// The per-file extraction cache (ADR 2026-12-25-fast-update). What one file
// contributes (its nodes, edges, call sites, declarations, routes and boundary
// hits) depends only on its bytes, its path and the rules it was read with, so
// an update parses the files that changed and reads the rest back. Resolution
// across files always runs again over the whole set: a new name in one file can
// settle or unsettle a call in any other.
//
// It is a cache and nothing else. An entry is used only when the file's content
// hash, its path and the signature of everything that shapes an extraction all
// match; a damaged entry is parsed again. Failures are never cached.

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/muthuishere/ctx-optimize/internal/boundaries"
	"github.com/muthuishere/ctx-optimize/internal/schema"
	"github.com/muthuishere/ctx-optimize/internal/version"
)

// CacheName is the cache's file name inside a store's index directory, which is
// machine-local: never in the manifest, never pushed.
const CacheName = "extract.cache"

const cacheMagic = "ctx-extract v1\n"

type hash [sha256.Size]byte

// cacheEntry is one file's stored extraction, still encoded.
type cacheEntry struct {
	content hash
	sum     uint32 // of body
	body    []byte
}

type fileCache map[string]cacheEntry // by path relative to the gather's base

// cacheSig covers everything but the file itself that shapes an extraction.
// The binary counts as a whole: a development build has no version to tell it
// from the one before.
func cacheSig(packs []Pack, routes []RoutePack, rules []boundaries.Rule, services map[string]boundaries.Service) (hash, error) {
	h := sha256.New()
	enc := json.NewEncoder(h)
	exe, err := os.Executable()
	if err != nil {
		return hash{}, err
	}
	st, err := os.Stat(exe)
	if err != nil {
		return hash{}, err
	}
	engine, err := ParseSignature()
	if err != nil {
		return hash{}, err
	}
	parts := []any{ExtractorVersion, engine, version.Version, version.Commit, st.Size(), st.ModTime().UnixNano(), routes, rules, services}
	for _, p := range packs {
		wasm, err := os.ReadFile(p.WasmPath)
		if err != nil {
			return hash{}, err
		}
		parts = append(parts, p.Lang, sha256.Sum256(wasm))
	}
	for _, p := range parts {
		if err := enc.Encode(p); err != nil {
			return hash{}, err
		}
	}
	return hash(h.Sum(nil)), nil
}

// readCache returns the entries of a cache written under sig, or nil.
func readCache(path string, sig hash) fileCache {
	data, err := os.ReadFile(path)
	if err != nil || len(data) < len(cacheMagic)+len(sig) || string(data[:len(cacheMagic)]) != cacheMagic ||
		hash(data[len(cacheMagic):len(cacheMagic)+len(sig)]) != sig {
		return nil
	}
	data = data[len(cacheMagic)+len(sig):]
	out := fileCache{}
	take := func(n uint64) []byte {
		if n > uint64(len(data)) {
			data = nil
			return nil
		}
		b := data[:n]
		data = data[n:]
		return b
	}
	for len(data) > 0 {
		n, w := binary.Uvarint(data)
		if w <= 0 {
			break
		}
		take(uint64(w))
		name := take(n)
		content, sum := take(sha256.Size), take(4)
		if sum == nil {
			break
		}
		if n, w = binary.Uvarint(data); w <= 0 {
			break
		}
		take(uint64(w))
		body := take(n)
		if body == nil {
			break // cut short: what came before is still good
		}
		out[string(name)] = cacheEntry{hash(content), binary.LittleEndian.Uint32(sum), body}
	}
	return out
}

// writeCache replaces the cache at path.
func writeCache(path string, sig hash, entries fileCache) error {
	names := make([]string, 0, len(entries))
	for n := range entries {
		names = append(names, n)
	}
	sort.Strings(names)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(f, 1<<20)
	w.WriteString(cacheMagic)
	w.Write(sig[:])
	var b []byte
	for _, n := range names {
		e := entries[n]
		b = binary.AppendUvarint(b[:0], uint64(len(n)))
		b = append(b, n...)
		b = append(b, e.content[:]...)
		b = binary.LittleEndian.AppendUint32(b, e.sum)
		b = binary.AppendUvarint(b, uint64(len(e.body)))
		w.Write(b)
		w.Write(e.body)
	}
	err = w.Flush()
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// readBack splits files into the results known already holds and the files still
// to parse, and carries the used entries into fresh.
func readBack(base string, files []string, known, fresh fileCache) (held []fileResult, parse []string) {
	type slot struct {
		res   fileResult
		entry cacheEntry
		ok    bool
	}
	slots := make([]slot, len(files))
	workers := min(runtime.GOMAXPROCS(0), len(files))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= len(files) {
					return
				}
				e, ok := known[relPath(base, files[i])]
				if !ok {
					continue
				}
				src, err := os.ReadFile(files[i])
				if err != nil || sha256.Sum256(src) != e.content {
					continue
				}
				if r, ok := e.result(files[i]); ok {
					slots[i] = slot{r, e, true}
				}
			}
		}()
	}
	wg.Wait()
	for i, s := range slots {
		if !s.ok {
			parse = append(parse, files[i])
			continue
		}
		held = append(held, s.res)
		fresh[relPath(base, files[i])] = s.entry
	}
	return held, parse
}

// relPath is a file's identity in the graph.
func relPath(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		rel = path
	}
	return filepath.ToSlash(rel)
}

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

func newEntry(content hash, r *fileResult) cacheEntry {
	body := encodeResult(r)
	return cacheEntry{content, crc32.Checksum(body, castagnoli), body}
}

// result decodes the entry, or reports that it is damaged.
func (e cacheEntry) result(path string) (fileResult, bool) {
	if crc32.Checksum(e.body, castagnoli) != e.sum {
		return fileResult{}, false
	}
	r, err := decodeResult(e.body)
	r.path = path
	return r, err == nil
}

// The body: a table of the file's strings, then the records, which name strings
// by their place in the table.

type encoder struct {
	at   map[string]uint64
	strs []string
	out  []byte
}

func (e *encoder) num(v uint64) { e.out = binary.AppendUvarint(e.out, v) }

func (e *encoder) str(s string) {
	i, ok := e.at[s]
	if !ok {
		i = uint64(len(e.strs))
		e.at[s] = i
		e.strs = append(e.strs, s)
	}
	e.num(i)
}

func (e *encoder) flag(b bool) {
	if b {
		e.num(1)
	} else {
		e.num(0)
	}
}

// size writes a length that keeps nil apart from empty.
func (e *encoder) size(n int, isNil bool) {
	if isNil {
		e.num(0)
	} else {
		e.num(uint64(n) + 1)
	}
}

func (e *encoder) dict(m map[string]string) {
	e.size(len(m), m == nil)
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		e.str(k)
		e.str(m[k])
	}
}

func (e *encoder) node(n *schema.Node) {
	for _, s := range [...]string{n.ID, n.Label, n.Kind, n.FileType, n.Source, n.Location, n.Scope} {
		e.str(s)
	}
	e.dict(n.Metadata)
}

func encodeResult(r *fileResult) []byte {
	e := &encoder{at: map[string]uint64{}}
	e.size(len(r.nodes), r.nodes == nil)
	for i := range r.nodes {
		e.node(&r.nodes[i])
	}
	e.size(len(r.edges), r.edges == nil)
	for i := range r.edges {
		x := &r.edges[i]
		for _, s := range [...]string{x.Source, x.Target, x.Relation, x.Confidence} {
			e.str(s)
		}
		switch x.Weight {
		case 0:
			e.num(0)
		case 1:
			e.num(1)
		default:
			e.num(2)
			e.num(math.Float64bits(x.Weight))
		}
		e.dict(x.Metadata)
	}
	e.size(len(r.calls), r.calls == nil)
	for _, c := range r.calls {
		for _, s := range [...]string{c.callerID, c.callee, c.recv, c.file} {
			e.str(s)
		}
	}
	e.size(len(r.decls), r.decls == nil)
	for _, d := range r.decls {
		for _, s := range [...]string{d.id, d.label, d.owner, d.file, d.ns} {
			e.str(s)
		}
	}
	e.size(len(r.routes), r.routes == nil)
	for i := range r.routes {
		t := &r.routes[i]
		e.node(&t.node)
		for _, s := range [...]string{t.handlerID, t.handlerName, t.channel, t.file} {
			e.str(s)
		}
	}
	e.size(len(r.bhits), r.bhits == nil)
	for _, h := range r.bhits {
		e.str(h.Rule)
		e.str(h.File)
		e.num(uint64(h.Line))
		e.str(h.Identifier)
		e.flag(h.Dynamic)
		e.str(h.SvcID)
		e.str(h.Sym)
	}
	e.size(len(r.scopeNames), r.scopeNames == nil)
	ids := make([]string, 0, len(r.scopeNames))
	for id := range r.scopeNames {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		e.str(id)
		names := make([]string, 0, len(r.scopeNames[id]))
		for n, in := range r.scopeNames[id] {
			if in {
				names = append(names, n)
			}
		}
		sort.Strings(names)
		e.num(uint64(len(names)))
		for _, n := range names {
			e.str(n)
		}
	}

	head := binary.AppendUvarint(nil, uint64(len(e.strs)))
	for _, s := range e.strs {
		head = binary.AppendUvarint(head, uint64(len(s)))
	}
	for _, s := range e.strs {
		head = append(head, s...)
	}
	return append(head, e.out...)
}

type decoder struct {
	in   []byte
	strs []string
	bad  bool
}

func (d *decoder) num() uint64 {
	v, n := binary.Uvarint(d.in)
	if n <= 0 {
		d.bad = true
		d.in = nil
		return 0
	}
	d.in = d.in[n:]
	return v
}

func (d *decoder) str() string {
	i := d.num()
	if i >= uint64(len(d.strs)) {
		d.bad = true
		return ""
	}
	return d.strs[i]
}

// size reads a length written by encoder.size. No record is under one byte, so
// a length beyond the input is damage, not a reason to allocate.
func (d *decoder) size() (n int, isNil bool) {
	v := d.num()
	if v == 0 {
		return 0, true
	}
	if v-1 > uint64(len(d.in)) {
		d.bad = true
		return 0, true
	}
	return int(v - 1), false
}

func (d *decoder) dict() map[string]string {
	n, isNil := d.size()
	if isNil {
		return nil
	}
	m := make(map[string]string, n)
	for range n {
		k := d.str()
		m[k] = d.str()
	}
	return m
}

func (d *decoder) node() schema.Node {
	return schema.Node{ID: d.str(), Label: d.str(), Kind: d.str(), FileType: d.str(),
		Source: d.str(), Location: d.str(), Scope: d.str(), Metadata: d.dict()}
}

func list[T any](d *decoder, one func() T) []T {
	n, isNil := d.size()
	if isNil {
		return nil
	}
	out := make([]T, 0, n)
	for range n {
		out = append(out, one())
		if d.bad {
			return nil
		}
	}
	return out
}

func decodeResult(body []byte) (fileResult, error) {
	d := &decoder{in: body}
	n := d.num()
	if n > uint64(len(d.in)) {
		return fileResult{}, io.ErrUnexpectedEOF
	}
	sizes := make([]int, n)
	total := 0
	for i := range sizes {
		s := d.num()
		if s > uint64(len(body)) {
			return fileResult{}, io.ErrUnexpectedEOF
		}
		sizes[i] = int(s)
		total += int(s)
	}
	if d.bad || total > len(d.in) {
		return fileResult{}, io.ErrUnexpectedEOF
	}
	text := string(d.in[:total])
	d.in = d.in[total:]
	d.strs = make([]string, n)
	for i, s := range sizes {
		d.strs[i], text = text[:s], text[s:]
	}
	var r fileResult
	r.nodes = list(d, d.node)
	r.edges = list(d, func() schema.Edge {
		x := schema.Edge{Source: d.str(), Target: d.str(), Relation: d.str(), Confidence: d.str()}
		switch d.num() {
		case 0:
		case 1:
			x.Weight = 1
		default:
			x.Weight = math.Float64frombits(d.num())
		}
		x.Metadata = d.dict()
		return x
	})
	r.calls = list(d, func() callSite {
		return callSite{callerID: d.str(), callee: d.str(), recv: d.str(), file: d.str()}
	})
	r.decls = list(d, func() declRef {
		return declRef{id: d.str(), label: d.str(), owner: d.str(), file: d.str(), ns: d.str()}
	})
	r.routes = list(d, func() routeSite {
		return routeSite{node: d.node(), handlerID: d.str(), handlerName: d.str(), channel: d.str(), file: d.str()}
	})
	r.bhits = list(d, func() boundaries.Hit {
		return boundaries.Hit{Rule: d.str(), File: d.str(), Line: int(d.num()), Identifier: d.str(),
			Dynamic: d.num() == 1, SvcID: d.str(), Sym: d.str()}
	})
	if n, isNil := d.size(); !isNil {
		r.scopeNames = make(map[string]map[string]bool, n)
		for range n {
			id := d.str()
			names := map[string]bool{}
			for k := d.num(); k > 0 && !d.bad; k-- {
				names[d.str()] = true
			}
			r.scopeNames[id] = names
		}
	}
	if d.bad || len(d.in) != 0 {
		return fileResult{}, errors.New("damaged cache entry")
	}
	return r, nil
}
