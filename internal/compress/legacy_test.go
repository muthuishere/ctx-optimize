package compress

import (
	"fmt"
	"sort"
	"strings"
	"testing"
)

// Reference copy of the pre-optimisation selection and candidate code (every
// line matched afresh, per candidate). TestOptimisedMatchesLegacy pins the
// optimised path to it byte for byte. Do not "simplify" this file.

func legacyClassify(lines []string, off Off) Shape {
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

func legacySmartKeep(lines []string, shape Shape) []int {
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
			if failRE.MatchString(l) {
				for j := i; j <= i+6 && j < n; j++ {
					add(j)
				}
			}
			if summaryRE.MatchString(l) {
				add(i)
			}
		}
	}
	return legacySorted(keep)
}

func legacySelect(lines []string) []int {
	n := len(lines)
	keep := map[int]bool{}
	add := func(i int) {
		if i >= 0 && i < n {
			keep[i] = true
		}
	}
	for i := 0; i < 3; i++ {
		add(i)
		add(n - 1 - i)
	}
	mid := (n - 3) / 2
	for i := 0; i < 3; i++ {
		add(mid + i)
	}
	var diag []int
	for i, l := range lines {
		if diagRE.MatchString(l) {
			diag = append(diag, i)
		}
	}
	if len(diag) > maxDiagnostics {
		h := maxDiagnostics / 2
		diag = append(append([]int{}, diag[:h]...), diag[len(diag)-h:]...)
	}
	for _, i := range diag {
		add(i)
	}
	return legacySorted(keep)
}

func legacySorted(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for i := range m {
		out = append(out, i)
	}
	sort.Ints(out)
	return out
}

