package compress

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var fixtureShape = map[string]Shape{
	"gotest-failing.txt": ShapeTestRun,
	"jest-failing.txt":   ShapeTestRun,
	"pytest-failing.txt": ShapeTestRun,
	"gcc-build.txt":      ShapeDiagnostics,
	"ls-long.txt":        ShapeListing,
	"grep-rn.txt":        ShapeListing,
	"git-log.txt":        ShapeGeneric,
	"refused-loop.txt":   ShapeGeneric,
}

var (
	shownRE  = regexp.MustCompile(`^(\d+) \| (.*)$`)
	markerRE = regexp.MustCompile(`x\d+ identical, lines (\d+)-(\d+)$`)
)

func loadFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// survey reads a preview back: which original line numbers it shows verbatim,
// and which inclusive ranges a collapsed-run marker says it stands for.
func survey(t *testing.T, lines []string, out string) (shown map[int]bool, runs [][2]int) {
	t.Helper()
	shown = map[int]bool{}
	for _, l := range strings.Split(out, "\n") {
		if m := shownRE.FindStringSubmatch(l); m != nil {
			n, _ := strconv.Atoi(m[1])
			if n < 1 || n > len(lines) || lines[n-1] != m[2] {
				t.Fatalf("preview line %d is not verbatim: %q", n, l)
			}
			shown[n] = true
		}
		if m := markerRE.FindStringSubmatch(l); m != nil {
			a, _ := strconv.Atoi(m[1])
			b, _ := strconv.Atoi(m[2])
			runs = append(runs, [2]int{a, b})
		}
	}
	return shown, runs
}

// survives: a line is recoverable from the preview when it is shown verbatim
// or lies inside a collapsed run whose first and last lines are shown.
func survives(k int, shown map[int]bool, runs [][2]int) bool {
	if shown[k] {
		return true
	}
	for _, r := range runs {
		if k >= r[0] && k <= r[1] && shown[r[0]] && shown[r[1]] {
			return true
		}
	}
	return false
}

func TestFixtureShapesAreDetected(t *testing.T) {
	for name, want := range fixtureShape {
		lines := Lines(loadFixture(t, name))
		if got := Classify(lines, Off{}); got != want {
			t.Errorf("%s: shape %s, want %s", name, got, want)
		}
	}
}

// Under the 100-line budget (ADR 53) every error line survives while the
// errors fit, and the first and last error always do.
func TestSmartPreviewKeepsErrorLines(t *testing.T) {
	for name := range fixtureShape {
		lines := Lines(loadFixture(t, name))
		shape := Classify(lines, Off{})
		out, _ := Render(lines, SmartKeep(lines, shape), true, Options{})
		shown, runs := survey(t, lines, out)
		if len(shown) > DefaultMaxLines {
			t.Errorf("%s: %d lines shown, budget %d", name, len(shown), DefaultMaxLines)
		}
		var errs []int
		for k, l := range lines {
			if diagFlags(l)&fErr != 0 {
				errs = append(errs, k+1)
			}
		}
		if len(errs) == 0 {
			continue
		}
		for _, k := range []int{errs[0], errs[len(errs)-1]} {
			if !survives(k, shown, runs) {
				t.Errorf("%s: error line %d lost: %q", name, k, lines[k-1])
			}
		}
		if len(errs) <= 10 {
			for _, k := range errs {
				if !survives(k, shown, runs) {
					t.Errorf("%s: error line %d lost: %q", name, k, lines[k-1])
				}
			}
		}
	}
}

func TestCollapseKeepsFirstLastAndRange(t *testing.T) {
	lines := Lines(loadFixture(t, "refused-loop.txt"))
	p, _ := Render(lines, SmartKeep(lines, ShapeGeneric), true, Options{})
	if !strings.Contains(p, "x300 identical, lines 2-301") {
		t.Fatalf("no collapsed marker:\n%s", p)
	}
	if !strings.Contains(p, "2 | 2026-11-27T10:00:01Z dial 10.0.0.5:5432") || !strings.Contains(p, "301 | 2026-11-27T10:00:01Z dial") {
		t.Fatalf("run first/last not verbatim:\n%s", p)
	}
}

func TestCollapseNeedsThreeIdenticalLines(t *testing.T) {
	lines := []string{"a", "b", "b", "c"}
	start, end := runSpans(lines, true)
	if end[1] != 1 || start[2] != 2 {
		t.Fatalf("two identical lines must not collapse: %v %v", start, end)
	}
}

// Opting everything out gives back the ADR 39 preview byte for byte.
func TestOptOutIsADR39Preview(t *testing.T) {
	for name := range fixtureShape {
		lines := Lines(loadFixture(t, name))
		want, wantGap := Preview(lines, Options{})
		got, gotGap := Render(lines, GenericKeep(lines), false, Options{})
		if got != want || gotGap != wantGap {
			t.Errorf("%s: opt-out preview differs from ADR 39", name)
		}
	}
}

// A smart preview is never larger than the generic one, nor the input.
func TestNeverLargerThanInput(t *testing.T) {
	for name := range fixtureShape {
		text := loadFixture(t, name)
		out, changed, _ := Process(t.TempDir(), Input{Text: text}, Options{}, 7)
		if changed && len(out) >= len(text) {
			t.Errorf("%s: output not smaller than input", name)
		}
	}
}

func TestCompressSmartOffSwitchesShapeOff(t *testing.T) {
	lines := Lines(loadFixture(t, "gcc-build.txt"))
	if Classify(lines, Off{Diagnostics: true}) == ShapeDiagnostics {
		t.Fatal("diagnostics shape still detected with its opt-out")
	}
}

// TestFixtureReport prints the size/quality table for ADR 51 (go test -v -run Report).
func TestFixtureReport(t *testing.T) {
	t.Log("fixture | shape | bytes in | bytes out | diagnostics | diagnostics surviving")
	for name := range fixtureShape {
		text := loadFixture(t, name)
		lines := Lines(text)
		out, changed, _ := Process(t.TempDir(), Input{Text: text}, Options{}, 7)
		diags, kept := 0, 0
		shown, runs := survey(t, lines, out)
		for k, l := range lines {
			if diagFlags(l)&(fErr|fWarn|fSummary) != 0 || compileRE.MatchString(l) {
				diags++
				if survives(k+1, shown, runs) {
					kept++
				}
			}
		}
		t.Logf("%s | %s | %d | %d | %d | %d/%d (changed=%t)", name, Classify(lines, Off{}), len(text), len(out), diags, kept, diags, changed)
	}
}

// Collapsing must never make the preview larger than the ADR 39 one (review finding).
func TestCollapseNeverLargerThanADR39(t *testing.T) {
	var ls []string
	for i := 0; i < 3; i++ {
		ls = append(ls, "same line")
	}
	for i := 0; i < 60; i++ {
		ls = append(ls, fmt.Sprintf("unique line %d", i))
	}
	text := strings.Join(ls, "\n") + "\n"
	allOff := Off{TestRun: true, Diagnostics: true, Listing: true, Collapse: true}
	on, _, _ := Process(t.TempDir(), Input{Text: text}, Options{}, 7)
	off, _, _ := Process(t.TempDir(), Input{Text: text}, Options{Off: allOff}, 7)
	if len(on) > len(off) {
		t.Fatalf("smart output %d bytes > ADR 39 output %d bytes", len(on), len(off))
	}
}
