package compress

import (
	"fmt"
	"regexp"
	"strings"
)

// Off switches smart previews off, per shape or for run collapsing. The zero
// value means everything is on (ADR 51).
type Off struct {
	TestRun, Diagnostics, Listing, Collapse bool
}

// Shape is what the content of a tool result looks like. It is detected from
// the lines, never from the command, and a wrong guess can only change which
// lines are shown: every diagnostic line stays reachable.
type Shape string

const (
	ShapeGeneric     Shape = "generic"
	ShapeTestRun     Shape = "test-run"
	ShapeDiagnostics Shape = "diagnostics"
	ShapeListing     Shape = "listing"
)

// Test runners: a failing test's header, and the summary verdict lines.
var (
	failRE    = regexp.MustCompile(`^(--- FAIL|FAIL\t|FAIL:|FAILED |=+ FAILURES =+|\s*✕|\s*× |\s*● )`)
	summaryRE = regexp.MustCompile(`^(ok\s|PASS\s*$|FAIL\s*$|PASS\s|FAIL\s|Tests:|Test Suites:|=+ .*(passed|failed).* =+|\d+ (passed|failed)|=+ short test summary)`)
	// compiler and linter diagnostics: path:line[:col]: error|warning|note, or path(line,col): error
	compileRE = regexp.MustCompile(`(?i)^[^\s:(][^:(]*(:\d+(:\d+)?:|\(\d+(,\d+)?\):)\s*(fatal error|error|warning|note)\b`)
	// listing-like lines: ls -l, git log, grep -rn, find
	listRE = regexp.MustCompile(`^(commit [0-9a-f]{7,40}$|[-dlbcps][-rwxsStT]{9}[ @+.]|[^:\s]*[./][^:\s]*:\d+:|[^\s]*[./][^\s]*$)`)
)

// Per-line classification bits. Every line is matched once (scan) and the
// result is reused by Classify, SmartKeep and Select across all preview
// candidates (ADR 51 perf follow-up).
const (
	fFail uint8 = 1 << iota
	fCompile
	fList
	fDiag
	fSummary
)

// scan holds the per-line classification of lines. Identical consecutive lines
// share one classification, so a 1M-line loop costs one match, not a million.
type scan struct {
	lines   []string
	flags   []uint8
	summary bool // fSummary computed (only a test-run preview needs it)
}

func newScan(lines []string) *scan {
	s := &scan{lines: lines, flags: make([]uint8, len(lines))}
	for i, l := range lines {
		if i > 0 && l == lines[i-1] {
			s.flags[i] = s.flags[i-1]
			continue
		}
		var f uint8
		// Cheap necessary conditions first; each is implied by its regexp, so a
		// skipped match could never have matched (the legacy test pins this).
		if mayFail(l) && failRE.MatchString(l) {
			f |= fFail
		}
		if (strings.IndexByte(l, ':') >= 0 || strings.IndexByte(l, '(') >= 0) && compileRE.MatchString(l) {
			f |= fCompile
		}
		if l != "" && mayList(l) && listRE.MatchString(l) {
			f |= fList
		}
		if diagRE.MatchString(l) {
			f |= fDiag
		}
		s.flags[i] = f
	}
	return s
}

// mayFail: failRE starts with one of -,F,=, whitespace, ✕ (E2), × (C3), ● (E2).
func mayFail(l string) bool {
	if l == "" {
		return false
	}
	switch l[0] {
	case '-', 'F', '=', ' ', '\t', '\n', '\v', '\f', '\r', 0xE2, 0xC3:
		return true
	}
	return false
}

// mayList: listRE needs a '.' or '/' (path-ish lines), or a leading ls -l
// type letter / "commit ", all of which start with one of -dlbcps.
func mayList(l string) bool {
	if strings.IndexByte(l, '.') >= 0 || strings.IndexByte(l, '/') >= 0 {
		return true
	}
	return strings.IndexByte("-dlbcps", l[0]) >= 0
}

// withSummary fills fSummary on first use.
func (s *scan) withSummary() {
	if s.summary {
		return
	}
	s.summary = true
	for i, l := range s.lines {
		if i > 0 && l == s.lines[i-1] {
			s.flags[i] |= s.flags[i-1] & fSummary
			continue
		}
		if summaryRE.MatchString(l) {
			s.flags[i] |= fSummary
		}
	}
}

// Classify picks the shape of lines. Order: test run, diagnostics, listing,
// then generic. A shape needs a clear signal (two diagnostics, 80% of the
// non-empty lines listing-like, at least ten of them).
func Classify(lines []string, off Off) Shape { return newScan(lines).classify(off) }

