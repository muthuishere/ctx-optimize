package analyze

// Member-name tiers and the not-found error (ADR
// 2026-12-22-bare-member-name-resolve).

import (
	"fmt"
	"iter"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/muthuishere/ctx-optimize/internal/query"
	"github.com/muthuishere/ctx-optimize/internal/schema"
)

// NotFoundError: an identifier no tier matched. It is never answered by token
// overlap — the near names are listed, and --fuzzy opts into the first.
type NotFoundError struct {
	Name       string
	Candidates []Candidate
}

func (e *NotFoundError) Error() string {
	if len(e.Candidates) == 0 {
		return fmt.Sprintf("no node matching %q: not found", e.Name)
	}
	var b strings.Builder
	labels := make([]string, len(e.Candidates))
	for i, c := range e.Candidates {
		labels[i] = c.Label
	}
	// The first line stands alone: verify prints only it.
	fmt.Fprintf(&b, "no node matching %q — refusing to guess; did you mean: %s?", e.Name, strings.Join(labels, ", "))
	for _, c := range e.Candidates {
		fmt.Fprintf(&b, "\n  [%s]  %s  %s", c.Kind, c.ID, c.Location)
	}
	b.WriteString("\n(use an exact label or id; card, affected, explain and change-plan take --fuzzy to accept the first)")
	return b.String()
}

func candidate(n *schema.Node) Candidate {
	return Candidate{ID: n.ID, Label: n.Label, Kind: n.Kind, Source: n.Source, Location: n.Location}
}

// Names are the symbols of one store that may be offered for a missing name;
// Prefix is the module path its ids and sources get in the whole repo.
type Names struct {
	Prefix string
	List   []Candidate // see NamesOf
}

// NamesOf keeps the nodes that can be offered.
func NamesOf(nodes []Candidate) []Candidate {
	return slices.Clip(slices.DeleteFunc(nodes, func(c Candidate) bool { return !offered(c.Kind) }))
}

func offered(kind string) bool { return declKinds[kind] && kind != "file" }

// Missing is ResolveVia's answer for one word that ResolveNamed did not find,
// without the graph.
func Missing(parts []Names, name string) error {
	return &NotFoundError{Name: name, Candidates: near(func(yield func(string, Candidate) bool) {
		for _, p := range parts {
			for _, c := range p.List {
				if !yield(p.Prefix, c) {
					return
				}
			}
		}
	}, name)}
}

func similar(nodes []schema.Node, name string) []Candidate {
	return near(func(yield func(string, Candidate) bool) {
		for i := range nodes {
			if offered(nodes[i].Kind) && !yield("", candidate(&nodes[i])) {
				return
			}
		}
	}, name)
}

