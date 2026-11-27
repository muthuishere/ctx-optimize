package compress

import (
	"math"
	"regexp"
	"strings"
)

// ADR 53: the preview is filled to a line budget, never capped by diagnostic
// count. Fill order: start/middle/end, error blocks, warning blocks, verdict
// lines. A block is never split: it goes in whole or not at all.

const (
	DefaultMaxLines = 100 // preview budget in lines (config compress.max_lines)
	minMaxLines     = 12  // below this the always-kept lines alone would not fit
	errBefore       = 3   // lines kept before an error
	errAfter        = 4   // lines kept after an error
	maxBlock        = 20  // one error block, trace included, is at most this long
	warnAfter       = 1   // lines kept after a warning
)

var (
	warnLogRE = regexp.MustCompile(`(^|[\s(\[])W/[\w.$-]+\s*[(:]`)                                                                 // android logcat: W/Tag(pid): ...
	traceRE   = regexp.MustCompile(`^(\s+\S|at |File "|goroutine |created by |Caused by|Traceback|\.\.\. \d+ more|\S+\([^)]*\)$)`) // indented, at, Python File, goroutine and Go frames, Java "more"
)

func isWordByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

// diagFlags classifies one line as an error, a warning (an error word wins)
// and/or a verdict, on whole case-insensitive words. A single pass over the
// bytes, no regexp: this runs on every line of a million-line output.
//
//	error:   error(s) err fatal panic panicked exception traceback failed failure(s) fail
//	         denied refused timeout "timed out" segfault aborted assertion, and
//	         Capitalised *Exception / *Error classes (NullPointerException, ValueError)
//	warning: warn(s) warning(s) deprecated deprecation, any *Warning word
//	         (DeprecationWarning, UserWarning), and logcat "W/Tag("
//	verdict: passed succeeded successful success summary
func diagFlags(l string) uint8 {
	var f uint8
	var buf [16]byte
	timedEnd := -1 // end offset of a preceding word "timed"
	for i := 0; i < len(l); {
		if !isWordByte(l[i]) {
			i++
			continue
		}
		j := i
		for j < len(l) && isWordByte(l[j]) {
			j++
		}
		w := l[i:j]
		if len(w) <= len(buf) {
			b := buf[:len(w)]
			for k := 0; k < len(w); k++ {
				c := w[k]
				if c >= 'A' && c <= 'Z' {
					c += 'a' - 'A'
				}
				b[k] = c
			}
			switch string(b) {
			case "error", "errors", "err", "fatal", "panic", "panicked", "exception", "traceback",
				"failed", "failure", "failures", "fail", "denied", "refused", "timeout", "segfault",
				"aborted", "assertion":
				f |= fErr
			case "out":
				if timedEnd == i-1 && l[i-1] == ' ' {
					f |= fErr
				}
			case "warn", "warns", "warning", "warnings", "deprecated", "deprecation":
				f |= fWarn
			case "passed", "succeeded", "successful", "success", "summary":
				f |= fSummary
			case "timed":
				timedEnd = j // "timed out" is two words separated by one space
			}
		}
		if len(w) > 7 && strings.EqualFold(w[len(w)-7:], "warning") {
			f |= fWarn
		}
		if w[0] >= 'A' && w[0] <= 'Z' && (strings.HasSuffix(w, "Exception") && len(w) > 9 || strings.HasSuffix(w, "Error") && len(w) > 5) {
			f |= fErr
		}
		i = j
	}
	if f&fErr != 0 {
		f &^= fWarn
	} else if f&fWarn == 0 && strings.Contains(l, "W/") && warnLogRE.MatchString(l) {
		f |= fWarn
	}
	return f
}

// Select returns the 0-based indexes kept by the generic preview under the
// default budget, ascending: first three, middle three, last three, error
// blocks, warning blocks and verdict lines until 100 lines are spent.
func Select(lines []string) []int {
	keep, _ := newScan(lines).budgetKeep(ShapeGeneric, DefaultMaxLines, true)
	return keep
}

