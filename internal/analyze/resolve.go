package analyze

// Member-name tiers and the not-found error (ADR
// 2026-12-22-bare-member-name-resolve).

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/muthuishere/ctx-optimize/internal/schema"
)

// NotFoundError: an identifier no tier matched. It is never answered by token
// overlap — the near names are listed, and --fuzzy opts into the first.
type NotFoundError struct {
	Name       string
	Candidates []Candidate
}

func (e *NotFoundError) Error() string {
	var b strings.Builder
	labels := make([]string, len(e.Candidates))
	for i, c := range e.Candidates {
		labels[i] = c.Label
	}
	// The first line stands alone: verify prints only it.
	fmt.Fprintf(&b, "no node matching %q — refusing to guess; nearest: %s (none of them is it)", e.Name, strings.Join(labels, ", "))
	for _, c := range e.Candidates {
		fmt.Fprintf(&b, "\n  %s  [%s]  %s  %s", c.Label, c.Kind, c.ID, c.Location)
	}
	b.WriteString("\n(use an exact label or id; card, affected, explain and change-plan take --fuzzy to accept the first)")
	return b.String()
}

func candidate(n *schema.Node) Candidate {
	return Candidate{ID: n.ID, Label: n.Label, Kind: n.Kind, Source: n.Source, Location: n.Location}
}

// nearest is the best-scoring five, one per label, import stubs only when
// nothing else scored.
func nearest(nodes []schema.Node, scores []int) []Candidate {
	var hits []int
	for i, s := range scores {
		if s > 0 {
			hits = append(hits, i)
		}
	}
	sort.Slice(hits, func(a, b int) bool {
		x, y := &nodes[hits[a]], &nodes[hits[b]]
		if scores[hits[a]] != scores[hits[b]] {
			return scores[hits[a]] > scores[hits[b]]
		}
		if isImportStub(x) != isImportStub(y) {
			return isImportStub(y)
		}
		return x.ID < y.ID
	})
	var out []Candidate
	seen := map[string]bool{}
	for _, i := range hits {
		if len(out) < 5 && !seen[nodes[i].Label] {
			seen[nodes[i].Label] = true
			c := candidate(&nodes[i])
			c.Score = scores[i]
			out = append(out, c)
		}
	}
	return out
}

// normalizeName reads the spellings agents use for a member as one.
func normalizeName(name string) string {
	s := strings.TrimSuffix(strings.TrimSpace(name), "()")
	return strings.NewReplacer("::", ".", "#", ".").Replace(s)
}

func looksLikeIdentifier(name string) bool {
	return strings.IndexFunc(strings.TrimSpace(name), unicode.IsSpace) < 0
}

// memberMatch finds the definitions whose label ends in ".suffix". One
// (label, file) pair wins; several are ambiguous; none is (nil, nil). Non-test
// definitions hide test ones.
func memberMatch(nodes []schema.Node, name, suffix string) (*schema.Node, error) {
	want := "." + strings.ToLower(suffix)
	var real, test []*schema.Node
	for i := range nodes {
		n := &nodes[i]
		if !declKinds[n.Kind] || n.Kind == "file" || !strings.HasSuffix(strings.ToLower(n.Label), want) {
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
	for _, mark := range []string{"/test/", "/tests/", "/__tests__/", "_test.", ".test.", ".spec.", "/test_"} {
		if strings.Contains(s, mark) {
			return true
		}
	}
	base := source[strings.LastIndexByte(source, '/')+1:]
	stem, _, _ := strings.Cut(base, ".")
	return strings.HasSuffix(stem, "Test") || strings.HasSuffix(stem, "Tests")
}
