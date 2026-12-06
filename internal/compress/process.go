package compress

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Input is one tool result to consider.
type Input struct {
	Command  string // the command or tool invocation that produced Text, if known
	Text     string // the exact output
	ExitCode *int   // the command's real exit status, if known
	Note     string // one line the preview carries in its head, after the pointer and exit status (e.g. a host's copy may be partial)
	// HeadBytes > 0: the host will show the model only about this many bytes
	// of the answer (Claude Code re-saves a Bash result whose original passed
	// its 30,000-char limit and shows the first ~2 KB). A line preview then
	// shrinks its line budget until the whole answer fits (ADR 2026-11-28-hint-first).
	HeadBytes int
	// ReadCmd, when set, spells the recovery command in the preview's pointer in place of the
	// default "ctx-optimize read-lines <path> --from N --to M" (a host whose shell cannot reach the
	// store's directory names a command that works from where it can).
	ReadCmd func(path string, from, to int) string
}

func (in Input) readCmd(path string, from, to int) string {
	if in.ReadCmd != nil {
		return in.ReadCmd(path, from, to)
	}
	return fmt.Sprintf("ctx-optimize read-lines %s --from %d --to %d", path, from, to)
}

// ClaudeSpillHead is the budget for a Claude Bash result the host spilled:
// measured 2026-11-28 (Claude Code 2.1.332), the model sees at most ~1,980
// bytes cut at a line end; 1,800 leaves room for a long artifact path.
const ClaudeSpillHead = 1800

// BypassCommand reports whether a command is ctx-optimize's own (including
// `code run`, queries and `read-lines`): its output is never compressed, no
// matter how large. It looks at every simple command in a pipeline or list,
// not just the first word, so `cd repo && ctx-optimize query x | head` counts.
func BypassCommand(cmd string) bool {
	return ctxCmdRE.MatchString(cmd)
}

// A command word (start, or after ; & | ( ` or $( ) that is ctx-optimize or
// its short alias ctxo (ADR 2026-11-27-ctxo-alias; never via npx — no npm
// package named ctxo is ours),
// optionally path-qualified or run through npx/env wrappers.
var ctxCmdRE = regexp.MustCompile("(?:^|[;&|\n(`]|\\$\\()\\s*(?:[A-Za-z_][A-Za-z0-9_]*=\\S*\\s+)*(?:(?:env|command|exec|sudo|time)\\s+)*(?:(?:npx\\s+(?:-y\\s+|--yes\\s+)?(?:@[\\w.-]+/)?|\\S*[/\\\\])?ctx-optimize|(?:\\S*[/\\\\])?ctxo)(?:\\.exe|\\.cmd)?(?:\\s|$|[;&|)])")

// Outcome is one compression decision: what the model gets, and why.
type Outcome struct {
	Out      string // the text to hand the model
	Changed  bool   // true when Out replaces the original
	Artifact string // the saved artifact path, when Changed
	Reason   string // compressed | empty | bypass-ctx-optimize | artifact-read | already-compressed | binary | below-threshold | no-saving | save-failed
}

// Process returns the text to hand the model: the original, unchanged, unless
// compression applies and succeeds. changed reports whether it was replaced.
// artifact is the saved path when it was. It never fails: any error leaves the
// original.
func Process(storeRoot string, in Input, o Options, keepDays int) (out string, changed bool, artifact string) {
	d := Decide(storeRoot, in, o, keepDays)
	return d.Out, d.Changed, d.Artifact
}