// budgetKeep returns the kept indexes (ascending) and, for warnings that repeat,
// the "xN identical" note to print under their first occurrence.
func (s *scan) budgetKeep(shape Shape, max int, dedupe bool) ([]int, map[int]string) {
	lines := s.lines
	n := len(lines)
	if max < minMaxLines {
		max = minMaxLines
	}
	if shape == ShapeTestRun {
		s.withSummary()
	}
	keep := make([]bool, n)
	count := 0
	add := func(i int) {
		if i >= 0 && i < n && !keep[i] {
			keep[i] = true
			count++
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

	var errs, warns, verdicts []int
	first := map[string]int{} // warning text -> index in warns
	var wCount, wLast []int
	var notes map[int]string
	for i, f := range s.flags {
		if f&fErr != 0 || (shape == ShapeTestRun && f&fFail != 0) {
			errs = append(errs, i)
		} else if f&fWarn != 0 {
			if dedupe {
				if k, ok := first[lines[i]]; ok {
					wCount[k]++
					wLast[k] = i
				} else {
					first[lines[i]] = len(warns)
					wCount = append(wCount, 1)
					wLast = append(wLast, i)
					warns = append(warns, i)
				}
			} else {
				warns = append(warns, i)
			}
		}
		if f&fSummary != 0 {
			verdicts = append(verdicts, i)
		}
	}
	for k, w := range warns {
		if dedupe && wCount[k] > 1 {
			if notes == nil {
				notes = map[int]string{}
			}
			notes[w] = fmtMarker(wCount[k], w+1, wLast[k]+1)
		}
	}

	// take adds [from,to] whole when its new lines fit the budget.
	take := func(from, to int) {
		if from < 0 {
			from = 0
		}
		if to >= n {
			to = n - 1
		}
		fresh := 0
		for i := from; i <= to; i++ {
			if !keep[i] {
				fresh++
			}
		}
		if fresh > 0 && count+fresh <= max {
			for i := from; i <= to; i++ {
				add(i)
			}
		}
	}
	errBlock := func(i int) {
		from, to := i-errBefore, i+errAfter
		if from < 0 {
			from = 0
		}
		if to >= n {
			to = n - 1
		}
		for to+1 < n && to-from+1 < maxBlock && traceRE.MatchString(lines[to+1]) {
			to++ // a stack trace continues the block, up to maxBlock lines
		}
		if to-from+1 > maxBlock {
			to = from + maxBlock - 1
		}
		take(from, to)
	}
	walk(len(errs), func(k int) bool { errBlock(errs[k]); return count < max })
	walk(len(warns), func(k int) bool { take(warns[k], warns[k]+warnAfter); return count < max })
	walk(len(verdicts), func(k int) bool { take(verdicts[k], verdicts[k]); return count < max })
	if count < max {
		fillRare(lines, keep, max-count, add)
	}
	return sortedKeys(keep), notes
}

// walk visits 0..m-1 in the budget order: the first, the last, then from the
// middle outward (cause and verdict first). It stops when visit returns false.
func walk(m int, visit func(k int) bool) {
	if m == 0 || !visit(0) {
		return
	}
	if m > 1 && !visit(m-1) {
		return
	}
	lo := (m - 1) / 2
	hi := lo + 1
	for lo >= 1 || hi <= m-2 {
		if lo >= 1 {
			if !visit(lo) {
				return
			}
			lo--
		}
		if hi <= m-2 {
			if !visit(hi) {
				return
			}
			hi++
		}
	}
}

// fillRare spends the leftover budget on the rarest lines of THIS output
// (ADR 53 decision 6): each distinct line is tokenized with numbers, hex,
// UUIDs and timestamps normalized, scored by the mean IDF of its tokens, and
// the top lines are added, ties to the lower line number. Identical lines
// count once. Pure arithmetic over the text: deterministic, no model.
func fillRare(lines []string, keep []bool, room int, add func(int)) {
	type entry struct {
		first int
		kept  bool
		toks  []int32
	}
	// One entry per distinct NORMALIZED line: lines that differ only by
	// numbers, ids or timestamps are the same line, shown once.
	seen := make(map[string]*entry, 64)
	ids := make(map[string]int32, 256)
	var df []int32
	var distinct []*entry
	var scratch []int32
	var kb []byte
	prev := ""
	var prevE *entry
	for i, l := range lines {
		if i > 0 && l == prev {
			if keep[i] {
				prevE.kept = true
			}
			continue
		}
		prev = l
		scratch = tokenIDs(l, ids, scratch[:0])
		kb = kb[:0]
		for _, t := range scratch {
			kb = append(kb, byte(t), byte(t>>8), byte(t>>16), byte(t>>24))
		}
		e, ok := seen[string(kb)]
		if ok {
			if keep[i] {
				e.kept = true
			}
			prevE = e
			continue
		}
		e = &entry{first: i, kept: keep[i]}
		seen[string(kb)] = e
		prevE = e
		// a line counts once per token
		for k, t := range scratch {
			dup := false
			for _, u := range scratch[:k] {
				if u == t {
					dup = true
					break
				}
			}
			if !dup {
				e.toks = append(e.toks, t)
			}
		}
		for _, t := range e.toks {
			for int(t) >= len(df) {
				df = append(df, 0)
			}
			df[t]++
		}
		distinct = append(distinct, e)
	}
	d := float64(len(distinct))
	idf := make([]float64, len(df))
	for t, f := range df {
		idf[t] = math.Log((d+1)/(float64(f)+1)) + 1
	}
	type pick struct {
		idx   int
		score float64
	}
	top := make([]pick, 0, room)
	for _, e := range distinct { // ascending first-occurrence order
		if e.kept || len(e.toks) == 0 {
			continue
		}
		var sum float64
		for _, t := range e.toks {
			sum += idf[t]
		}
		sc := sum / float64(len(e.toks))
		if len(top) == room && sc <= top[room-1].score {
			continue
		}
		at := len(top)
		for at > 0 && top[at-1].score < sc {
			at--
		}
		if len(top) < room {
			top = append(top, pick{})
		}
		copy(top[at+1:], top[at:len(top)-1])
		top[at] = pick{e.first, sc}
	}
	for _, p := range top {
		add(p.idx)
	}
}

// tokenIDs appends the token ids of l. Tokens are lowercase letter/digit runs;
// any run containing a digit is normalized so counters, ids, timestamps, hex
// and UUID parts do not make every line unique: digits become '#', and a long
// hex run becomes one "#h" token.
func tokenIDs(l string, ids map[string]int32, out []int32) []int32 {
	var buf [64]byte
	i := 0
	for i < len(l) {
		for i < len(l) && !isTokByte(l[i]) {
			i++
		}
		j := i
		for j < len(l) && isTokByte(l[j]) {
			j++
		}
		if j > i {
			w := l[i:j]
			b := buf[:0]
			digit, hex := false, len(w) >= 8
			for k := 0; k < len(w); k++ {
				ch := w[k]
				switch {
				case ch >= '0' && ch <= '9':
					digit = true
					if len(b) == 0 || b[len(b)-1] != '#' {
						b = append(b, '#')
					}
				default:
					if ch >= 'A' && ch <= 'Z' {
						ch += 'a' - 'A'
					}
					if ch > 'f' {
						hex = false
					}
					if len(b) < 48 {
						b = append(b, ch)
					}
				}
			}
			if digit && hex {
				b = append(b[:0], "#h"...)
			}
			t, ok := ids[string(b)]
			if !ok {
				t = int32(len(ids))
				ids[string(b)] = t
			}
			out = append(out, t)
		}
		i = j
	}
	return out
}

func isTokByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}
