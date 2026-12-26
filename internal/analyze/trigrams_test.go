package analyze

import (
	"fmt"
	"math/rand"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/query"
	"github.com/muthuishere/ctx-optimize/internal/schema"
)

// The near-name scan was rewritten to allocate nothing. These are the versions
// it replaced; both must say the same for every name.
func triSet(s string) map[string]bool {
	t := map[string]bool{}
	for i := 0; i+3 <= len(s); i++ {
		t[s[i:i+3]] = true
	}
	return t
}

func diceSim(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	small, big := a, b
	if len(b) < len(a) {
		small, big = b, a
	}
	inter := 0
	for t := range small {
		if big[t] {
			inter++
		}
	}
	return 2 * float64(inter) / float64(len(a)+len(b))
}

func oldDidYouMean(nodes []schema.Node, name string) string {
	want := triSet(strings.ToLower(name))
	base := triSet(strings.ToLower(lastSegment(name)))
	type cand struct {
		label string
		score float64
	}
	seen := map[string]bool{}
	var cands []cand
	for i := range nodes {
		l := nodes[i].Label
		if l == "" || seen[l] {
			continue
		}
		seen[l] = true
		got := triSet(strings.ToLower(l))
		s := diceSim(want, got)
		if b := diceSim(base, got); b > s {
			s = b
		}
		if s >= 0.3 {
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

func oldSimilar(nodes []schema.Node, name string) []Candidate {
	asked := strings.ToLower(lastSegment(normalizeName(name)))
	want := triSet(asked)
	score := map[string]float64{}
	best := map[string]*schema.Node{}
	for i := range nodes {
		n := &nodes[i]
		if !declKinds[n.Kind] || n.Kind == "file" || isImportStub(n) {
			continue
		}
		// The whole name, or one word of it: "Chekout" is HandleCheckout's.
		leaf := lastSegment(n.Label)
		s := diceSim(want, triSet(strings.ToLower(leaf)))
		for _, word := range query.Tokenize(leaf) {
			// A word counts only when it starts like the asked name.
			if len(asked) >= 3 && strings.HasPrefix(word, asked[:3]) {
				s = max(s, diceSim(want, triSet(word)))
			}
		}
		if s >= 0.5 && (best[n.Label] == nil || n.ID < best[n.Label].ID) {
			score[n.Label], best[n.Label] = s, n
		}
	}
	var out, tests []Candidate
	for _, n := range best {
		if isTestFile(n.Source) {
			tests = append(tests, candidate(n))
		} else {
			out = append(out, candidate(n))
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

func TestNearNamesUnchanged(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	words := []string{"Handle", "Checkout", "HTTP", "Server", "get", "Pod", "sync", "Kubelet", "x", "É", "né", "İd", "_", "v1", "API", "Config", "Kelvin\u212a"}
	seps := []string{"", "", "", ".", "_", "::", "/", " "}
	name := func() string {
		var b strings.Builder
		for range 1 + r.Intn(4) {
			b.WriteString(words[r.Intn(len(words))] + seps[r.Intn(len(seps))])
		}
		return b.String()
	}
	var nodes []schema.Node
	kinds := []string{"function", "method", "type", "file", "section", "class"}
	for i := range 3000 {
		n := schema.Node{ID: fmt.Sprintf("f%d.go#%d", i%50, i), Label: name(), Kind: kinds[r.Intn(len(kinds))], Source: fmt.Sprintf("f%d.go", i%50)}
		if i%9 == 0 {
			n.Source = "a_test.go"
		}
		nodes = append(nodes, n)
	}
	hits := 0
	for range 400 {
		q := name()
		if r.Intn(3) == 0 && len(q) > 4 { // a typing mistake
			q = q[:2] + q[3:]
		}
		a, b := similar(nodes, q), oldSimilar(nodes, q)
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("%q: %v, was %v", q, a, b)
		}
		if a, b := didYouMean(nodes, q), oldDidYouMean(nodes, q); a != b {
			t.Fatalf("%q: %s, was %s", q, a, b)
		}
		hits += len(a)
	}
	if hits < 100 {
		t.Fatalf("only %d near names compared", hits)
	}
}
