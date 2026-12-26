// Package analyze is the deterministic graph-walking layer: shortest path,
// reverse impact (affected), node explanation, hubs (god nodes). Pure
// functions over nodes+edges — no LLM, no store access; the CLI feeds it and
// renders. Everything returns complete, citable data (S1e discipline).
package analyze

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/query"
	"github.com/muthuishere/ctx-optimize/internal/schema"
	"github.com/muthuishere/ctx-optimize/internal/termindex"
)

// Candidate is one near-match offered when fuzzy resolution has no clear
// winner.
type Candidate struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
	Score int    `json:"score"`
	// Source/Location make a candidate CITABLE without a second lookup. A
	// refusal that says "pick one of these five" is only useful if the reader
	// can see where each one lives — otherwise every candidate costs another
	// command to evaluate, and the honest refusal reads as a dead end.
	Source   string `json:"source,omitempty"`
	Location string `json:"location,omitempty"`
}

// AmbiguousError: fuzzy resolution found several nodes scoring alike —
// answering about one of them would be graphify's silent-nearest-match
// bug (ADR 2026-07-16-verify-verb). The safe default is to refuse with
// ranked candidates; --fuzzy opts into taking the deterministic top one.
type AmbiguousError struct {
	Name       string
	Candidates []Candidate
}

func (e *AmbiguousError) Error() string {
	var b strings.Builder
	why := "has no exact match and several near names score alike"
	if !slices.ContainsFunc(e.Candidates, func(c Candidate) bool { return !strings.EqualFold(c.Label, e.Name) }) {
		why = "names several definitions"
	}
	fmt.Fprintf(&b, "%q %s — refusing to guess; pick one:", e.Name, why)
	for _, c := range e.Candidates {
		fmt.Fprintf(&b, "\n  %s  [%s]  %s", c.Label, c.Kind, c.ID)
		// The location is the difference between a list you can act on and a
		// list you have to re-query. Appended, not substituted: the id stays
		// the thing you paste back to disambiguate.
		if c.Location != "" {
			fmt.Fprintf(&b, "  %s", c.Location)
		}
	}
	b.WriteString("\n(use the exact label or id, or --fuzzy to take the top candidate)")
	return b.String()
}

// Resolve finds the node meant by a human name — permissive form kept for
// callers that don't surface resolution provenance.
func Resolve(nodes []schema.Node, name string) (*schema.Node, error) {
	n, _, err := ResolveVia(nodes, name)
	return n, err
}

// ResolveVia finds the node meant by a human name and reports HOW it
// resolved: "exact-id", "exact-label", "last-segment" (qualifier-stripped
// exact label: `ns::Class::Method` / `pkg.Class.method` → `Method`), or
// "fuzzy" (best token overlap). Verbs print via so a fuzzy answer can
// never masquerade as an exact one. A fuzzy TIE returns *AmbiguousError
// with ranked candidates instead of silently picking; a total miss
// suggests the nearest labels — the measured card dead-end pattern
// (chromium forensics) is an agent guessing qualified id formats and
// giving up after bare "no node" errors.
func ResolveVia(nodes []schema.Node, name string) (*schema.Node, string, error) {
	if n, via, err := ResolveNamed(nodes, name); n != nil || err != nil {
		return n, via, err
	}
	// An identifier that no tier matched is missing: never answer it by token
	// overlap (ADR 2026-12-22).
	if looksLikeIdentifier(name) {
		return nil, "", &NotFoundError{Name: name, Candidates: similar(nodes, name)}
	}
	// Fuzzy: token overlap against label+id.
	want := query.Tokenize(name)
	if len(want) == 0 {
		return nil, "", fmt.Errorf("no node named %q", name)
	}
	scores := make([]int, len(nodes))
	best, bestScore := -1, 0
	for i := range nodes {
		have := map[string]bool{}
		for _, t := range query.Tokenize(nodes[i].Label + " " + nodes[i].ID) {
			have[t] = true
		}
		for _, t := range want {
			if have[t] {
				scores[i]++
			}
		}
		if scores[i] > bestScore ||
			(scores[i] == bestScore && scores[i] > 0 && best >= 0 && isImportStub(&nodes[best]) && !isImportStub(&nodes[i])) ||
			(scores[i] == bestScore && scores[i] > 0 && best >= 0 && isImportStub(&nodes[best]) == isImportStub(&nodes[i]) && nodes[i].ID < nodes[best].ID) {
			best, bestScore = i, scores[i]
		}
	}
	// Coverage floor: a fuzzy hit must match at least HALF the asked tokens —
	// one stray common token ("name", "get") resolving a junk ask to a real
	// node is the wrong-symbol hallucination in miniature (found by the
	// grounding probe suite, P1b).
	if best < 0 || bestScore == 0 || bestScore*2 < len(want) {
		return nil, "", fmt.Errorf("no node matching %q%s (`ctx-optimize query %q` searches the store)", name, didYouMean(nodes, name), name)
	}
	// A tie at the top is ambiguity — refuse with candidates rather than
	// answer about a coin-flip winner (distinct labels only: same-label
	// twins resolve deterministically by id and are not a wrong-symbol risk).
	// Import stubs never contribute to ambiguity when a real node also tops
	// the score (F1): a decl tied with its own import stub is one answer,
	// not a coin flip.
	declTops := false
	for i := range nodes {
		if scores[i] == bestScore && !isImportStub(&nodes[i]) {
			declTops = true
			break
		}
	}
	var tied []Candidate
	seen := map[string]bool{}
	for i := range nodes {
		if scores[i] == bestScore && !seen[nodes[i].Label] && !(declTops && isImportStub(&nodes[i])) {
			seen[nodes[i].Label] = true
			tied = append(tied, Candidate{
				ID: nodes[i].ID, Label: nodes[i].Label, Kind: nodes[i].Kind, Score: scores[i],
				Source: nodes[i].Source, Location: nodes[i].Location,
			})
		}
	}
	if len(tied) > 1 {
		sort.Slice(tied, func(i, j int) bool { return tied[i].ID < tied[j].ID })
		if len(tied) > 5 {
			tied = tied[:5]
		}
		return nil, "", &AmbiguousError{Name: name, Candidates: tied}
	}
	return &nodes[best], "fuzzy", nil
}

