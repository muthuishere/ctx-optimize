package query

// Answering from the word index (ADR 2026-12-25-fast-update). Run reads every
// node to learn how common each word is, then scores every node; the index
// already knows both, so only the nodes that share a word with the question are
// scored and only the ones shown are read. The ANSWER is Run's, byte for byte:
// the same weights, the same order of additions, the same tie-breaks.

import (
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/schema"
	"github.com/muthuishere/ctx-optimize/internal/termindex"
)

// Words is one store's word index with the records behind it.
type Words interface {
	Len() int
	Vocabulary() (words []string, df []uint32, flags []byte, err error)
	Postings(word int) ([]uint32, error)
	Named(name string) ([]uint32, error)
	Node(ord uint32) (schema.Node, error)
	Neighbors
}

// Part is one store of the answer. Prefix is the module path its ids and repo
// paths are shown under in a multi-module answer ("" or "dir/").
type Part struct {
	Prefix string
	Words
}

// NodeAt reads a node as the whole-repo graph names it.
func (p Part) NodeAt(ord uint32) (schema.Node, error) {
	n, err := p.Words.Node(ord)
	if err == nil && p.Prefix != "" {
		n.ID = p.Prefix + n.ID
		if n.Source != "" && !strings.Contains(n.Source, "://") {
			n.Source = p.Prefix + n.Source
		}
	}
	return n, err
}

// EdgesTouching returns the edges touching a whole-repo id, in the order the
// concatenated graph holds them.
func EdgesTouching(parts []Part, id string) ([]schema.Edge, bool, error) {
	var out []schema.Edge
	for _, p := range parts {
		local, ok := strings.CutPrefix(id, p.Prefix)
		if !ok {
			continue
		}
		es, ok, err := p.EdgesTouchingOrdered(local)
		if err != nil || !ok {
			return nil, false, err
		}
		for _, e := range es {
			e.Source, e.Target = p.Prefix+e.Source, p.Prefix+e.Target
			out = append(out, e)
		}
	}
	return out, true, nil
}

// Named reads every node that MAY be called name, in graph order.
func Named(parts []Part, names ...string) ([]schema.Node, error) {
	var out []schema.Node
	for _, p := range parts {
		var ords []uint32
		for _, name := range names {
			got, err := p.Named(name)
			if err != nil {
				return nil, err
			}
			ords = append(ords, got...)
			// Asked by its whole-repo id. Case folding can change a string's
			// length only outside ASCII, where the caller scans.
			if n := len(p.Prefix); n > 0 && len(name) > n && strings.EqualFold(name[:n], p.Prefix) {
				if got, err = p.Named(name[n:]); err != nil {
					return nil, err
				}
				ords = append(ords, got...)
			}
		}
		slices.Sort(ords)
		for _, o := range slices.Compact(ords) {
			n, err := p.NodeAt(o)
			if err != nil {
				return nil, err
			}
			out = append(out, n)
		}
	}
	return out, nil
}

// view is one part prepared for scoring. In a multi-module answer every repo
// path starts with the module's, so the words of the prefix belong to every
// node that has a path.
type view struct {
	Part
	words  []string
	df     []uint32
	flags  []byte
	prefix map[string][]uint32 // word of the prefix -> the nodes that carry it
	test   bool                // the prefix alone makes every path a test path

	score []float64
	mark  []int32 // the last question word this node was scored for, plus one
	hits  []uint32
}

func newView(p Part) (*view, error) {
	v := &view{Part: p}
	var err error
	if v.words, v.df, v.flags, err = p.Vocabulary(); err != nil {
		return nil, err
	}
	v.score = make([]float64, len(v.flags))
	v.mark = make([]int32, len(v.flags))
	if p.Prefix == "" {
		return v, nil
	}
	v.test = termindex.IsTestSource(p.Prefix + "x")
	v.prefix = map[string][]uint32{}
	for _, w := range Tokenize(p.Prefix) {
		if v.prefix[w] != nil {
			continue
		}
		var own []uint32
		if i, ok := slices.BinarySearch(v.words, w); ok {
			if own, err = p.Postings(i); err != nil {
				return nil, err
			}
		}
		all := make([]uint32, 0, len(v.flags))
		for o, f := range v.flags {
			ord := uint32(o)
			has := f&termindex.FlagPath != 0
			if len(own) > 0 && own[0] == ord {
				own, has = own[1:], true
			}
			if has {
				all = append(all, ord)
			}
		}
		v.prefix[w] = all
	}
	return v, nil
}

