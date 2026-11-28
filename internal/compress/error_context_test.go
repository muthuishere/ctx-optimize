package compress

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// ADR 53 fixtures and assertions.

var hintRE = regexp.MustCompile(`^Read specific lines: ctx-optimize read-lines (\S+) --from (\d+) --to (\d+)$`)

// check runs one fixture through Process with a real artifact and asserts the
// acceptance rules every ADR 53 fixture shares: each "N | text" is line N of
// the saved artifact (read through the read-lines code path), every "..." gap
// is exactly the omitted lines, and the hint names the first gap.
func check(t *testing.T, name, text string, o Options) (out string, shown map[int]bool) {
	t.Helper()
	root := t.TempDir()
	out, changed, artifact := Process(root, Input{Text: text}, o, 7)
	if !changed {
		t.Fatalf("%s: not compressed", name)
	}
	if len(out) >= len(text) {
		t.Errorf("%s: preview %d bytes is not smaller than the input %d", name, len(out), len(text))
	}
	if again, _, _ := Process(t.TempDir(), Input{Text: text}, o, 7); strings.ReplaceAll(again, "\n", "") == "" {
		t.Fatalf("%s: empty", name)
	}
	saved, err := Open(root, artifact)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	lines := Lines(saved)
	readLine := func(from, to int) []string {
		r, err := Range(saved, from, to)
		if err != nil {
			t.Fatalf("%s: read-lines %d-%d: %v", name, from, to, err)
		}
		return strings.Split(strings.TrimSuffix(r, "\n"), "\n")
	}
	max := o.norm().MaxLines
	shown = map[int]bool{}
	last, pending, marker := 0, false, false
	var firstGap [2]int
	gap := func(from, to int) {
		if to < from {
			t.Errorf("%s: empty gap %d-%d", name, from, to)
			return
		}
		if firstGap == [2]int{} {
			firstGap = [2]int{from, to}
		}
		got := readLine(from, to)
		if len(got) != to-from+1 {
			t.Errorf("%s: gap %d-%d read back %d lines", name, from, to, len(got))
		}
		for i, g := range got {
			k := from + i
			if g != fmt.Sprintf("%d | %s", k, lines[k-1]) {
				t.Errorf("%s: read-lines line %d differs from the artifact", name, k)
			}
			if shown[k] {
				t.Errorf("%s: line %d is in a gap but also shown", name, k)
			}
		}
	}
	var body []string
	all := strings.Split(out, "\n")
	for len(all) > 0 && (strings.HasPrefix(all[0], "Original: ") || strings.HasPrefix(all[0], "Read specific lines: ") || strings.HasPrefix(all[0], "exit status")) {
		all = all[1:] // the pointer head (ADR 2026-11-28-hint-first)
	}
	for _, l := range all {
		if l == "" {
			break
		}
		body = append(body, l)
	}
	for _, l := range body {
		switch {
		case l == "...":
			pending = true
		case markerRE.MatchString(l):
			marker = true
		default:
			m := shownRE.FindStringSubmatch(l)
			if m == nil {
				t.Fatalf("%s: unexpected preview line %q", name, l)
			}
			n, _ := strconv.Atoi(m[1])
			if got := readLine(n, n)[0]; got != l && !strings.HasSuffix(l, "…") {
				t.Errorf("%s: preview %q differs from artifact %q", name, l, got)
			}
			if pending {
				shown[n] = true
				gap(last+1, n-1)
			} else if n != last+1 && !marker {
				t.Errorf("%s: lines %d-%d vanished without a gap", name, last+1, n-1)
			}
			shown[n], last, pending, marker = true, n, false, false
		}
	}
	if pending {
		gap(last+1, len(lines))
	} else if last != len(lines) && !marker {
		t.Errorf("%s: tail %d-%d vanished without a gap", name, last+1, len(lines))
	}
	if len(shown) > max {
		t.Errorf("%s: %d lines shown, budget %d", name, len(shown), max)
	}
	for _, l := range strings.Split(out, "\n") {
		if m := hintRE.FindStringSubmatch(l); m != nil {
			a, _ := strconv.Atoi(m[2])
			b, _ := strconv.Atoi(m[3])
			if firstGap != [2]int{} && [2]int{a, b} != firstGap {
				t.Errorf("%s: hint %d-%d, first gap %v", name, a, b, firstGap)
			}
		}
	}
	// deterministic
	again, _, _ := Process(t.TempDir(), Input{Text: text}, o, 7)
	if strings.ReplaceAll(again, Dir(t.TempDir()), "") == "" || strip(again) != strip(out) {
		t.Errorf("%s: not deterministic", name)
	}
	return out, shown
}