// NamesAsked lists every spelling ResolveNamed compares a node's id, label or
// label tail with. An index that finds the nodes MAY-be-called by any of these
// finds everything ResolveNamed can answer from.
func NamesAsked(name string) []string {
	norm := normalizeName(name)
	out := []string{name, norm, lastSegment(norm)}
	if parts := strings.Split(norm, "."); len(parts) > 2 {
		out = append(out, strings.Join(parts[len(parts)-2:], "."))
	}
	return slices.DeleteFunc(out, func(s string) bool { return s == "" })
}

// ResolveNamed is ResolveVia without its last resorts (the not-found report and
// token overlap, which weigh the whole graph): a nil node with a nil error
// means no tier matched. nodes may be any subset, in graph order, that holds
// every node called one of NamesAsked(name).
func ResolveNamed(nodes []schema.Node, name string) (*schema.Node, string, error) {
	for i := range nodes {
		if nodes[i].ID == name {
			return &nodes[i], "exact-id", nil
		}
	}
	byLabel := func(want string) *schema.Node {
		var hit *schema.Node
		for i := range nodes {
			if strings.EqualFold(nodes[i].Label, want) {
				// A DEFINITION beats a MENTION on any label tie. Among equals,
				// smallest ID keeps determinism. See labelRank.
				switch {
				case hit == nil, labelRank(&nodes[i]) < labelRank(hit):
					hit = &nodes[i]
				case labelRank(&nodes[i]) == labelRank(hit) && nodes[i].ID < hit.ID:
					hit = &nodes[i]
				}
			}
		}
		return hit
	}
	named := func(want string) (*schema.Node, error) {
		hit := byLabel(want)
		if hit == nil {
			return nil, nil
		}
		return sameName(nodes, name, want, hit)
	}
	if hit, err := named(name); hit != nil || err != nil {
		return hit, "exact-label", err
	}
	norm := normalizeName(name)
	if norm != name {
		if hit, err := named(norm); hit != nil || err != nil {
			return hit, "exact-label", err
		}
	}
	// A qualified name matches a label's tail BEFORE it is cut to its last
	// segment, or an unrelated bare `m` would answer for `A.m`.
	if parts := strings.Split(norm, "."); len(parts) > 1 {
		suffixes := []string{norm}
		if len(parts) > 2 {
			tail := strings.Join(parts[len(parts)-2:], ".")
			if hit := byLabel(tail); hit != nil {
				return hit, "qualified-suffix", nil
			}
			suffixes = append(suffixes, tail)
		}
		for _, s := range suffixes {
			if hit, err := memberMatch(nodes, name, s); hit != nil || err != nil {
				return hit, "qualified-suffix", err
			}
		}
	}
	if base := lastSegment(norm); base != "" && !strings.EqualFold(base, norm) {
		if hit, err := named(base); hit != nil || err != nil {
			return hit, "last-segment", err
		}
	} else if norm != "" {
		if hit, err := memberMatch(nodes, name, norm); hit != nil || err != nil {
			return hit, "member-name", err
		}
	}
	return nil, "", nil
}

// isImportStub reports a synthetic import-target node (module://<name>) —
// a pointer to a name being imported, with no signature, body, or file:line.
// Real declarations outrank these everywhere (ADR 2026-07-24-answer-quality).
func isImportStub(n *schema.Node) bool {
	return strings.HasPrefix(n.ID, "module://")
}

// declKinds are the kinds that DEFINE a symbol — what the code producer emits
// for a declaration. Everything else in the graph mentions, configures or
// points at a name without being it.
var declKinds = termindex.DeclKinds

