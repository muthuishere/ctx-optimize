package termindex

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"hash/fnv"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unicode"
)

// Rec is what the index needs from one node, in graph-file order. Its position
// in the slice is the node's ordinal; the graph is ordered by id, so a lower
// ordinal is a lower id.
type Rec struct {
	ID, Label, Kind, Source, Identifier string
	Off                                 int64 // byte offset of the node's line
}

// File layout: the caller's header line, then a table of counts, then
//
//	vocabulary  per word, in byte order: length, word, node count, postings length
//	flags       one byte per node
//	offsets     8 bytes per node
//	names       12 bytes per entry (hash of a folded name, ordinal), ordered
//	postings    per word: gaps between ordinals
//
// Vocabulary and flags are read whole; the rest is read a piece at a time.
const tableSize = 5 * 8 // nodes, words, vocabulary bytes, names, postings bytes

const nameSize = 12

// foldHash hashes a string so that two strings equal under strings.EqualFold
// hash alike. A hit is a candidate: the reader compares the real strings.
func foldHash(s string) uint64 {
	h := fnv.New64a()
	var b [4]byte
	for _, r := range s {
		low := r
		for x := unicode.SimpleFold(r); x != r; x = unicode.SimpleFold(x) {
			low = min(low, x)
		}
		binary.LittleEndian.PutUint32(b[:], uint32(low))
		h.Write(b[:])
	}
	return h.Sum64()
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

type name struct {
	hash uint64
	ord  uint32
}

func cmpName(a, b name) int {
	switch {
	case a.hash < b.hash:
		return -1
	case a.hash > b.hash:
		return 1
	}
	return int(int64(a.ord) - int64(b.ord))
}

// Write serializes the index of recs.
func Write(out io.Writer, header string, recs []Rec) error {
	parts := max(1, min(runtime.GOMAXPROCS(0), len(recs)/2048+1))
	chunk := (len(recs) + parts - 1) / parts
	words := make([]map[string][]uint32, parts)
	names := make([][]name, parts)
	flags := make([]byte, len(recs))
	var wg sync.WaitGroup
	for p := 0; p < parts; p++ {
		wg.Add(1)
		go func(p int) {
			defer wg.Done()
			m := map[string][]uint32{}
			for i := p * chunk; i < min((p+1)*chunk, len(recs)); i++ {
				r := &recs[i]
				flags[i] = Flags(r.ID, r.Label, r.Kind, r.Source)
				for _, t := range Tokenize(r.Label + " " + r.Source) {
					l := m[t]
					if len(l) == 0 || l[len(l)-1] != uint32(i) { // a word counts once per node
						m[t] = append(l, uint32(i))
					}
				}
				at := len(names[p])
				add := func(s string) {
					if s == "" {
						return
					}
					n := name{foldHash(s), uint32(i)}
					if !slices.Contains(names[p][at:], n) {
						names[p] = append(names[p], n)
					}
					// A few letters lower-case to one they do not fold to.
					if low := strings.ToLower(s); low != s && !isASCII(s) {
						if n.hash = foldHash(low); !slices.Contains(names[p][at:], n) {
							names[p] = append(names[p], n)
						}
					}
				}
				add(r.ID)
				add(r.Label)
				add(r.Identifier)
				if DeclKinds[r.Kind] && r.Kind != "file" {
					// A member answers to its bare name: Store.Merge to "merge".
					for rest := r.Label; ; {
						_, after, ok := strings.Cut(rest, ".")
						if !ok {
							break
						}
						add(after)
						rest = after
					}
				}
			}
			words[p] = m
		}(p)
	}
	wg.Wait()

	all := map[string]struct{}{}
	for _, m := range words {
		for t := range m {
			all[t] = struct{}{}
		}
	}
	vocab := make([]string, 0, len(all))
	for t := range all {
		vocab = append(vocab, t)
	}
	slices.Sort(vocab)
	var vb, pb []byte
	for _, t := range vocab {
		start, df, last := len(pb), 0, uint32(0)
		for _, m := range words { // parts are in ordinal order
			for _, o := range m[t] {
				pb = binary.AppendUvarint(pb, uint64(o-last))
				last = o
				df++
			}
		}
		vb = binary.AppendUvarint(vb, uint64(len(t)))
		vb = append(vb, t...)
		vb = binary.AppendUvarint(vb, uint64(df))
		vb = binary.AppendUvarint(vb, uint64(len(pb)-start))
	}
	allNames := slices.Concat(names...)
	slices.SortFunc(allNames, cmpName)

	w := bufio.NewWriterSize(out, 1<<20)
	w.WriteString(header)
	w.WriteByte('\n')
	var b [nameSize]byte
	u64 := func(v uint64) { binary.LittleEndian.PutUint64(b[:8], v); w.Write(b[:8]) }
	for _, v := range [...]int{len(recs), len(vocab), len(vb), len(allNames), len(pb)} {
		u64(uint64(v))
	}
	w.Write(vb)
	w.Write(flags)
	for i := range recs {
		u64(uint64(recs[i].Off))
	}
	for _, n := range allNames {
		binary.LittleEndian.PutUint64(b[:8], n.hash)
		binary.LittleEndian.PutUint32(b[8:], n.ord)
		w.Write(b[:])
	}
	w.Write(pb)
	return w.Flush()
}

// Index is an open word index. Opening reads only the table of counts: a name
// lookup needs neither the vocabulary nor the flags, which are read on first use.
type Index struct {
	f     *os.File
	nodes int
	names int64 // entries

	headLen, vocabLen, wordsN               int64
	offsetsAt, namesAt, postsAt, postsBytes int64

	flags  []byte   // by ordinal
	words  []string // in byte order
	df     []uint32 // nodes carrying words[i]
	postAt []int64  // where words[i]'s postings start; one extra entry
}

// Open opens an index whose first line is header. Anything else (absent, stale,
// cut short, another version) is ok=false and the caller scans.
func Open(path, header string) (*Index, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	ix := &Index{f: f}
	if !ix.open(header) {
		f.Close()
		return nil, false
	}
	return ix, true
}

func (ix *Index) open(header string) bool {
	st, err := ix.f.Stat()
	if err != nil {
		return false
	}
	head := make([]byte, len(header)+1+tableSize)
	if _, err := io.ReadFull(ix.f, head); err != nil || !bytes.Equal(head[:len(header)+1], []byte(header+"\n")) {
		return false
	}
	var t [5]int64
	for i := range t {
		t[i] = int64(binary.LittleEndian.Uint64(head[len(header)+1+i*8:]))
		if t[i] < 0 || t[i] > st.Size() {
			return false
		}
	}
	ix.nodes, ix.wordsN, ix.vocabLen, ix.names, ix.postsBytes = int(t[0]), t[1], t[2], t[3], t[4]
	ix.headLen = int64(len(head))
	ix.offsetsAt = ix.headLen + ix.vocabLen + t[0]
	ix.namesAt = ix.offsetsAt + t[0]*8
	ix.postsAt = ix.namesAt + ix.names*nameSize
	return ix.postsAt+ix.postsBytes == st.Size()
}

// Vocabulary returns every word, in byte order, how many nodes carry each, and
// every node's facts (see Flags) by ordinal.
func (ix *Index) Vocabulary() (words []string, df []uint32, flags []byte, err error) {
	if ix.postAt != nil {
		return ix.words, ix.df, ix.flags, nil
	}
	body := make([]byte, ix.vocabLen+int64(ix.nodes))
	if _, err := ix.f.ReadAt(body, ix.headLen); err != nil {
		return nil, nil, nil, err
	}
	text := string(body[:ix.vocabLen])
	words = make([]string, 0, ix.wordsN)
	df = make([]uint32, 0, ix.wordsN)
	postAt := append(make([]int64, 0, ix.wordsN+1), ix.postsAt)
	at, bad := 0, false
	num := func() int64 {
		v, n := binary.Uvarint(body[at:ix.vocabLen])
		if n <= 0 || v > uint64(ix.vocabLen+ix.postsBytes) {
			bad = true
			return 0
		}
		at += n
		return int64(v)
	}
	for range ix.wordsN {
		l := int(num())
		if bad || at+l > len(text) {
			return nil, nil, nil, io.ErrUnexpectedEOF
		}
		words = append(words, text[at:at+l])
		at += l
		df = append(df, uint32(num()))
		postAt = append(postAt, postAt[len(postAt)-1]+num())
	}
	if bad || postAt[ix.wordsN] != ix.postsAt+ix.postsBytes {
		return nil, nil, nil, io.ErrUnexpectedEOF
	}
	ix.words, ix.df, ix.flags, ix.postAt = words, df, body[ix.vocabLen:], postAt
	return words, df, ix.flags, nil
}

// Close releases the file.
func (ix *Index) Close() { ix.f.Close() }

// Len is the number of nodes.
func (ix *Index) Len() int { return ix.nodes }

// Postings returns the ordinals of the nodes carrying word i of the vocabulary,
// ascending. Call Vocabulary first.
func (ix *Index) Postings(i int) ([]uint32, error) {
	b := make([]byte, ix.postAt[i+1]-ix.postAt[i])
	if _, err := ix.f.ReadAt(b, ix.postAt[i]); err != nil {
		return nil, err
	}
	out := make([]uint32, 0, ix.df[i])
	last := uint32(0)
	for len(b) > 0 {
		v, n := binary.Uvarint(b)
		if n <= 0 || last+uint32(v) >= uint32(ix.nodes) {
			return nil, io.ErrUnexpectedEOF
		}
		last += uint32(v)
		out = append(out, last)
		b = b[n:]
	}
	return out, nil
}

// Offset is where node ord's line starts in the graph file.
func (ix *Index) Offset(ord uint32) (int64, error) {
	var b [8]byte
	_, err := ix.f.ReadAt(b[:], ix.offsetsAt+int64(ord)*8)
	return int64(binary.LittleEndian.Uint64(b[:])), err
}

// Named returns, ascending, the nodes that MAY be called s, case aside: by id,
// label, identifier, or the tail of a definition's dotted label. The caller
// compares the strings.
func (ix *Index) Named(s string) ([]uint32, error) {
	want := foldHash(s)
	var rerr error
	at := func(i int64) name {
		var b [nameSize]byte
		if _, err := ix.f.ReadAt(b[:], ix.namesAt+i*nameSize); err != nil {
			rerr = err
		}
		return name{binary.LittleEndian.Uint64(b[:8]), binary.LittleEndian.Uint32(b[8:])}
	}
	lo, hi := int64(0), ix.names
	for lo < hi && rerr == nil {
		if mid := (lo + hi) / 2; at(mid).hash < want {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	var out []uint32
	for ; lo < ix.names && rerr == nil; lo++ {
		n := at(lo)
		if n.hash != want {
			break
		}
		out = append(out, n.ord)
	}
	return out, rerr
}