// near is up to five code symbols whose last name segment truly resembles
// the asked one (trigram dice >= 0.5). Docs, config keys and import stubs are
// never offered for an identifier.
func near(all iter.Seq2[string, Candidate], name string) []Candidate {
	asked := strings.ToLower(lastSegment(normalizeName(name)))
	want := newTrigrams(asked)
	var tmp trigrams
	score := map[string]float64{}
	best := map[string]Candidate{}
	for prefix, c := range all {
		if prefix == "" && strings.HasPrefix(c.ID, "module://") { // isImportStub
			continue
		}
		// The whole name, or one word of it: "Chekout" is HandleCheckout's.
		leaf := lastSegment(c.Label)
		tmp = tmp.read(leaf)
		s := want.dice(tmp)
		// A word counts only when it starts like the asked name. Such a word puts
		// its first trigram in the leaf's set, so most leaves need no splitting.
		if len(want) > 0 && tmp.has(asked) {
			for _, word := range query.Tokenize(leaf) {
				if strings.HasPrefix(word, asked[:3]) {
					tmp = tmp.read(word)
					s = max(s, want.dice(tmp))
				}
			}
		}
		if s < 0.5 {
			continue
		}
		c.ID = prefix + c.ID
		if c.Source != "" && !strings.Contains(c.Source, "://") {
			c.Source = prefix + c.Source
		}
		if old, ok := best[c.Label]; !ok || c.ID < old.ID {
			score[c.Label], best[c.Label] = s, c
		}
	}
	var out, tests []Candidate
	for _, c := range best {
		if isTestFile(c.Source) {
			tests = append(tests, c)
		} else {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		out = tests
	}
	sort.Slice(out, func(a, b int) bool {
		if x, y := score[out[a].Label], score[out[b].Label]; x != y {
			return x > y
		}
		return out[a].ID < out[b].ID
	})
	return out[:min(len(out), 5)]
}

// normalizeName reads the spellings agents use for a member as one.
func normalizeName(name string) string {
	s := strings.TrimSuffix(strings.TrimSpace(name), "()")
	return strings.NewReplacer("::", ".", "#", ".").Replace(s)
}

func looksLikeIdentifier(name string) bool {
	return strings.IndexFunc(strings.TrimSpace(name), unicode.IsSpace) < 0
}

// memberMatch finds the definitions whose label ends in ".suffix".
func memberMatch(nodes []schema.Node, name, suffix string) (*schema.Node, error) {
	want := "." + strings.ToLower(suffix)
	return oneDefinition(nodes, name, func(label string) bool { return strings.HasSuffix(strings.ToLower(label), want) })
}

// sameName applies the member-name rule to an exact label (ADR 2026-12-22-same-name-definitions). A label
// in the asked case hides other-case ones: asking "Store" is not asking "store".
// A label nothing defines keeps the deterministic pick.
func sameName(nodes []schema.Node, asked, label string, hit *schema.Node) (*schema.Node, error) {
	exact := slices.ContainsFunc(nodes, func(n schema.Node) bool { return declKinds[n.Kind] && n.Label == label })
	def, err := oneDefinition(nodes, asked, func(l string) bool { return l == label || (!exact && strings.EqualFold(l, label)) })
	if def == nil && err == nil {
		return hit, nil
	}
	return def, err
}

// oneDefinition applies the preference rule to the definitions whose label matches: one (label, file) pair
// wins; several are ambiguous; none is (nil, nil). Non-test definitions hide test ones.
func oneDefinition(nodes []schema.Node, name string, match func(label string) bool) (*schema.Node, error) {
	var real, test []*schema.Node
	for i := range nodes {
		n := &nodes[i]
		if !declKinds[n.Kind] || n.Kind == "file" || !match(n.Label) {
			continue
		}
		if isTestFile(n.Source) {
			test = append(test, n)
		} else {
			real = append(real, n)
		}
	}
	if len(real) == 0 {
		real = test
	}
	if len(real) == 0 {
		return nil, nil
	}
	sort.Slice(real, func(i, j int) bool { return real[i].ID < real[j].ID })
	seen := map[[2]string]bool{}
	var distinct []Candidate
	for _, n := range real {
		if k := [2]string{n.Label, n.Source}; !seen[k] {
			seen[k] = true
			distinct = append(distinct, candidate(n))
		}
	}
	if len(distinct) == 1 {
		return real[0], nil
	}
	if len(distinct) > 5 {
		distinct = distinct[:5]
	}
	return nil, &AmbiguousError{Name: name, Candidates: distinct}
}

// isTestFile: the path conventions of the embedded languages.
func isTestFile(source string) bool {
	s := "/" + strings.ToLower(source)
	for _, mark := range []string{"/test/", "/tests/", ".tests/", "/__tests__/", "_test.", "_tests.blood", ".test.", ".spec.", "/test_"} {
		if strings.Contains(s, mark) {
			return true
		}
	}
	base := source[strings.LastIndexByte(source, '/')+1:]
	stem, _, _ := strings.Cut(base, ".")
	return strings.HasSuffix(stem, "Test") || strings.HasSuffix(stem, "Tests")
}