// labelRank orders nodes that share a label: a DEFINITION beats a MENTION.
// Lower wins. It only ever settles a TIE — a repo whose only `react` node is
// the dependency still resolves to it; the rank matters solely when a local
// definition of the same name also exists.
//
// The rule started as "a real declaration beats a module:// import stub"
// (ADR 2026-07-24-answer-quality F1): the stub has no signature, body or
// file:line, so it must never be THE answer when the definition exists.
// Everything below is that same principle, generalized after flask showed how
// many ways a tie can be lost.
//
// flask has FIVE nodes labelled some case of "Flask": `class Flask`
// (src/flask/app.py L109-L1625), `section Flask` (README.md), `module://Flask`,
// `dep://pypi/flask`, and `config_key flask` (pyproject.toml). Label matching is
// case-insensitive, so all five tie — and the old smallest-ID tiebreak answered
// `card Flask` with the README heading. Demoting prose promoted the dependency;
// demoting that promoted the config key. Enumerating losers is whack-a-mole, so
// this ranks by what a node IS:
//
//	0  a declaration          — it IS the name
//	1  another real node      — config key, task, table, topic, port: it uses the name
//	2  prose                  — a section or document ABOUT the name
//	3  an external pointer    — module:// or dep://: it points at a name defined elsewhere
func labelRank(n *schema.Node) int {
	switch {
	case isImportStub(n), n.Kind == "dependency", strings.HasPrefix(n.ID, "dep://"):
		return 3
	case n.Kind == "section" || n.Kind == "document":
		return 2
	case declKinds[n.Kind]:
		return 0
	default:
		return 1
	}
}

// lastSegment strips the qualifier prefixes agents invent: path, `::` chain,
// dotted chain. Only ever used as a fallback tier after the full name missed.
func lastSegment(name string) string {
	s := name
	for _, sep := range []string{"/", "::", "."} {
		if i := strings.LastIndex(s, sep); i >= 0 {
			s = s[i+len(sep):]
		}
	}
	return strings.TrimSpace(s)
}

// didYouMean returns up to three nearest labels by trigram similarity —
// the difference between a dead end and a one-step correction. Runs only on
// the total-miss path, so the full scan is acceptable.
func didYouMean(nodes []schema.Node, name string) string {
	want := newTrigrams(name)
	base := newTrigrams(lastSegment(name))
	type cand struct {
		label string
		score float64
	}
	seen := map[string]bool{}
	var cands []cand
	var tmp trigrams
	for i := range nodes {
		l := nodes[i].Label
		tmp = tmp.read(l)
		if s := max(want.dice(tmp), base.dice(tmp)); s >= 0.3 && !seen[l] {
			seen[l] = true
			cands = append(cands, cand{l, s})
		}
	}
	sort.Slice(cands, func(a, b int) bool {
		if cands[a].score != cands[b].score {
			return cands[a].score > cands[b].score
		}
		return cands[a].label < cands[b].label
	})
	if len(cands) == 0 {
		return ""
	}
	if len(cands) > 3 {
		cands = cands[:3]
	}
	labels := make([]string, len(cands))
	for i, c := range cands {
		labels[i] = c.label
	}
	return " — did you mean: " + strings.Join(labels, ", ") + "?"
}

// trigrams is the set of three-byte pieces of a lower-cased name, sorted. This
// scan runs over every symbol of a repo, so reading one allocates nothing.
type trigrams []uint32

func newTrigrams(s string) trigrams { return trigrams(nil).read(s) }

// read reuses t's memory.
func (t trigrams) read(s string) trigrams {
	t = t[:0]
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 { // folding outside ASCII needs the real thing
			s = strings.ToLower(s)
			break
		}
	}
	var last uint32
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		last = (last<<8 | uint32(c)) & 0xffffff
		if i >= 2 {
			t = append(t, last)
		}
	}
	slices.Sort(t)
	return slices.Compact(t)
}

// has reports whether the first trigram of the lower-cased s is in t.
func (t trigrams) has(s string) bool {
	_, ok := slices.BinarySearch(t, uint32(s[0])<<16|uint32(s[1])<<8|uint32(s[2]))
	return ok
}

// dice is 2·shared/(all of both): 1 for the same set, 0 for nothing in common.
func (t trigrams) dice(o trigrams) float64 {
	if len(t) == 0 || len(o) == 0 {
		return 0
	}
	shared := 0
	for i, j := 0, 0; i < len(t) && j < len(o); {
		switch {
		case t[i] == o[j]:
			shared++
			i++
			j++
		case t[i] < o[j]:
			i++
		default:
			j++
		}
	}
	return 2 * float64(shared) / float64(len(t)+len(o))
}

// ---- path ----

// Step is one hop of a path.
type Step struct {
	From     string `json:"from"`
	Relation string `json:"relation"`
	Dir      string `json:"dir"` // "->" or "<-"
	To       string `json:"to"`
	// Confidence of the edge this step crossed. Only ever AMBIGUOUS under
	// IncludeAmbiguous — a path is only as good as its weakest hop, so the
	// hop has to say which it is.
	Confidence string `json:"confidence,omitempty"`
}

type hop struct {
	prev string
	e    schema.Edge
	fwd  bool
}