var pathRE = regexp.MustCompile(`Original: \S+|read-lines \S+`)

func strip(s string) string { return pathRE.ReplaceAllString(s, "") }

func noise(n int, prefix string) []string {
	var ls []string
	for i := 0; i < n; i++ {
		ls = append(ls, fmt.Sprintf("%s %d %s", prefix, i, strings.Repeat(string(rune('a'+i%26)), 1+i%7)))
	}
	return ls
}

func join(parts ...[]string) string {
	var all []string
	for _, p := range parts {
		all = append(all, p...)
	}
	return strings.Join(all, "\n") + "\n"
}

// wantAround asserts the error line k (1-based) has 3 before and 4 after shown.
func wantAround(t *testing.T, name string, shown map[int]bool, k, before, after int) {
	t.Helper()
	for j := k - before; j <= k+after; j++ {
		if !shown[j] {
			t.Errorf("%s: line %d (error at %d, %d before/%d after) missing", name, j, k, before, after)
		}
	}
}

func TestGoPanicKeepsGoroutineTrace(t *testing.T) {
	trace := []string{"panic: runtime error: index out of range [5] with length 3", "", "goroutine 1 [running]:"}
	for i := 0; i < 6; i++ {
		trace = append(trace, fmt.Sprintf("main.f%d(...)", i), fmt.Sprintf("\t/src/app/f%d.go:%d +0x1d", i, 10+i))
	}
	trace = append(trace, "exit status 2")
	text := join(noise(200, "log"), trace, noise(5, "after"))
	_, shown := check(t, "gopanic", text, Options{})
	k := 201
	wantAround(t, "gopanic", shown, k, 3, 4)
	for j := k; j <= k+15; j++ { // the whole trace
		if !shown[j] {
			t.Errorf("gopanic: trace line %d missing", j)
		}
	}
}

func TestPythonTracebackKept(t *testing.T) {
	tb := []string{"Traceback (most recent call last):"}
	for i := 0; i < 5; i++ {
		tb = append(tb, fmt.Sprintf("  File \"/app/m%d.py\", line %d, in fn%d", i, 10+i, i), "    do_thing()")
	}
	tb = append(tb, "ValueError: bad input")
	text := join(noise(150, "info"), tb, noise(40, "tail"))
	_, shown := check(t, "pytb", text, Options{})
	wantAround(t, "pytb", shown, 151, 3, 4)
	for j := 151; j <= 151+len(tb)-1; j++ {
		if !shown[j] {
			t.Errorf("pytb: traceback line %d missing", j)
		}
	}
}

func TestJavaCausedByChainKept(t *testing.T) {
	jc := []string{"Exception in thread \"main\" java.lang.IllegalStateException: boot failed"}
	for i := 0; i < 4; i++ {
		jc = append(jc, fmt.Sprintf("\tat com.app.Svc%d.run(Svc%d.java:%d)", i, i, 20+i))
	}
	jc = append(jc, "Caused by: java.io.IOException: disk gone")
	for i := 0; i < 3; i++ {
		jc = append(jc, fmt.Sprintf("\tat com.app.Io%d.read(Io.java:%d)", i, 7+i))
	}
	jc = append(jc, "\t... 5 more")
	text := join(noise(120, "start"), jc, noise(60, "end"))
	_, shown := check(t, "java", text, Options{})
	for j := 121; j < 121+len(jc); j++ {
		if !shown[j] {
			t.Errorf("java: chain line %d missing", j)
		}
	}
}

