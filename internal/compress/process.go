package compress

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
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

// A command word (start, or after ; & | ( ` or $( ) that is ctx-optimize,
// optionally path-qualified or run through npx/env wrappers.
var ctxCmdRE = regexp.MustCompile("(?:^|[;&|(`]|\\$\\()\\s*(?:(?:[A-Za-z_][A-Za-z0-9_]*=\\S*\\s+)*(?:env\\s+|command\\s+|exec\\s+|sudo\\s+|time\\s+|npx\\s+(?:-y\\s+|--yes\\s+)?(?:@[\\w.-]+/)?)*)(?:\\S*/)?ctx-optimize(?:\\.exe)?(?:\\s|$|[;&|)])")

// Process returns the text to hand the model: the original, unchanged, unless
// compression applies and succeeds. changed reports whether it was replaced.
// artifact is the saved path when it was. It never fails: any error leaves the
// original.
func Process(storeRoot string, in Input, o Options, keepDays int) (out string, changed bool, artifact string) {
	if in.Text == "" || BypassCommand(in.Command) || alreadyCompressed(storeRoot, in.Text) {
		return in.Text, false, ""
	}
	if !Eligible(in.Text, o) {
		return in.Text, false, ""
	}
	lines := Lines(in.Text)
	preview, gap := Preview(lines, o)
	path, err := Save(storeRoot, in.Text, keepDays)
	if err != nil {
		return in.Text, false, ""
	}
	var b strings.Builder
	b.WriteString(preview)
	if in.ExitCode != nil {
		fmt.Fprintf(&b, "exit status: %d\n", *in.ExitCode)
	}
	fmt.Fprintf(&b, "\nOriginal: %s\n", path)
	if gap != [2]int{} {
		fmt.Fprintf(&b, "Read specific lines: ctx-optimize read-lines %s --from %d --to %d\n", path, gap[0], gap[1])
	}
	out = b.String()
	if len(out) >= len(in.Text) { // no saving: do not pretend
		return in.Text, false, ""
	}
	return out, true, filepath.ToSlash(path)
}

// alreadyCompressed stops recursion: a result that already names one of our
// artifacts (a preview, or a read-lines answer pasted back) is left alone.
func alreadyCompressed(storeRoot, text string) bool {
	return strings.Contains(text, "ctx-optimize read-lines ") && strings.Contains(text, Dir(storeRoot))
}