// ShortestPath BFSes the undirected view from a to b.
func ShortestPath(nodes []schema.Node, edges []schema.Edge, a, b string, opts ...Option) ([]Step, error) {
	// A path through a maybe is not a path — unless the caller asked, and
	// then every hop it crossed carries its confidence.
	edges = forTraversal(edges, opts)
	from, err := Resolve(nodes, a)
	if err != nil {
		return nil, err
	}
	to, err := Resolve(nodes, b)
	if err != nil {
		return nil, err
	}
	if from.ID == to.ID {
		return []Step{}, nil
	}
	adj := map[string][]hop{}
	for _, e := range edges {
		adj[e.Source] = append(adj[e.Source], hop{prev: e.Source, e: e, fwd: true})
		adj[e.Target] = append(adj[e.Target], hop{prev: e.Target, e: e, fwd: false})
	}
	// stable neighbor order → stable paths
	for k := range adj {
		hs := adj[k]
		sort.Slice(hs, func(i, j int) bool {
			return other(hs[i]) < other(hs[j])
		})
	}
	visited := map[string]hop{from.ID: {}}
	queue := []string{from.ID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, h := range adj[cur] {
			nxt := other(h)
			if _, seen := visited[nxt]; seen {
				continue
			}
			visited[nxt] = h
			if nxt == to.ID {
				return unwind(visited, from.ID, to.ID), nil
			}
			queue = append(queue, nxt)
		}
	}
	return nil, fmt.Errorf("no path between %q and %q", from.Label, to.Label)
}

func other(h hop) string {
	if h.fwd {
		return h.e.Target
	}
	return h.e.Source
}

func unwind(visited map[string]hop, from, to string) []Step {
	var steps []Step
	cur := to
	for cur != from {
		h := visited[cur]
		dir := "->"
		if !h.fwd {
			dir = "<-"
		}
		steps = append(steps, Step{From: h.prev, Relation: h.e.Relation, Dir: dir, To: cur, Confidence: h.e.Confidence})
		cur = h.prev
	}
	// reverse into from→to order
	for i, j := 0, len(steps)-1; i < j; i, j = i+1, j-1 {
		steps[i], steps[j] = steps[j], steps[i]
	}
	return steps
}

// ---- affected (reverse impact) ----

// Impact is one node reached by reverse traversal from the target.
type Impact struct {
	Node      schema.Node `json:"node"`
	Depth     int         `json:"depth"`
	Via       string      `json:"via"` // relation of the edge that reached it
	DependsOn string      `json:"depends_on"`
	// Confidence of the edge that reached it. Only ever AMBIGUOUS when the
	// caller passed IncludeAmbiguous, and then it is the ONLY thing telling
	// them this row is a maybe — renderers must not drop it.
	Confidence string `json:"confidence,omitempty"`
}

// Affected walks edges BACKWARD (source depends on target): everything with
// an edge INTO the blast set is impacted, up to depth hops. Optional relation
// filter (empty = all relations).
// Option tunes a traversal verb. The zero set is the honest default; an
// option is always someone explicitly asking for something weaker.
type Option func(*options)

type options struct{ includeAmbiguous bool }

// IncludeAmbiguous lets AMBIGUOUS edges into a traversal. The caller has asked
// for maybes and must SAY SO in what it prints — an unmarked maybe in a blast
// radius is exactly the wrong answer this store exists to avoid. Every verb
// that accepts this option reports which results arrived on an ambiguous edge.
func IncludeAmbiguous() Option { return func(o *options) { o.includeAmbiguous = true } }

// forTraversal applies the default AMBIGUOUS filter unless the caller opted
// out. Verbs call this instead of WithoutAmbiguous so the default cannot be
// lost by forgetting to filter — the filter is still the code path you get for
// free, and widening it takes an explicit argument.
func forTraversal(edges []schema.Edge, opts []Option) []schema.Edge {
	var o options
	for _, f := range opts {
		f(&o)
	}
	if o.includeAmbiguous {
		return edges
	}
	return WithoutAmbiguous(edges)
}

// WithoutAmbiguous drops AMBIGUOUS edges. Every traversal verb applies it by
// default, and that is what makes emitting them honest at all: an AMBIGUOUS
// `calls` edge is a SHORTLIST TO GREP, not a fact. Let one into a blast radius
// and it becomes a wrong answer to the question the store exists to answer
// correctly — VISION.md:284 measured the shape of that failure (god-nodes
// polluted by `get`/`append`/`new`).
//
// They stay reachable on purpose, via `edges --confidence AMBIGUOUS` and
// `--relation calls`, where the caller has asked for maybes and knows it.
// ambiguousOnly is WithoutAmbiguous' complement: the maybes alone, for the
// verbs that report them in a SEPARATE list rather than mixing them in.
func ambiguousOnly(edges []schema.Edge) []schema.Edge {
	var out []schema.Edge
	for _, e := range edges {
		if e.Confidence == schema.Ambiguous {
			out = append(out, e)
		}
	}
	return out
}

func WithoutAmbiguous(edges []schema.Edge) []schema.Edge {
	out := make([]schema.Edge, 0, len(edges))
	for _, e := range edges {
		if e.Confidence != schema.Ambiguous {
			out = append(out, e)
		}
	}
	return out
}

func Affected(nodes []schema.Node, edges []schema.Edge, name string, depth int, relations []string, opts ...Option) (*schema.Node, []Impact, error) {
	target, _, out, err := AffectedVia(nodes, edges, name, depth, relations, opts...)
	return target, out, err
}

