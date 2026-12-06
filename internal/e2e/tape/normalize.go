package tape

import (
	"path/filepath"
	"regexp"
	"strings"
)

// Normalizer rewrites run-specific values in text so a tool result recorded in one run equals
// the same result seen in another: the run's temp root -> ${ROOT}, UUIDs -> ${uuid_N} (numbered
// by first appearance), RFC3339 timestamps -> ${ts}.
type Normalizer struct {
	Roots []string // absolute directories (each also tried with symlinks resolved)
	// Volatile are host-specific patterns replaced by ${vol} (a host that prints a random chunk id
	// or a wall-clock time inside its tool results).
	Volatile []*regexp.Regexp
}

var (
	uuidRe = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	tsRe   = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:?\d{2})?\b`)
)

// NewNormalizer builds a normalizer for the given roots.
func NewNormalizer(roots ...string) *Normalizer {
	n := &Normalizer{}
	for _, r := range roots {
		if r == "" {
			continue
		}
		n.Roots = append(n.Roots, r)
		if rr, err := filepath.EvalSymlinks(r); err == nil && rr != r {
			n.Roots = append(n.Roots, rr)
		}
	}
	return n
}

// ApplyRoots replaces only the run's root paths with ${ROOT} (used on recorded REPLY chunks, where
// a scripted tool input names a path inside the run: ids and timestamps there must stay exact).
func (n *Normalizer) ApplyRoots(s string) string {
	if n == nil {
		return s
	}
	for _, r := range n.Roots {
		s = strings.ReplaceAll(s, r, "${ROOT}")
	}
	return s
}

// Expand puts this run's root back where a recording wrote ${ROOT}.
func (n *Normalizer) Expand(s string) string {
	if n == nil || len(n.Roots) == 0 {
		return s
	}
	return strings.ReplaceAll(s, "${ROOT}", n.Roots[0])
}

// Apply returns s with volatile values replaced. Safe on a nil receiver (no root replacement).
func (n *Normalizer) Apply(s string) string {
	if n != nil {
		for _, r := range n.Roots {
			s = strings.ReplaceAll(s, r, "${ROOT}")
		}
	}
	if n != nil {
		for _, re := range n.Volatile {
			s = re.ReplaceAllLiteralString(s, "${vol}")
		}
	}
	seen := map[string]int{}
	s = uuidRe.ReplaceAllStringFunc(s, func(u string) string {
		u = strings.ToLower(u)
		i, ok := seen[u]
		if !ok {
			i = len(seen) + 1
			seen[u] = i
		}
		return "${uuid_" + itoa(i) + "}"
	})
	return tsRe.ReplaceAllLiteralString(s, "${ts}")
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	p := len(b)
	for i > 0 {
		p--
		b[p] = byte('0' + i%10)
		i /= 10
	}
	return string(b[p:])
}
