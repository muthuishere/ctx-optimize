// Package compress is ctx-optimize's deterministic, recoverable text
// compression for large tool outputs (ADR 2026-11-26-recoverable-compression).
//
// No model, no summary, no parser per command: an output over a threshold is
// saved byte-for-byte as a local artifact and replaced by a preview of verbatim
// lines (first three, middle three, last three, plus diagnostic lines) with
// their ORIGINAL line numbers, "..." between omitted regions, the artifact
// path and the read-lines command that returns any exact range. Anything that
// goes wrong leaves the output unchanged.
package compress

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Defaults for a machine with no configuration.
const (
	DefaultLines     = 25   // outputs of at most this many lines pass through
	DefaultBytes     = 8192 // ...unless they are longer than this (long lines)
	DefaultLineBytes = 400  // a preview line longer than this is clipped
	DefaultKeepDays  = 7    // artifacts older than this are removed on write
	maxDiagnostics   = 40   // beyond this only the first/last half are kept
)

// Options tunes compression. The zero value means the defaults.
type Options struct {
	Lines     int
	Bytes     int
	LineBytes int
	Off       Off // smart-preview opt-outs (ADR 51); zero = all on
}

func (o Options) norm() Options {
	if o.Lines <= 0 {
		o.Lines = DefaultLines
	}
	if o.Bytes <= 0 {
		o.Bytes = DefaultBytes
	}
	if o.LineBytes <= 0 {
		o.LineBytes = DefaultLineBytes
	}
	return o
}

// diagnostic lines: failures, warnings, exceptions and the success/failure
// verdicts a build or test run prints. Matching is on whole words so "terror"
// or "errorless" do not count.
var diagRE = regexp.MustCompile(`(?i)\b(error|errors|err|fatal|panic|panicked|exception|traceback|failed|failure|failures|fail|warn|warning|warnings|denied|refused|timeout|timed out|segfault|aborted|assertion|passed|succeeded|successful|success)\b`)

// Lines splits text into lines without losing the distinction between a
// trailing newline and none: "a\nb\n" is two lines, "a\nb" is two lines.
func Lines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}

// Eligible reports whether text is large enough to compress.
func Eligible(text string, o Options) bool {
	o = o.norm()
	if len(text) > o.Bytes {
		return true
	}
	return len(Lines(text)) > o.Lines
}

// Select returns the 0-based indexes of the lines kept in the preview,
// ascending and deduplicated: first three, middle three, last three, and the
// diagnostic lines.
func Select(lines []string) []int {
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
	if len(diag) > maxDiagnostics { // keep the first and last halves: the cause and the verdict
		h := maxDiagnostics / 2
		diag = append(append([]int{}, diag[:h]...), diag[len(diag)-h:]...)
	}
	for _, i := range diag {
		add(i)
	}
	out := make([]int, 0, len(keep))
	for i := range keep {
		out = append(out, i)
	}
	sort.Ints(out)
	return out
}

// Preview renders the selected lines as "N | text" with original 1-based line
// numbers and "..." where lines were omitted. A line longer than o.LineBytes
// is clipped (at a rune boundary) and marked with an ellipsis; the exact line
// is always recoverable through the artifact.
func Preview(lines []string, o Options) (preview string, firstGap [2]int) {
	o = o.norm()
	sel := Select(lines)
	var b strings.Builder
	prev := -1
	for _, i := range sel {
		if i != prev+1 {
			b.WriteString("...\n")
			if firstGap == [2]int{} {
				firstGap = [2]int{prev + 2, i} // 1-based inclusive range of the omitted lines
			}
		}
		fmt.Fprintf(&b, "%d | %s\n", i+1, clip(lines[i], o.LineBytes))
		prev = i
	}
	if prev != len(lines)-1 {
		b.WriteString("...\n")
		if firstGap == [2]int{} {
			firstGap = [2]int{prev + 2, len(lines)}
		}
	}
	return b.String(), firstGap
}

func clip(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !isRuneStart(s[cut]) { // never split a UTF-8 sequence
		cut--
	}
	return s[:cut] + "…"
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }

// Range returns lines from..to (1-based, inclusive) of text as "N | text",
// the exact bytes of each line, clamped to the text. It never compresses.
func Range(text string, from, to int) (string, error) {
	lines := Lines(text)
	if from < 1 {
		from = 1
	}
	if to < from {
		return "", fmt.Errorf("--to (%d) must be >= --from (%d)", to, from)
	}
	if from > len(lines) {
		return "", fmt.Errorf("--from %d is past the last line (%d)", from, len(lines))
	}
	if to > len(lines) {
		to = len(lines)
	}
	var b strings.Builder
	for i := from; i <= to; i++ {
		fmt.Fprintf(&b, "%d | %s\n", i, lines[i-1])
	}
	return b.String(), nil
}