// AffectedVia is Affected plus HOW the name resolved, so a verb can say when
// the target is not literally what was asked.
func AffectedVia(nodes []schema.Node, edges []schema.Edge, name string, depth int, relations []string, opts ...Option) (*schema.Node, string, []Impact, error) {
	// A blast radius must contain no maybes — see WithoutAmbiguous — unless
	// the caller asked for them, in which case each row says so.
	edges = forTraversal(edges, opts)
	target, via, err := ResolveVia(nodes, name)
	if err != nil {
		return nil, "", nil, err
	}
	if depth <= 0 {
		depth = 2
	}
	relOK := func(r string) bool {
		if len(relations) == 0 {
			return true
		}
		for _, want := range relations {
			if r == want {
				return true
			}
		}
		return false
	}
	incoming := map[string][]schema.Edge{}
	for _, e := range edges {
		incoming[e.Target] = append(incoming[e.Target], e)
	}
	byID := map[string]schema.Node{}
	for _, n := range nodes {
		byID[n.ID] = n
	}
	out, err := walkAffected(target, depth, relOK,
		func(id string) ([]schema.Edge, error) { return incoming[id], nil },
		func(id string) (schema.Node, error) { return byID[id], nil }, nil)
	return target, via, out, err
}

// AffectedFrom computes the same blast radius as Affected for a target that is
// already resolved, reading the graph through two lookups instead of loading
// it: incoming(id) must return every edge whose target is id IN EDGE-FILE
// ORDER, and node(id) the node with that id (the zero Node when absent).
//
// It exists for the store's index (store.EdgesTo / store.NodeByID), and it is
// only correct under that file-order contract: the walk below sorts each
// node's incoming edges with an UNSTABLE sort keyed on Source, and the first
// edge per source decides the reported relation. Same input order, same
// answer — which is what TestAffectedFromMatchesAffected pins.
//
// plan, when non-nil, is consulted once per level BEFORE that level's node
// lookups are paid for: pending is how many nodes the level will look up and
// more is whether another level of edge lookups follows. Returning an error
// abandons the walk there, having spent only what earlier levels cost — the
// caller's way to refuse a walk that is revealing itself as too large.
func AffectedFrom(target *schema.Node, depth int, relations []string, incoming func(id string) ([]schema.Edge, error), node func(id string) (schema.Node, error), plan func(pending int, more bool) error, opts ...Option) ([]Impact, error) {
	if depth <= 0 {
		depth = 2
	}
	relOK := func(r string) bool {
		if len(relations) == 0 {
			return true
		}
		for _, want := range relations {
			if r == want {
				return true
			}
		}
		return false
	}
	filtered := func(id string) ([]schema.Edge, error) {
		es, err := incoming(id)
		if err != nil {
			return nil, err
		}
		return forTraversal(es, opts), nil
	}
	return walkAffected(target, depth, relOK, filtered, node, plan)
}

// walkAffected is the one breadth-first reverse walk behind Affected and
// AffectedFrom, so the two can never drift apart.
//
// Each level runs in two passes: the traversal needs only edges, so the level's
// rows are collected first (in their final order) and their nodes filled in
// after. That split is what lets plan see a level's size before paying for it.
func walkAffected(target *schema.Node, depth int, relOK func(string) bool, incoming func(id string) ([]schema.Edge, error), node func(id string) (schema.Node, error), plan func(pending int, more bool) error) ([]Impact, error) {
	seen := map[string]bool{target.ID: true}
	frontier := []string{target.ID}
	var out []Impact
	for d := 1; d <= depth && len(frontier) > 0; d++ {
		var next []string
		start := len(out)
		for _, id := range frontier {
			es, err := incoming(id)
			if err != nil {
				return nil, err
			}
			sort.Slice(es, func(i, j int) bool { return es[i].Source < es[j].Source })
			for _, e := range es {
				if seen[e.Source] || !relOK(e.Relation) {
					continue
				}
				seen[e.Source] = true
				out = append(out, Impact{Depth: d, Via: e.Relation, DependsOn: id, Confidence: e.Confidence, Node: schema.Node{ID: e.Source}})
				next = append(next, e.Source)
			}
		}
		if plan != nil {
			if err := plan(len(out)-start, d < depth && len(next) > 0); err != nil {
				return nil, err
			}
		}
		for i := start; i < len(out); i++ {
			n, err := node(out[i].Node.ID)
			if err != nil {
				return nil, err
			}
			out[i].Node = n
		}
		frontier = next
	}
	return out, nil
}

// ---- explain ----

// Explanation is the complete deterministic story of one node.
type Explanation struct {
	Node        schema.Node         `json:"node"`
	ResolvedVia string              `json:"resolved_via"` // exact-id | exact-label | last-segment | fuzzy
	Outgoing    map[string][]string `json:"outgoing"`     // relation → target ids
	Incoming    map[string][]string `json:"incoming"`     // relation → source ids
	// Ambiguous edges, kept in their OWN maps rather than merged into the
	// two above: a consumer that ignores these fields still reads only facts,
	// which is the property that makes widening safe to offer at all.
	// Populated only under IncludeAmbiguous.
	OutgoingAmbiguous map[string][]string `json:"outgoing_ambiguous,omitempty"`
	IncomingAmbiguous map[string][]string `json:"incoming_ambiguous,omitempty"`
}