func (v *view) postings(w string) ([]uint32, error) {
	if own, ok := v.prefix[w]; ok {
		return own, nil
	}
	if i, ok := slices.BinarySearch(v.words, w); ok {
		return v.Postings(i)
	}
	return nil, nil
}

// each calls fn for every word of the part that match accepts, with the number
// of nodes carrying it. from narrows the vocabulary to a range.
func (v *view) each(words []string, df []uint32, match func(string) bool, fn func(string, int)) {
	for i, w := range words {
		if _, ours := v.prefix[w]; !ours && match(w) {
			fn(w, int(df[i]))
		}
	}
}

// matches collects, over all parts, the words match accepts and how many nodes
// carry each. narrow picks the vocabulary range worth looking at.
func matches(views []*view, narrow func([]string) (int, int), match func(string) bool) map[string]int {
	found := map[string]int{}
	add := func(w string, n int) { found[w] += n }
	for _, v := range views {
		lo, hi := narrow(v.words)
		v.each(v.words[lo:hi], v.df[lo:hi], match, add)
		for w, ords := range v.prefix {
			if len(ords) > 0 && match(w) {
				add(w, len(ords))
			}
		}
	}
	return found
}

// RunWords answers from the word indexes. ok=false means an index could not be
// read, or the question is outside what it can prove equal, and the caller must
// use Run.
func RunWords(parts []Part, question string, budget int) (res *Result, ok bool) {
	if budget <= 0 {
		budget = 2000
	}
	qTokens := dropStopwords(Tokenize(question))
	if len(qTokens) == 0 {
		return &Result{Query: question}, true
	}
	normQ := normalizeExact(question)
	if !ascii(normQ) && slices.ContainsFunc(parts, func(p Part) bool { return p.Prefix != "" }) {
		return nil, false // see Named
	}
	views := make([]*view, len(parts))
	total := 1.0
	for i, p := range parts {
		v, err := newView(p)
		if err != nil {
			return nil, false
		}
		views[i] = v
		total += float64(p.Len())
	}
	idf := func(df int) float64 { return 0.1 + math.Log(total/(1+float64(df))) }

	for q, qt := range qTokens {
		stamp := int32(q + 1)
		// give adds a weight to every node carrying w that no stronger or rarer
		// word has scored for this question word yet.
		give := func(w string, weight float64) bool {
			for _, v := range views {
				ords, err := v.postings(w)
				if err != nil {
					return false
				}
				for _, o := range ords {
					if v.mark[o] == stamp {
						continue
					}
					if v.mark[o] == 0 {
						v.hits = append(v.hits, o)
					}
					v.mark[o] = stamp
					v.score[o] += weight
				}
			}
			return true
		}
		// tier gives the words of one match tier, rarest first, then by name:
		// the choice scoreNode makes per node.
		tier := func(found map[string]int, scale float64) bool {
			ws := make([]string, 0, len(found))
			for w := range found {
				ws = append(ws, w)
			}
			sort.Slice(ws, func(a, b int) bool {
				if x, y := found[ws[a]], found[ws[b]]; x != y {
					return x < y
				}
				return ws[a] < ws[b]
			})
			for _, w := range ws {
				if !give(w, scale*idf(found[w])) {
					return false
				}
			}
			return true
		}

		same := matches(views, func(ws []string) (int, int) {
			i, ok := slices.BinarySearch(ws, qt)
			if !ok {
				return 0, 0
			}
			return i, i + 1
		}, func(w string) bool { return w == qt })
		if n, ok := same[qt]; ok && !give(qt, idf(n)) {
			return nil, false
		}
		if len(qt) >= 3 {
			// Words starting with qt sit together; words qt starts with are its
			// own beginnings.
			longer := matches(views, func(ws []string) (int, int) {
				lo, _ := slices.BinarySearch(ws, qt)
				hi := lo
				for hi < len(ws) && strings.HasPrefix(ws[hi], qt) {
					hi++
				}
				return lo, hi
			}, func(w string) bool { return strings.HasPrefix(w, qt) })
			for n := 1; n < len(qt); n++ {
				w := qt[:n]
				for k, c := range matches(views, func(ws []string) (int, int) {
					i, ok := slices.BinarySearch(ws, w)
					if !ok {
						return 0, 0
					}
					return i, i + 1
				}, func(x string) bool { return x == w }) {
					longer[k] = c
				}
			}
			delete(longer, qt)
			if !tier(longer, 0.7) {
				return nil, false
			}
		}
		if len(qt) >= 5 {
			like := newLikeness(qt)
			near := matches(views, func(ws []string) (int, int) { return 0, len(ws) }, like.close)
			if !tier(near, 0.4) {
				return nil, false
			}
		}
	}

	wantsTests, wantsImports := testIntent(qTokens), importIntent(qTokens)
	wantsDocs := docIntent(qTokens)
	type scored struct {
		view  int
		ord   uint32
		tier  int
		score float64
	}
	var best []scored
	maxLex := 0.0
	for i, v := range views {
		named := map[uint32]bool{}
		if normQ != "" {
			cands := []string{normQ}
			if rest, ok := strings.CutPrefix(normQ, strings.ToLower(v.Prefix)); ok && v.Prefix != "" {
				cands = append(cands, rest)
			}
			for _, c := range cands {
				ords, err := v.Named(c)
				if err != nil {
					return nil, false
				}
				for _, o := range ords {
					n, err := v.NodeAt(o)
					if err != nil {
						return nil, false
					}
					if exactMatch(&n, normQ) {
						named[o] = true
					}
				}
			}
		}
		var local []scored
		for _, o := range v.hits {
			s, f := v.score[o], v.flags[o]
			if f&termindex.FlagChild != 0 {
				s *= 0.2
			}
			// The same steps, in the same order, as intentAdjust. A prefixed id
			// no longer starts with module://.
			if !wantsImports && v.Prefix == "" && f&termindex.FlagModuleStub != 0 {
				s *= 0.25
			}
			if !wantsTests && (f&termindex.FlagTest != 0 || (v.test && f&termindex.FlagPath != 0)) {
				s *= 0.5
			}
			if !wantsDocs && f&termindex.FlagProse != 0 {
				s *= docDemote
			}
			t := 1
			if named[o] {
				t = 0
				delete(named, o)
			} else {
				maxLex = max(maxLex, s)
			}
			local = append(local, scored{i, o, t, s})
		}
		for o := range named {
			local = append(local, scored{i, o, 0, 0})
		}
		// Within one part the ordinal is the id order, so a part's best can be
		// picked without reading a node.
		slices.SortFunc(local, func(a, b scored) int {
			switch {
			case a.tier != b.tier:
				return a.tier - b.tier
			case a.score > b.score:
				return -1
			case a.score < b.score:
				return 1
			}
			return int(int64(a.ord) - int64(b.ord))
		})
		best = append(best, local[:min(len(local), maxHits)]...)
	}

	type hit struct {
		scored
		node schema.Node
	}
	hits := make([]hit, len(best))
	for i, b := range best {
		n, err := views[b.view].NodeAt(b.ord)
		if err != nil {
			return nil, false
		}
		hits[i] = hit{b, n}
	}
	sort.SliceStable(hits, func(a, b int) bool {
		x, y := &hits[a], &hits[b]
		if x.tier != y.tier {
			return x.tier < y.tier
		}
		if x.score != y.score {
			return x.score > y.score
		}
		return x.node.ID < y.node.ID
	})
	res = &Result{Query: question}
	spent := 0
	for _, h := range hits {
		es, ok, err := EdgesTouching(parts, h.node.ID)
		if err != nil || !ok {
			return nil, false
		}
		s := h.score
		if h.tier == 0 {
			s += maxLex + 1
		}
		if !res.take(h.node, s, neighborList(h.node.ID, es), &spent, budget) {
			break
		}
	}
	return res, true
}

func ascii(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// likeness is the trigram tier's test for one question word, without a set per
// vocabulary word.
type likeness struct {
	grams map[[3]byte]bool
}

func newLikeness(w string) likeness {
	l := likeness{map[[3]byte]bool{}}
	for i := 0; i+3 <= len(w); i++ {
		l.grams[[3]byte{w[i], w[i+1], w[i+2]}] = true
	}
	return l
}

func (l likeness) close(w string) bool {
	if len(w) < 5 {
		return false
	}
	// Nearly every word stops here: too few shared grams, even counting repeats.
	shared := 0
	for i := 0; i+3 <= len(w); i++ {
		if l.grams[[3]byte{w[i], w[i+1], w[i+2]}] {
			shared++
		}
	}
	if 4*shared <= len(l.grams) {
		return false
	}
	own, both := 0, 0
	for i := 0; i+3 <= len(w); i++ {
		if strings.Index(w, w[i:i+3]) < i {
			continue // seen: sets, not lists
		}
		own++
		if l.grams[[3]byte{w[i], w[i+1], w[i+2]}] {
			both++
		}
	}
	return 2*float64(both)/float64(own+len(l.grams)) >= 0.5
}
