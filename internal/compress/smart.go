package compress

import (
	"fmt"
	"regexp"
	"sort"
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

// Classify picks the shape of lines. Order: test run, diagnostics, listing,
// then generic. A shape needs a clear signal (two diagnostics, 80% of the
// non-empty lines listing-like, at least ten of them).
func Classify(lines []string, off Off) Shape {
	var tr, dg, ls, nonEmpty int
	for _, l := range lines {
		if l != "" {
			nonEmpty++
		}
		if failRE.MatchString(l) {
			tr++
		}
		if compileRE.MatchString(l) {
			dg++
		}
		if l != "" && listRE.MatchString(l) {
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
func SmartKeep(lines []string, shape Shape) []int {
	n := len(lines)
	keep := map[int]bool{}
	add := func(i int) {
		if i >= 0 && i < n {
			keep[i] = true
		}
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
	for i, l := range lines {
		if diagRE.MatchString(l) || compileRE.MatchString(l) {
			add(i)
		}
		if shape == ShapeTestRun {
			if failRE.MatchString(l) { // the failure header and the assertion lines after it
				for j := i; j <= i+6 && j < n; j++ {
					add(j)
				}
			}
			if summaryRE.MatchString(l) {
				add(i)
			}
		}
	}
	return sortedKeys(keep)
}

// GenericKeep is the ADR 39 selection (cap on diagnostics included).
func GenericKeep(lines []string) []int { return Select(lines) }

func sortedKeys(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for i := range m {
		out = append(out, i)
	}
	sort.Ints(out)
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
	o = o.norm()
	start, end := runSpans(lines, collapse)
	var groups [][2]int
	seen := map[int]bool{}
	for _, k := range keep {
		if seen[start[k]] {
			continue
		}
		seen[start[k]] = true
		groups = append(groups, [2]int{start[k], end[k]})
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