func Explain(nodes []schema.Node, edges []schema.Edge, name string, opts ...Option) (*Explanation, error) {
	var o options
	for _, f := range opts {
		f(&o)
	}
	amb := ambiguousOnly(edges)
	edges = WithoutAmbiguous(edges)
	n, via, err := ResolveVia(nodes, name)
	if err != nil {
		return nil, err
	}
	ex := &Explanation{Node: *n, ResolvedVia: via, Outgoing: map[string][]string{}, Incoming: map[string][]string{}}
	for _, e := range edges {
		if e.Source == n.ID {
			ex.Outgoing[e.Relation] = append(ex.Outgoing[e.Relation], e.Target)
		}
		if e.Target == n.ID {
			ex.Incoming[e.Relation] = append(ex.Incoming[e.Relation], e.Source)
		}
	}
	if o.includeAmbiguous && len(amb) > 0 {
		ex.OutgoingAmbiguous = map[string][]string{}
		ex.IncomingAmbiguous = map[string][]string{}
		for _, e := range amb {
			if e.Source == n.ID {
				ex.OutgoingAmbiguous[e.Relation] = append(ex.OutgoingAmbiguous[e.Relation], e.Target)
			}
			if e.Target == n.ID {
				ex.IncomingAmbiguous[e.Relation] = append(ex.IncomingAmbiguous[e.Relation], e.Source)
			}
		}
		for _, m := range []map[string][]string{ex.OutgoingAmbiguous, ex.IncomingAmbiguous} {
			if len(m) == 0 {
				continue
			}
			for k := range m {
				sort.Strings(m[k])
			}
		}
		if len(ex.OutgoingAmbiguous) == 0 {
			ex.OutgoingAmbiguous = nil
		}
		if len(ex.IncomingAmbiguous) == 0 {
			ex.IncomingAmbiguous = nil
		}
	}
	for _, m := range []map[string][]string{ex.Outgoing, ex.Incoming} {
		for k := range m {
			sort.Strings(m[k])
		}
	}
	return ex, nil
}

// RenderExplanation is the plain-language form; --json marshals directly.
func RenderExplanation(ex *Explanation) string {
	var sb strings.Builder
	n := ex.Node
	fmt.Fprintf(&sb, "%s is a %s (%s) from %s", n.Label, n.Kind, n.FileType, n.Source)
	if n.Location != "" {
		fmt.Fprintf(&sb, " %s", n.Location)
	}
	sb.WriteString(".\n")
	if p := n.Metadata["producer"]; p != "" {
		fmt.Fprintf(&sb, "gathered by: %s\n", p)
	}
	writeRels := func(title string, m map[string][]string, arrow string) {
		rels := make([]string, 0, len(m))
		for r := range m {
			rels = append(rels, r)
		}
		sort.Strings(rels)
		for _, r := range rels {
			ids := m[r]
			fmt.Fprintf(&sb, "%s %s (%d):\n", title, r, len(ids))
			for i, id := range ids {
				if i == 15 {
					fmt.Fprintf(&sb, "    … %d more\n", len(ids)-15)
					break
				}
				fmt.Fprintf(&sb, "    %s %s\n", arrow, id)
			}
		}
	}
	writeRels("outgoing", ex.Outgoing, "→")
	writeRels("incoming", ex.Incoming, "←")
	writeRels("MAYBE outgoing (AMBIGUOUS — verify before acting)", ex.OutgoingAmbiguous, "→")
	writeRels("MAYBE incoming (AMBIGUOUS — verify before acting)", ex.IncomingAmbiguous, "←")
	if len(ex.Outgoing) == 0 && len(ex.Incoming) == 0 {
		sb.WriteString("no edges — an isolated node.\n")
	}
	return sb.String()
}

// ---- card (the symbol-card primitive) ----

// CardData is everything an agent needs to reason about one symbol WITHOUT
// opening its file: signature, doc, location, containment, call graph. The
// spike campaign measured pointer-chase reads (find node → open file for the
// signature) as the #1 context waste; this is the fix.
type CardData struct {
	Node        schema.Node `json:"node"`
	ResolvedVia string      `json:"resolved_via"` // exact-id | exact-label | last-segment | fuzzy
	Signature   string      `json:"signature,omitempty"`
	Doc         string      `json:"doc,omitempty"`
	Body        string      `json:"body,omitempty"` // first lines of the actual source span, filled by the caller when the file is reachable
	// ContentError is set instead of an expanded Body by the caller's
	// `--include-content` hydration (content-hydration spike,
	// openspec/changes/2026-07-24-content-hydration) when the full source
	// couldn't be read — never fails the card.
	ContentError string   `json:"content_error,omitempty"`
	Parent       string   `json:"parent,omitempty"`    // what contains it
	Contains     []string `json:"contains,omitempty"`  // what it contains
	Calls        []string `json:"calls,omitempty"`     // outgoing calls
	CalledBy     []string `json:"called_by,omitempty"` // incoming calls
	// AmbiguousCallers counts call sites that name this symbol but could NOT be
	// attributed to it, because the name is defined more than once. They are
	// deliberately absent from CalledBy — the card cites only facts — but the
	// COUNT is reported, because silence would let an agent read CalledBy as
	// the complete set. This is the "say no instead of being wrong" case: we
	// cannot say who calls it, so we say how many we could not place, and grep
	// settles it.
	AmbiguousCallers int `json:"ambiguous_callers,omitempty"`
	// UnresolvedReceiverCallers is the subset of AmbiguousCallers abstained on
	// for a DIFFERENT reason: the name is unique, but the call went through a
	// receiver whose type we never established. Split out because the two
	// abstentions are settled by different greps — saying "defined more than
	// once" about a name that is defined exactly once would be a false
	// explanation, which is worse than no explanation.
	UnresolvedReceiverCallers int `json:"unresolved_receiver_callers,omitempty"`
	// CallersIncomplete: calls to and from this function are not tracked.
	CallersIncomplete bool `json:"callers_incomplete,omitempty"`
	// The shortlists themselves, named only when the caller passed
	// IncludeAmbiguous. Separate from CalledBy/Calls on purpose — those two
	// are facts under every option.
	AmbiguousCalledBy []string            `json:"ambiguous_called_by,omitempty"`
	AmbiguousCalls    []string            `json:"ambiguous_calls,omitempty"`
	Imports           []string            `json:"imports,omitempty"` // file nodes only
	Other             map[string][]string `json:"other,omitempty"`   // any remaining relations, "rel →|←" keyed
}

