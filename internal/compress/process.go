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
}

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
	lines := Lines(in.Text)
	path := PathFor(storeRoot, in.Text) // known before writing: size the answer first
	out, ok := bestPreview(lines, in, o, path)
	if !ok { // no saving: do not pretend, and do not write an artifact for it
		return pass("no-saving")
	}
	if _, err := Save(storeRoot, in.Text, keepDays); err != nil {
		return pass("save-failed")
	}
	return Outcome{Out: out, Changed: true, Artifact: filepath.ToSlash(path), Reason: "compressed"}
}

// bestPreview builds the smart preview for the detected shape and the generic
// ADR 39 preview, and returns the smaller one when it is smaller than the
// input. A smart preview is therefore never larger than the generic one.
func bestPreview(lines []string, in Input, o Options, path string) (string, bool) {
	o = o.norm()
	build := func(preview string, gap [2]int) string {
		if gap == [2]int{} { // nothing omitted (e.g. one clipped long line): still point at the exact text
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
	// Classify every line once; all candidates below reuse it, the generic
	// selection and the run spans.
	s := newScan(lines)
	var plainStart, plainEnd, start, end []int // nil spans = no collapsing
	if !o.Off.Collapse {
		start, end = runSpans(lines, true)
	}
	genericKeep := s.selectKeep()
	var cands []string
	if shape := s.classify(o.Off); shape != ShapeGeneric {
		p, g := render(lines, s.smartKeep(shape), start, end, o)
		cands = append(cands, build(p, g))
	}
	p, g := render(lines, genericKeep, start, end, o)
	cands = append(cands, build(p, g))
	// the plain ADR 39 preview is always a candidate, so collapsing can never make the output larger than ADR 39
	p, g = render(lines, genericKeep, plainStart, plainEnd, o)
	cands = append(cands, build(p, g))
	best := ""
	for _, c := range cands {
		if len(c) < len(in.Text) && (best == "" || len(c) < len(best)) {
			best = c
		}
	}
	return best, best != ""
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