func legacyRender(lines []string, keep []int, collapse bool, o Options) (string, [2]int) {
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
	var firstGap [2]int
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

func legacyBestPreview(lines []string, in Input, o Options, path string) (string, bool) {
	o = o.norm()
	build := func(preview string, gap [2]int) string {
		if gap == [2]int{} {
			gap = [2]int{1, len(lines)}
		}
		var b strings.Builder
		b.WriteString(preview)
		if in.ExitCode != nil {
			fmt.Fprintf(&b, "exit status: %d\n", *in.ExitCode)
		}
		fmt.Fprintf(&b, "\nOriginal: %s\n", path)
		fmt.Fprintf(&b, "Read specific lines: ctx-optimize read-lines %s --from %d --to %d\n", path, gap[0], gap[1])
		return b.String()
	}
	collapse := !o.Off.Collapse
	var cands []string
	if shape := legacyClassify(lines, o.Off); shape != ShapeGeneric {
		p, g := legacyRender(lines, legacySmartKeep(lines, shape), collapse, o)
		cands = append(cands, build(p, g))
	}
	p, g := legacyRender(lines, legacySelect(lines), collapse, o)
	cands = append(cands, build(p, g))
	p, g = legacyRender(lines, legacySelect(lines), false, o)
	cands = append(cands, build(p, g))
	best := ""
	for _, c := range cands {
		if len(c) < len(in.Text) && (best == "" || len(c) < len(best)) {
			best = c
		}
	}
	return best, best != ""
}

// equivalenceInputs: every fixture plus synthetic shapes the fixtures miss.
func equivalenceInputs(t *testing.T) map[string]string {
	in := map[string]string{}
	for name := range fixtureShape {
		in[name] = loadFixture(t, name)
	}
	var many, runs, mixed, crlf []string
	for i := 0; i < 200; i++ {
		many = append(many, fmt.Sprintf("src/f%d.c:%d:3: error: bad thing %d", i%7, i, i))
	}
	for i := 0; i < 5; i++ {
		runs = append(runs, "same line")
	}
	for i := 0; i < 80; i++ {
		runs = append(runs, fmt.Sprintf("unique %d", i))
		if i%9 == 0 {
			runs = append(runs, "", "", "", "repeat panic: boom", "repeat panic: boom", "repeat panic: boom")
		}
	}
	for i := 0; i < 120; i++ {
		switch i % 4 {
		case 0:
			mixed = append(mixed, fmt.Sprintf("--- FAIL: TestX%d (0.00s)", i))
		case 1:
			mixed = append(mixed, "ok  \tpkg/a\t0.1s")
		case 2:
			mixed = append(mixed, strings.Repeat("long ", 40)+" warning: é")
		default:
			mixed = append(mixed, "")
		}
	}
	for i := 0; i < 60; i++ {
		crlf = append(crlf, fmt.Sprintf("-rw-r--r--  1 u g  %d Nov 27 file%d.txt", i, i))
	}
	in["many-diagnostics"] = strings.Join(many, "\n") + "\n"
	in["runs"] = strings.Join(runs, "\n") + "\n"
	in["mixed"] = strings.Join(mixed, "\n")
	in["clip-long-lines"] = strings.Repeat("x", 900) + " error\n" + strings.Repeat("é", 600) + "\n" + strings.Join(many[:30], "\n") + "\n"
	in["listing"] = strings.Join(crlf, "\n") + "\n"
	return in
}

func TestOptimisedMatchesLegacy(t *testing.T) {
	zero := 0
	one := 1
	offs := []Off{{}, {TestRun: true}, {Diagnostics: true}, {Listing: true}, {Collapse: true},
		{TestRun: true, Diagnostics: true, Listing: true, Collapse: true}}
	for name, text := range equivalenceInputs(t) {
		lines := Lines(text)
		for _, off := range offs {
			for _, code := range []*int{nil, &zero, &one} {
				o := Options{Off: off}
				in := Input{Text: text, ExitCode: code}
				path := "/store/artifact-x.txt"
				wantOut, wantOK := legacyBestPreview(lines, in, o, path)
				gotOut, gotOK := bestPreview(lines, in, o, path)
				if gotOK != wantOK || gotOut != wantOut {
					t.Errorf("%s off=%+v: optimised output differs from legacy (ok %v/%v, %d/%d bytes)", name, off, gotOK, wantOK, len(gotOut), len(wantOut))
				}
			}
		}
		// the public selectors too
		if g, w := Classify(lines, Off{}), legacyClassify(lines, Off{}); g != w {
			t.Errorf("%s: Classify %s != %s", name, g, w)
		}
		if g, w := fmt.Sprint(Select(lines)), fmt.Sprint(legacySelect(lines)); g != w {
			t.Errorf("%s: Select differs", name)
		}
		for _, sh := range []Shape{ShapeGeneric, ShapeTestRun, ShapeDiagnostics, ShapeListing} {
			if g, w := fmt.Sprint(SmartKeep(lines, sh)), fmt.Sprint(legacySmartKeep(lines, sh)); g != w {
				t.Errorf("%s: SmartKeep(%s) differs", name, sh)
			}
		}
	}
}

// The final output (Decide, what the model really gets) either keeps every
// diagnostic line reachable or is exactly the generic ADR 39 preview. The cap
// of 40 diagnostics is deliberate; this pins that the smart path never hides
// a diagnostic that the ADR 39 path would also have hidden differently.
func TestFinalOutputKeepsDiagnosticsOrIsADR39(t *testing.T) {
	allOff := Off{TestRun: true, Diagnostics: true, Listing: true, Collapse: true}
	sawAll, sawADR39 := false, false
	for name, text := range equivalenceInputs(t) {
		if strings.HasPrefix(name, "clip-") { // survey needs verbatim lines
			continue
		}
		root := t.TempDir()
		got := Decide(root, Input{Text: text}, Options{}, 7)
		if !got.Changed {
			continue
		}
		adr39 := Decide(root, Input{Text: text}, Options{Off: allOff}, 7)
		lines := Lines(text)
		shown, runs := survey(t, lines, got.Out)
		all := true
		for k, l := range lines {
			if (diagRE.MatchString(l) || compileRE.MatchString(l)) && !survives(k+1, shown, runs) {
				all = false
				break
			}
		}
		switch {
		case all:
			sawAll = true
		case got.Out == adr39.Out:
			sawADR39 = true
		default:
			t.Errorf("%s: final output loses a diagnostic line and is not the ADR 39 preview", name)
		}
	}
	if !sawAll || !sawADR39 {
		t.Errorf("inputs must exercise both outcomes (all kept: %v, ADR 39 fallback: %v)", sawAll, sawADR39)
	}
}