func Card(nodes []schema.Node, edges []schema.Edge, name string, opts ...Option) (*CardData, error) {
	n, via, err := ResolveVia(nodes, name)
	if err != nil {
		return nil, err
	}
	return CardFor(n, via, edges, opts...), nil
}

// CardFor builds the card for an ALREADY-RESOLVED node. Card is a thin wrapper
// over it, so there is exactly one implementation of the card and no second
// copy to drift.
//
// The seam exists for the index fast path (ADR 2026-08-05-query-at-scale):
// every branch below tests `e.Source == n.ID` or `e.Target == n.ID`, so edges
// that touch neither contribute nothing. A caller that has fetched precisely
// those edges from the index may pass them and get a byte-identical card
// without materializing 5.5M edges. It MUST pass the resolution provenance it
// actually used — a fast path that reports "exact-id" where the full path said
// "exact-label" is a changed answer.
// UntrackedNote is the warning for a function whose calls the graph does not
// record (a name bound to a function in TS/JS), or "" for any other node.
func UntrackedNote(n *schema.Node) string {
	if n.Metadata["calls"] != "untracked" {
		return ""
	}
	return fmt.Sprintf("note: calls to and from %s are not tracked (bound function) — callers may be incomplete; grep `%s(`", n.Label, lastSegment(n.Label))
}

func CardFor(n *schema.Node, via string, edges []schema.Edge, opts ...Option) *CardData {
	var o options
	for _, f := range opts {
		f(&o)
	}
	c := &CardData{Node: *n, ResolvedVia: via, Signature: n.Metadata["signature"], Doc: n.Metadata["doc"],
		CallersIncomplete: UntrackedNote(n) != ""}
	// Count the abstentions before dropping them: callers/callees on a card are
	// cited directly, so no maybes may enter the lists — but vanishing without
	// a trace is what made the card read as complete.
	for _, e := range edges {
		if e.Confidence != schema.Ambiguous {
			continue
		}
		if e.Relation == "calls" && e.Target == n.ID {
			c.AmbiguousCallers++
			if e.Metadata["ambiguous_reason"] == schema.AmbiguousUnresolvedReceiver {
				c.UnresolvedReceiverCallers++
			}
		}
		// Under IncludeAmbiguous the shortlist itself is named, in its OWN
		// fields. CalledBy/Calls stay facts-only whatever the caller asked
		// for, so code that reads them cannot be widened by accident.
		if o.includeAmbiguous {
			if e.Target == n.ID {
				c.AmbiguousCalledBy = append(c.AmbiguousCalledBy, e.Source)
			}
			if e.Source == n.ID {
				c.AmbiguousCalls = append(c.AmbiguousCalls, e.Target)
			}
		}
	}
	edges = WithoutAmbiguous(edges)
	other := map[string][]string{}
	for _, e := range edges {
		switch {
		case e.Source == n.ID && e.Relation == "contains":
			c.Contains = append(c.Contains, e.Target)
		case e.Target == n.ID && e.Relation == "contains":
			c.Parent = e.Source
		case e.Source == n.ID && e.Relation == "calls":
			c.Calls = append(c.Calls, e.Target)
		case e.Target == n.ID && e.Relation == "calls":
			c.CalledBy = append(c.CalledBy, e.Source)
		case e.Source == n.ID && e.Relation == "imports":
			c.Imports = append(c.Imports, e.Target)
		case e.Source == n.ID:
			other[e.Relation+" →"] = append(other[e.Relation+" →"], e.Target)
		case e.Target == n.ID:
			other[e.Relation+" ←"] = append(other[e.Relation+" ←"], e.Source)
		}
	}
	for _, s := range [][]string{c.Contains, c.Calls, c.CalledBy, c.Imports, c.AmbiguousCalledBy, c.AmbiguousCalls} {
		sort.Strings(s)
	}
	for k := range other {
		sort.Strings(other[k])
	}
	if len(other) > 0 {
		c.Other = other
	}
	return c
}