// Decide is Process with the reason for the outcome (numbers for session stats).
func Decide(storeRoot string, in Input, o Options, keepDays int) Outcome {
	pass := func(reason string) Outcome { return Outcome{Out: in.Text, Reason: reason} }
	switch {
	case in.Text == "":
		return pass("empty")
	case BypassCommand(in.Command):
		return pass("bypass-ctx-optimize")
	case readsArtifact(storeRoot, in.Command):
		return pass("artifact-read")
	case alreadyCompressed(storeRoot, in.Text):
		return pass("already-compressed")
	case !isText(in.Text):
		return pass("binary")
	case !Eligible(in.Text, o):
		return pass("below-threshold")
	}
	o = o.norm()
	if int64(len(in.Text)) > int64(o.MaxStoreMB)<<20 { // one result larger than the whole cap is never stored
		return pass("over-cap")
	}
	path := PathFor(storeRoot, in.Text) // known before writing: size the answer first
	// A whole JSON document on one line: outline + pretty sidecar (ADR 54 s5).
	if doc, ok := jsonCandidate(in.Text); ok {
		if outline, pretty, ok := jsonPreview(doc, o.LineBytes); ok {
			pp := PrettyPathFor(storeRoot, in.Text)
			out := jsonAnswer(outline, in, path, pp, strings.Count(pretty, "\n"))
			if len(out) < len(in.Text) && int64(len(in.Text)+len(pretty)) <= int64(o.MaxStoreMB)<<20 {
				if _, err := SaveSidecar(storeRoot, in.Text, pretty, keepDays, o.MaxStoreMB); err != nil {
					return pass("save-failed")
				}
				return Outcome{Out: out, Changed: true, Artifact: filepath.ToSlash(path), Reason: "compressed"}
			}
		}
	}
	// A whole pretty-printed JSON value: the same outline, each entry at its
	// line in the original (no sidecar needed: the original is line-addressable).
	if doc, lead, ok := jsonWhole(in.Text); ok {
		lineOf := lineIndex(in.Text)
		outline := jsonOutline(doc, o.LineBytes, func(off int) int { return lineOf(lead + off) })
		if out := previewAnswer(outline, in, path, 1, min(o.MaxLines, len(Lines(in.Text)))); len(out) < len(in.Text) {
			return saved(storeRoot, in, path, out, keepDays, o)
		}
	}
	lines := Lines(in.Text)
	// NDJSON: key union, both ends, every error-ish record with its line.
	if preview, firstErr, ok := ndjsonPreview(lines, o.LineBytes, o.MaxLines); ok {
		from := 1
		if firstErr > 0 {
			from = firstErr
		}
		if out := previewAnswer(preview, in, path, from, min(from+o.MaxLines-1, len(lines))); len(out) < len(in.Text) {
			return saved(storeRoot, in, path, out, keepDays, o)
		}
	}
	out, ok := bestPreview(lines, in, o, path)
	if !ok { // no saving: do not pretend, and do not write an artifact for it
		return pass("no-saving")
	}
	if _, err := SaveSidecar(storeRoot, in.Text, "", keepDays, o.MaxStoreMB); err != nil {
		return pass("save-failed")
	}
	return Outcome{Out: out, Changed: true, Artifact: filepath.ToSlash(path), Reason: "compressed"}
}

// saved writes the original and returns the compressed outcome.
func saved(storeRoot string, in Input, path, out string, keepDays int, o Options) Outcome {
	if _, err := SaveSidecar(storeRoot, in.Text, "", keepDays, o.MaxStoreMB); err != nil {
		return Outcome{Out: in.Text, Reason: "save-failed"}
	}
	return Outcome{Out: out, Changed: true, Artifact: filepath.ToSlash(path), Reason: "compressed"}
}

// previewAnswer closes a structured preview (multi-line JSON, NDJSON) whose
// line numbers are the original's: where it lives and how to read a range.
func previewAnswer(preview string, in Input, path string, from, to int) string {
	// The pointer goes FIRST: Claude Code persists a tool result whose original
	// was huge and shows the model only the first ~2 KB of what the hook
	// returned (seen live, 2026-11-28), so a trailing pointer can be cut off.
	var b strings.Builder
	writePointer(&b, in, path, from, to)
	b.WriteString(preview)
	return b.String()
}

// writePointer writes the head every line preview starts with (ADR
// 2026-11-28-hint-first): where the original lives, the read-lines command,
// then the exit status and the host note, all before any numbered line.
func writePointer(b *strings.Builder, in Input, path string, from, to int) {
	fmt.Fprintf(b, "Original: %s\n", path)
	fmt.Fprintf(b, "Read specific lines: %s\n", in.readCmd(path, from, to))
	if in.ExitCode != nil {
		fmt.Fprintf(b, "exit status: %d\n", *in.ExitCode)
	}
	if in.Note != "" {
		b.WriteString(in.Note + "\n")
	}
}