func TestErrorSurvives200Warnings(t *testing.T) {
	var ls []string
	for i := 0; i < 200; i++ {
		ls = append(ls, fmt.Sprintf("src/f%d.c:%d:5: warning: unused variable 'v%d'", i%40, i+3, i), "    int v;")
		if i == 120 {
			ls = append(ls, "src/main.c:9:1: error: expected ';' before '}' token", "    }", "    ^", "1 error generated.")
		}
	}
	text := strings.Join(ls, "\n") + "\n"
	_, shown := check(t, "200warn", text, Options{})
	k := 0
	for i, l := range ls {
		if strings.Contains(l, "error: expected") {
			k = i + 1
		}
	}
	wantAround(t, "200warn", shown, k, 3, 3)
	if !shown[k+3] {
		t.Error("the line after the error missing")
	}
}

func TestIdenticalWarningsCollapse(t *testing.T) {
	var ls []string
	for i := 0; i < 200; i++ {
		ls = append(ls, "npm WARN deprecated left-pad@1.0.0", fmt.Sprintf("  progress step %d", i))
	}
	ls = append(ls, "ERROR: build failed")
	text := strings.Join(ls, "\n") + "\n"
	out, _ := check(t, "samewarn", text, Options{})
	if !strings.Contains(out, "x200 identical, lines 1-399") {
		t.Errorf("identical warnings not collapsed:\n%s", out)
	}
}

func TestWarningFormsAreDetected(t *testing.T) {
	forms := []string{
		"warn: slow disk", "warning: unused import", "3 warnings generated.", "WARN retrying in 5s", "[WARN] pool low",
		"W/ActivityManager( 1234): slow operation", "ts=1 level=warn msg=slow", "severity: warning", "x.py:3: DeprecationWarning: old api",
		"/lib/a.py:9: UserWarning: careful", "this call is deprecated", "npm WARN deprecated left-pad@1.0.0",
		"warning[E0425]: unused variable: `x`", "src/a.c:12:3: warning: unused variable 'y'", "Warning: Each child needs a key", "WARNING:root:disk",
	}
	for _, f := range forms {
		if got := diagFlags(f); got&fWarn == 0 {
			t.Errorf("not a warning: %q (flags %b)", f, got)
		}
	}
	for _, f := range []string{"forward the packets", "warned nobody", "awareness grows", "step 12", "W/o a doubt"} {
		if got := diagFlags(f); got&(fWarn|fErr) != 0 {
			t.Errorf("false positive: %q (flags %b)", f, got)
		}
	}
	// end to end: every form's line and the one after survive in a long log
	var ls []string
	at := map[int]string{}
	for i, f := range forms {
		ls = append(ls, noise(12, fmt.Sprintf("tick%d", i))...)
		at[len(ls)+1] = f
		ls = append(ls, f, fmt.Sprintf("detail for form %d", i))
	}
	text := strings.Join(ls, "\n") + "\n"
	_, shown := check(t, "warnforms", text, Options{})
	for k, f := range at {
		if !shown[k] || !shown[k+1] {
			t.Errorf("warning %q at %d (or its next line) missing", f, k)
		}
	}
}

func TestPytestFailingBudget(t *testing.T) {
	text := loadFixture(t, "pytest-failing.txt")
	out, shown := check(t, "pytest", text, Options{})
	if len(shown) > 100 || len(shown) < 20 {
		t.Errorf("pytest shows %d lines", len(shown))
	}
	_ = out
}

func TestOverBudgetKeepsWholeBlocksFirstAndLast(t *testing.T) {
	var ls []string
	var errAt []int
	for i := 0; i < 150; i++ {
		ls = append(ls, fmt.Sprintf("work unit %d begins", i), fmt.Sprintf("work unit %d ctx", i), fmt.Sprintf("work unit %d more", i), fmt.Sprintf("work unit %d cause", i))
		errAt = append(errAt, len(ls)+1)
		ls = append(ls, fmt.Sprintf("error: task %d failed", i), fmt.Sprintf("  detail %d a", i), fmt.Sprintf("  detail %d b", i))
		ls = append(ls, "ok", "ok2", "ok3")
	}
	ls = append(ls, "Done.")
	text := strings.Join(ls, "\n") + "\n"
	_, shown := check(t, "overbudget", text, Options{})
	wantAround(t, "overbudget", shown, errAt[0], 3, 4)
	wantAround(t, "overbudget", shown, errAt[len(errAt)-1], 3, 4)
	// a block is whole or absent
	for _, k := range errAt {
		c := 0
		for j := k - 3; j <= k+4; j++ {
			if shown[j] {
				c++
			}
		}
		if c != 0 && c != 8 && k-3 > 3 && k+4 < len(ls)-3 {
			t.Errorf("block at %d split: %d of 8 lines", k, c)
		}
	}
}