// UnattributedNotice is what the store could not place for this symbol; card, change-plan and affected print
// the same words.
func UnattributedNotice(c *CardData) string {
	var sb strings.Builder
	if n := c.AmbiguousCallers - c.UnresolvedReceiverCallers; n > 0 {
		fmt.Fprintf(&sb, "  unattributed callers: %d — the name is defined more than once, so these call sites were NOT guessed.\n", n)
		fmt.Fprintf(&sb, "    candidates: ctx-optimize edges --relation calls --confidence AMBIGUOUS --to %s\n", c.Node.ID)
		fmt.Fprintf(&sb, "    confirm:    grep -rn '\\b%s\\b' .\n", lastSegment(c.Node.Label))
	}
	if c.UnresolvedReceiverCallers > 0 {
		fmt.Fprintf(&sb, "  unattributed callers: %d — call sites write `.%s(...)` on a receiver whose type this store never established, so they were NOT attributed here.\n", c.UnresolvedReceiverCallers, lastSegment(c.Node.Label))
		fmt.Fprintf(&sb, "    candidates: ctx-optimize edges --relation calls --confidence AMBIGUOUS --to %s\n", c.Node.ID)
		fmt.Fprintf(&sb, "    confirm:    grep -rn '\\.%s(' .   # then check each receiver's type\n", lastSegment(c.Node.Label))
	}
	return sb.String()
}

// RenderCard is the human/agent-readable form; --json marshals CardData.
func RenderCard(c *CardData) string {
	var sb strings.Builder
	n := c.Node
	// Every value below comes from the repo and is therefore untrusted terminal
	// input — see safetext.go. Composed lines get SafeLine (a newline in a label
	// would forge an output row); the body keeps its own newlines and tabs.
	fmt.Fprintf(&sb, "%s  [%s]  %s", SafeLine(n.Label), SafeLine(n.Kind), SafeLine(n.Source))
	if n.Location != "" {
		fmt.Fprintf(&sb, " %s", SafeLine(n.Location))
	}
	sb.WriteString("\n")
	if c.Signature != "" {
		fmt.Fprintf(&sb, "  sig: %s\n", SafeLine(c.Signature))
	}
	if c.Doc != "" {
		for _, line := range strings.Split(c.Doc, "\n") {
			fmt.Fprintf(&sb, "  doc: %s\n", SafeLine(line))
		}
	}
	if c.Parent != "" {
		fmt.Fprintf(&sb, "  in: %s\n", SafeLine(c.Parent))
	}
	if c.Body != "" {
		sb.WriteString("  body:\n")
		for _, line := range strings.Split(SafeBlock(c.Body), "\n") {
			fmt.Fprintf(&sb, "    %s\n", line)
		}
	}
	writeList := func(title string, ids []string, cap int) {
		if len(ids) == 0 {
			return
		}
		fmt.Fprintf(&sb, "  %s (%d):\n", title, len(ids))
		for i, id := range ids {
			if cap > 0 && i == cap {
				fmt.Fprintf(&sb, "    … %d more\n", len(ids)-cap)
				break
			}
			fmt.Fprintf(&sb, "    %s\n", SafeLine(id))
		}
	}
	writeList("contains", c.Contains, 15)
	writeList("calls", c.Calls, 15)
	// callers are never truncated — impact answers were measured to go wrong
	// when the tail was hidden (proof S16, D2)
	writeList("called by", c.CalledBy, 0)
	// Say no out loud. `called by` above is exact; this line admits what could
	// not be placed, and names the grep that settles it — an agent must never
	// read the list as complete when it isn't.
	sb.WriteString(UnattributedNotice(c))
	if note := UntrackedNote(&c.Node); note != "" {
		fmt.Fprintf(&sb, "  %s\n", note)
	}
	// Named shortlists, under --include-ambiguous. Titled so no reader can
	// mistake them for the fact lists above.
	writeList("MAYBE called by (AMBIGUOUS — verify before acting)", c.AmbiguousCalledBy, 0)
	writeList("MAYBE calls (AMBIGUOUS — verify before acting)", c.AmbiguousCalls, 0)
	writeList("imports", c.Imports, 15)
	rels := make([]string, 0, len(c.Other))
	for r := range c.Other {
		rels = append(rels, r)
	}
	sort.Strings(rels)
	for _, r := range rels {
		writeList(r, c.Other[r], 15)
	}
	return sb.String()
}

// ---- hubs (god nodes) ----

type Hub struct {
	Node schema.Node `json:"node"`
	In   int         `json:"in"`
	Out  int         `json:"out"`
}

// Hubs returns the top-N nodes by total degree (ties by id).
func Hubs(nodes []schema.Node, edges []schema.Edge, top int, opts ...Option) []Hub {
	// God-node ranking is exactly what guessed edges corrupt (VISION.md:284),
	// so the maybes are out unless the caller insists.
	edges = forTraversal(edges, opts)
	if top <= 0 {
		top = 10
	}
	in, out := map[string]int{}, map[string]int{}
	for _, e := range edges {
		out[e.Source]++
		in[e.Target]++
	}
	hubs := make([]Hub, 0, len(nodes))
	for _, n := range nodes {
		if in[n.ID]+out[n.ID] == 0 {
			continue
		}
		hubs = append(hubs, Hub{Node: n, In: in[n.ID], Out: out[n.ID]})
	}
	sort.Slice(hubs, func(i, j int) bool {
		di, dj := hubs[i].In+hubs[i].Out, hubs[j].In+hubs[j].Out
		if di != dj {
			return di > dj
		}
		return hubs[i].Node.ID < hubs[j].Node.ID
	})
	if len(hubs) > top {
		hubs = hubs[:top]
	}
	return hubs
}
