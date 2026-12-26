package app

// Answering from the store indexes instead of loading the graph (ADR
// 2026-12-25-fast-update). One store or many: a multi-module repo answers from
// every module's index under its module path, which is what loadFederated would
// have built in memory. Everything here either gives the full path's answer or
// refuses, and the caller then loads the graph.

import (
	"errors"
	"fmt"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/analyze"
	"github.com/muthuishere/ctx-optimize/internal/graphfilter"
	"github.com/muthuishere/ctx-optimize/internal/query"
	"github.com/muthuishere/ctx-optimize/internal/scan"
	"github.com/muthuishere/ctx-optimize/internal/schema"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// partSet is the open indexes of one answer.
type partSet struct {
	parts []query.Part
	words []*store.Words
	looks []*store.Lookup // by part
	from  []*store.Store  // by part
}

func (ps *partSet) Close() {
	for _, w := range ps.words {
		w.Close()
	}
	for _, l := range ps.looks {
		l.Close()
	}
}

// openParts opens one store, or with mods non-nil the root store and every
// module's, in loadFederated's order.
func openParts(sc *scope, storeRoot string, mods []scan.Module) (*partSet, bool) {
	ps := &partSet{}
	add := func(key, prefix string) bool {
		s, err := openRead(storeRoot, key)
		if err != nil {
			return false
		}
		if s.Empty() {
			return true
		}
		w, ok := s.OpenWordSession()
		if !ok {
			return false
		}
		ps.words = append(ps.words, w)
		l, ok := s.OpenLookup()
		if !ok {
			return false
		}
		ps.looks = append(ps.looks, l)
		ps.from = append(ps.from, s)
		if prefix != "" {
			prefix = strings.Trim(prefix, "/") + "/"
		}
		ps.parts = append(ps.parts, query.Part{Prefix: prefix, Words: w})
		return true
	}
	ok := false
	if mods == nil {
		ok = add(sc.storeKey, "")
	} else {
		ok = add(sc.rootKey, "")
		for _, m := range mods {
			ok = ok && add(store.SanitizeKeyPath(sc.rootKey+"/"+m.KeySeg()), m.NSPrefix())
		}
	}
	if !ok {
		ps.Close()
		return nil, false
	}
	return ps, true
}

// incoming returns the edges into a whole-repo id, in graph order.
func (ps *partSet) incoming(id string) ([]schema.Edge, error) {
	var out []schema.Edge
	for i, p := range ps.parts {
		local, ok := strings.CutPrefix(id, p.Prefix)
		if !ok {
			continue
		}
		es, err := ps.looks[i].EdgesTo(local)
		if err != nil {
			return nil, err
		}
		for _, e := range es {
			e.Source, e.Target = p.Prefix+e.Source, p.Prefix+e.Target
			out = append(out, e)
		}
	}
	return out, nil
}

// node returns the node with this whole-repo id, or the zero node.
func (ps *partSet) node(id string) (schema.Node, error) {
	for i := len(ps.parts) - 1; i >= 0; i-- { // the last store to hold an id wins, as in a map
		p := ps.parts[i]
		local, ok := strings.CutPrefix(id, p.Prefix)
		if !ok {
			continue
		}
		n, err := ps.looks[i].NodeByID(local)
		if err != nil {
			return schema.Node{}, err
		}
		if n == nil {
			continue
		}
		n.ID = p.Prefix + n.ID
		if p.Prefix != "" && n.Source != "" && !strings.Contains(n.Source, "://") {
			n.Source = p.Prefix + n.Source
		}
		return *n, nil
	}
	return schema.Node{}, nil
}

// resolve finds the node meant by name. A nil node with a nil error: no name
// tier matched, and only the whole graph can say more.
func (ps *partSet) resolve(name string) (*schema.Node, string, error, bool) {
	cands, err := query.Named(ps.parts, analyze.NamesAsked(name)...)
	if err != nil {
		return nil, "", nil, false
	}
	n, via, err := analyze.ResolveNamed(cands, name)
	return n, via, err, true
}

// notFound is the refusal for a name no store has, with the ones like it.
func (ps *partSet) notFound(name string) (error, bool) {
	var parts []analyze.Names
	for i, s := range ps.from {
		list, err := namesOf(s)
		if err != nil {
			return nil, false
		}
		parts = append(parts, analyze.Names{Prefix: ps.parts[i].Prefix, List: list})
	}
	return analyze.Missing(parts, name), true
}

// located is a symbol found through the indexes, with them still open.
type located struct {
	*partSet
	sc        *scope
	storeRoot string
	found     *schema.Node
	via       string
	err       error  // the name is several definitions: the answer is this refusal
	scopeNote string // found outside the module that was asked
}

// locate resolves the verb's one argument the way loadGraphScoped plus
// analyze.ResolveVia (and, from inside a module, the repo-wide retry) would.
func locate(f *flags) (*located, bool) {
	name := f.args[0]
	for i := 0; i < len(name); i++ {
		if name[i] >= 0x80 {
			return nil, false // folding outside ASCII can change a name's length
		}
	}
	sc, err := resolveScope(f)
	if err != nil {
		return nil, false
	}
	storeRoot, err := store.Root(f.strs["store"])
	if err != nil {
		return nil, false
	}
	allModules := func() ([]scan.Module, bool) {
		if len(sc.modules) == 0 {
			if sc.modules, err = expandRootModules(sc); err != nil {
				return nil, false
			}
		}
		return append([]scan.Module{}, sc.modules...), true // never nil
	}
	var mods []scan.Module
	if sc.kind == scopeModule && f.bools["root"] {
		var ok bool
		if mods, ok = allModules(); !ok {
			return nil, false
		}
		sc.kind, sc.storeKey = scopeRoot, sc.rootKey
	} else if sc.kind == scopeRoot && len(sc.modules) > 0 {
		mods = sc.modules
	}
	ps, ok := openParts(sc, storeRoot, mods)
	if !ok {
		return nil, false
	}
	l := &located{partSet: ps, sc: sc, storeRoot: storeRoot}
	if l.found, l.via, l.err, ok = ps.resolve(name); !ok {
		ps.Close()
		return nil, false
	}
	if l.found != nil && l.err == nil {
		return l, true
	}
	var several *analyze.AmbiguousError
	unsure := false // whether it is missing everywhere
	missing := l.err == nil && !strings.ContainsAny(strings.TrimSpace(name), " \t\n\v\f\r")
	if f.bools["fuzzy"] || !(missing || errors.As(l.err, &several)) {
		ps.Close()
		return nil, false
	}
	if sc.kind == scopeModule {
		if mods, ok := allModules(); ok {
			if all, ok := openParts(sc, storeRoot, mods); ok {
				if n, via, err, ok := all.resolve(name); ok && err == nil && n != nil {
					ps.Close()
					return &located{partSet: all, sc: sc, storeRoot: storeRoot, found: n, via: via,
						scopeNote: fmt.Sprintf("[not in %s — found in %s]", sc.moduleName, moduleOwnerOf(sc, n.Source))}, true
				} else if !ok || (err == nil && n == nil) {
					missing, unsure = true, !ok || l.err != nil
				}
				all.Close()
			} else {
				missing, unsure = true, true
			}
		} else {
			missing, unsure = true, true
		}
	}
	if missing { // only the near names it might have meant are left to say
		if !unsure {
			if l.err, ok = ps.notFound(name); ok {
				return l, true
			}
		}
		ps.Close()
		return nil, false
	}
	return l, true
}

// card builds the located symbol's card.
func (l *located) card(f *flags) (*analyze.CardData, bool) {
	es, ok, err := query.EdgesTouching(l.parts, l.found.ID)
	if err != nil || !ok {
		return nil, false
	}
	return analyze.CardFor(l.found, l.via, es, ambOpts(f)...), true
}

// affected walks the located symbol's blast radius, or refuses one too large
// for point lookups (see affectedIndexBudget).
func (l *located) affected(f *flags, depth int, relations []string) ([]analyze.Impact, bool) {
	// Count lookups, not decoded records: one EdgesTo on a hub decodes
	// thousands of edges almost for free (plain `affected kfree`, 14 rows, reads
	// its whole in-degree in ~80 ms), while the binary search per lookup is
	// what a 71k-row walk actually pays for.
	lookups := 0
	incoming := func(id string) ([]schema.Edge, error) {
		lookups++
		return l.incoming(id)
	}
	node := func(id string) (schema.Node, error) {
		lookups++
		return l.node(id)
	}
	// Refuse a level before paying for it: this level's node lookups, plus as
	// many edge lookups again if another level follows. A hub reveals its size
	// on the FIRST level, so a giant walk is abandoned after one lookup rather
	// than after the budget's worth.
	plan := func(pending int, more bool) error {
		need := pending
		if more {
			need += pending
		}
		if lookups+need > affectedIndexBudget {
			return errIndexBudget
		}
		return nil
	}
	impacts, err := analyze.AffectedFrom(l.found, depth, relations, incoming, node, plan, ambOpts(f)...)
	return impacts, err == nil
}

// queryIndexed answers `query` from the word indexes. It refuses a filtered
// query: a filter narrows the graph before ranking, which changes how common
// every word is.
func queryIndexed(f *flags, sc *scope, storeRoot string, mods []scan.Module, q string, budget int) (*query.Result, bool) {
	if pred, err := graphfilter.ParsePred(f.strs); err != nil || !pred.Empty() {
		return nil, false
	}
	ps, ok := openParts(sc, storeRoot, mods)
	if !ok {
		return nil, false
	}
	defer ps.Close()
	return query.RunWords(ps.parts, q, budget)
}