func (s *scan) classify(off Off) Shape {
	var tr, dg, ls, nonEmpty int
	for i, l := range s.lines {
		if l != "" {
			nonEmpty++
		}
		f := s.flags[i]
		if f&fFail != 0 {
			tr++
		}
		if f&fCompile != 0 {
			dg++
		}
		if f&fList != 0 {
			ls++
		}
	}
	switch {
	case !off.TestRun && tr > 0:
		return ShapeTestRun
	case !off.Diagnostics && dg >= 2:
		return ShapeDiagnostics
	case !off.Listing && nonEmpty >= 10 && ls*10 >= nonEmpty*8:
		return ShapeListing
	}
	return ShapeGeneric
}

// SmartKeep returns the 0-based indexes a shape wants to show, ascending.
// Unlike the generic selection it keeps every diagnostic line: nothing that
// matches the diagnostic words is capped away.
func SmartKeep(lines []string, shape Shape) []int { return newScan(lines).smartKeep(shape) }

func (s *scan) smartKeep(shape Shape) []int {
	lines := s.lines
	n := len(lines)
	keep := make([]bool, n)
	add := func(i int) {
		if i >= 0 && i < n {
			keep[i] = true
		}
	}
	if shape == ShapeTestRun {
		s.withSummary()
	}
	ends := 3
	if shape == ShapeListing {
		ends = 5
	}
	for i := 0; i < ends; i++ {
		add(i)
		add(n - 1 - i)
	}
	if shape != ShapeListing {
		mid := (n - 3) / 2
		for i := 0; i < 3; i++ {
			add(mid + i)
		}
	}
	for i := range lines {
		f := s.flags[i]
		if f&(fDiag|fCompile) != 0 {
			add(i)
		}
		if shape == ShapeTestRun {
			if f&fFail != 0 { // the failure header and the assertion lines after it
				for j := i; j <= i+6 && j < n; j++ {
					add(j)
				}
			}
			if f&fSummary != 0 {
				add(i)
			}
		}
	}
	return sortedKeys(keep)
}

// GenericKeep is the ADR 39 selection (cap on diagnostics included).
func GenericKeep(lines []string) []int { return Select(lines) }

// sortedKeys lists the set indexes of keep, ascending.
func sortedKeys(keep []bool) []int {
	var out []int
	for i, k := range keep {
		if k {
			out = append(out, i)
		}
	}
	return out
}

// minRun is the shortest run of identical lines that collapses.
const minRun = 3

// runSpans maps every line to the span of its run: a run of at least minRun
// identical consecutive lines when collapse is on, otherwise the line itself.
func runSpans(lines []string, collapse bool) (start, end []int) {
	n := len(lines)
	start, end = make([]int, n), make([]int, n)
	for i := range lines {
		start[i], end[i] = i, i
	}
	if !collapse {
		return start, end
	}
	for i := 0; i < n; {
		j := i
		for j+1 < n && lines[j+1] == lines[i] {
			j++
		}
		if j-i+1 >= minRun {
			for k := i; k <= j; k++ {
				start[k], end[k] = i, j
			}
		}
		i = j + 1
	}
	return start, end
}

// Render shows the kept lines as groups. A group is one verbatim line, or a
// collapsed run shown as its first line, a marker with the repeat count and
// line range, and its last line. Original line numbers are kept throughout.
func Render(lines []string, keep []int, collapse bool, o Options) (preview string, firstGap [2]int) {
	start, end := runSpans(lines, collapse)
	return render(lines, keep, start, end, o)
}

// render is Render over precomputed run spans, so candidates share them.
func render(lines []string, keep []int, start, end []int, o Options) (preview string, firstGap [2]int) {
	o = o.norm()
	var groups [][2]int
	last := -1 // keep is ascending, so start[k] never goes back: one compare replaces a set
	for _, k := range keep {
		s, e := k, k // nil spans: no collapsing, every line is its own group
		if start != nil {
			s, e = start[k], end[k]
		}
		if s == last {
			continue
		}
		last = s
		groups = append(groups, [2]int{s, e})
	}
	var b []byte
	prev := -1
	emit := func(s string) { b = append(b, s...) }
	for _, g := range groups {
		s, e := g[0], g[1]
		if s != prev+1 {
			emit("...\n")
			if firstGap == [2]int{} {
				firstGap = [2]int{prev + 2, s}
			}
		}
		emit(fmtLine(s+1, clip(lines[s], o.LineBytes)))
		if e > s {
			emit(fmtMarker(e-s+1, s+1, e+1))
			emit(fmtLine(e+1, clip(lines[e], o.LineBytes)))
		}
		prev = e
	}
	if prev != len(lines)-1 {
		emit("...\n")
		if firstGap == [2]int{} {
			firstGap = [2]int{prev + 2, len(lines)}
		}
	}
	return string(b), firstGap
}

func fmtLine(n int, text string) string { return fmt.Sprintf("%d | %s\n", n, text) }

func fmtMarker(count, from, to int) string {
	return fmt.Sprintf("  x%d identical, lines %d-%d\n", count, from, to)
}