// jsonAnswer is the JSON-aware replacement: outline, then where the exact
// bytes (Original) and the line-addressable pretty copy live.
func jsonAnswer(outline string, in Input, path, pretty string, prettyLines int) string {
	var b strings.Builder // pointer first (ADR 2026-11-28-hint-first)
	fmt.Fprintf(&b, "Original (exact bytes, one line): %s\n", path)
	fmt.Fprintf(&b, "Pretty copy (%d lines, one value per line, same key order): %s\n", prettyLines, pretty)
	fmt.Fprintf(&b, "Read specific lines: %s\n", in.readCmd(pretty, 1, 100))
	if in.ExitCode != nil {
		fmt.Fprintf(&b, "exit status: %d\n", *in.ExitCode)
	}
	if in.Note != "" {
		b.WriteString(in.Note + "\n")
	}
	b.WriteString(outline)
	return b.String()
}

// bestPreview builds the budgeted preview (ADR 53) for the detected shape,
// with and without run collapsing, and returns the smaller one when it is
// smaller than the input.
func bestPreview(lines []string, in Input, o Options, path string) (string, bool) {
	o = o.norm()
	build := func(preview string, gap [2]int) string {
		if gap == [2]int{} { // nothing omitted (e.g. one clipped long line): still point at the exact text
			gap = [2]int{1, len(lines)}
		}
		var b strings.Builder
		writePointer(&b, in, path, gap[0], gap[1])
		b.WriteString(preview)
		return b.String()
	}
	// Classify every line once; both renderings share it and the run spans.
	s := newScan(lines)
	keep, notes := s.budgetKeep(s.classify(o.Off), o.MaxLines, !o.Off.Collapse)
	var start, end []int // nil spans = no collapsing
	var cands []string
	if !o.Off.Collapse {
		start, end = runSpans(lines, true)
		pc, gc := render(lines, keep, start, end, o, notes)
		// a collapsed run prints its first and last line: it may only be a
		// candidate while the preview stays within the line budget (ADR 53)
		if contentLines(pc) <= o.MaxLines {
			cands = append(cands, build(pc, gc))
		}
	}
	pp, gp := render(lines, keep, nil, nil, o, notes)
	cands = append(cands, build(pp, gp))
	if in.HeadBytes > 0 && o.MaxLines > 3 && shortest(cands) > in.HeadBytes {
		// The host shows only the head: fewer lines (errors keep priority in
		// budgetKeep) and shorter clips until the whole answer is visible.
		t := o
		t.MaxLines = max(3, o.MaxLines/2)
		t.LineBytes = min(o.LineBytes, 160)
		return bestPreview(lines, in, t, path)
	}
	best := ""
	for _, c := range cands {
		if len(c) < len(in.Text) && (best == "" || len(c) < len(best)) {
			best = c
		}
	}
	return best, best != ""
}

func shortest(cs []string) int {
	n := -1
	for _, c := range cs {
		if n < 0 || len(c) < n {
			n = len(c)
		}
	}
	return n
}

// contentLines counts the preview lines that show original text ("N | …").
func contentLines(preview string) int {
	n := 0
	for len(preview) > 0 {
		if c := preview[0]; c >= '0' && c <= '9' {
			n++
		}
		i := strings.IndexByte(preview, '\n')
		if i < 0 {
			break
		}
		preview = preview[i+1:]
	}
	return n
}

// isText is false for binary output (a NUL byte, or not valid UTF-8): line
// previews of it are meaningless and clipping could cut a sequence.
func isText(s string) bool {
	return !strings.ContainsRune(s, 0) && utf8.ValidString(s)
}

// alreadyCompressed stops recursion: a result that already names one of our
// artifacts (a preview, or a read-lines answer pasted back) is left alone.
func alreadyCompressed(storeRoot, text string) bool {
	return strings.Contains(text, "ctx-optimize read-lines ") && strings.Contains(text, Dir(storeRoot))
}

// readsArtifact: a command that names an artifact path is an intentional
// recovery read (cat, sed -n, less ...) and is never compressed again.
func readsArtifact(storeRoot, cmd string) bool {
	return cmd != "" && strings.Contains(cmd, Dir(storeRoot)+string(filepath.Separator))
}