func TestMaxLinesOption(t *testing.T) {
	var ls []string
	for i := 0; i < 80; i++ {
		ls = append(ls, fmt.Sprintf("job %d error: boom %c", i, 'a'+i%26), fmt.Sprintf("job %d ctx", i), fmt.Sprintf("job %d x", i))
	}
	text := strings.Join(ls, "\n") + "\n"
	_, shown := check(t, "max30", text, Options{MaxLines: 30})
	if len(shown) > 30 || len(shown) < 20 {
		t.Errorf("shown %d lines with a 30-line budget", len(shown))
	}
}

func TestRareLineSurvivesRepetition(t *testing.T) {
	var ls []string
	for i := 0; i < 500; i++ {
		ls = append(ls, fmt.Sprintf("connected ok %d", i%3))
		if i == 200 {
			ls = append(ls, "cache shard 7 rebuilt from snapshot")
		}
	}
	text := strings.Join(ls, "\n") + "\n"
	_, shown := check(t, "rare", text, Options{})
	if !shown[202] {
		t.Error("the one odd line was not kept")
	}
	// the exact form of the owner's fixture: 500 identical lines
	var same []string
	for i := 0; i < 500; i++ {
		same = append(same, "connected ok")
		if i == 200 {
			same = append(same, "cache shard 7 rebuilt from snapshot")
		}
	}
	_, shown = check(t, "rare-identical", strings.Join(same, "\n")+"\n", Options{})
	if !shown[202] {
		t.Error("the odd line was not kept among identical lines")
	}
}

func TestRareLinesCountNormalizedDuplicatesOnce(t *testing.T) {
	var ls []string
	for i := 0; i < 300; i++ {
		ls = append(ls, fmt.Sprintf("2026-11-27T10:%02d:%02dZ req %08x took %dms", i%60, i%60, i*7919, i))
	}
	ls[150] = "2026-11-27T10:02:30Z disk quota exceeded for tenant"
	text := strings.Join(ls, "\n") + "\n"
	_, shown := check(t, "norm", text, Options{})
	if !shown[151] {
		t.Error("the rare line was not kept")
	}
	if len(shown) > 20 {
		t.Errorf("numbers made lines unique: %d lines shown", len(shown))
	}
}

// Each distinct line repeated three times: collapsing prints first+last of
// every run, which must never push the preview past the budget (review finding).
func TestCollapsedRunsStayWithinBudget(t *testing.T) {
	var ls []string
	for i := 0; i < 400; i++ {
		l := fmt.Sprintf("alpha%s %s beta%s", strings.Repeat("x", i%11), strings.Repeat("y", i%13), strings.Repeat("z", i%17))
		l = fmt.Sprintf("%s %d", l, i*i%997) + strings.Repeat("q", i%5)
		ls = append(ls, l, l, l)
	}
	text := strings.Join(ls, "\n") + "\n"
	out, _ := check(t, "runs", text, Options{})
	if n := contentLines(out); n > DefaultMaxLines {
		t.Errorf("%d content lines, ceiling %d", n, DefaultMaxLines)
	}
}

func TestWarningNoteCoversItsRunWithoutBogusGap(t *testing.T) {
	ls := noise(30, "pre")
	for i := 0; i < 50; i++ {
		ls = append(ls, "warning: dup")
	}
	text := strings.Join(ls, "\n") + "\n"
	out, _ := check(t, "warnrun", text, Options{})
	if !strings.Contains(out, "x50 identical, lines 31-80") {
		t.Errorf("missing note:\n%s", out)
	}
	if strings.HasSuffix(strings.TrimSuffix(out, "\n"), "\n...") && strings.Contains(out, "80 | warning: dup") {
		t.Errorf("bogus trailing gap after the note:\n%s", out)
	}
}

func TestDuplicateWarningThatIsAlsoAVerdictIsStillAVerdict(t *testing.T) {
	if f := diagFlags("warning: all tests passed"); f&fWarn == 0 || f&fSummary == 0 {
		t.Fatalf("flags %b", f)
	}
}
