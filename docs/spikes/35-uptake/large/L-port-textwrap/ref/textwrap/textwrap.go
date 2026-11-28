// Package textwrap is a Go port of Python's textwrap module (default options).
package textwrap

import "strings"

// Wrap splits text into lines of at most width characters (code points).
// width must be >= 1.
func Wrap(text string, width int) []string {
	return newWrapper(width).wrap(text)
}

// Fill is Wrap joined with newlines.
func Fill(text string, width int) string {
	return newWrapper(width).fill(text)
}

// Shorten collapses whitespace in text and truncates it to width characters,
// ending with placeholder when anything was cut.
func Shorten(text string, width int, placeholder string) string {
	w := newWrapper(width)
	w.maxLines = 1
	w.placeholder = placeholder
	fields := strings.FieldsFunc(text, isWS)
	return w.fill(strings.Join(fields, " "))
}

func isSpaceOnly(s string) bool {
	for _, r := range s {
		if !isWS(r) {
			return false
		}
	}
	return true
}

// Dedent removes the common leading space/tab margin from every line.
// Whitespace-only lines are normalised to empty lines.
func Dedent(text string) string {
	lines := strings.Split(text, "\n")
	margin := ""
	seen := false
	for _, l := range lines {
		if isSpaceOnly(l) {
			continue
		}
		n := 0
		for n < len(l) && (l[n] == ' ' || l[n] == '\t') {
			n++
		}
		lead := l[:n]
		if !seen {
			margin, seen = lead, true
			continue
		}
		k := 0
		for k < len(margin) && k < len(lead) && margin[k] == lead[k] {
			k++
		}
		margin = margin[:k]
	}
	for i, l := range lines {
		if isSpaceOnly(l) {
			lines[i] = ""
		} else {
			lines[i] = l[len(margin):]
		}
	}
	return strings.Join(lines, "\n")
}

// splitLinesKeep is str.splitlines(True) for \n, \r\n and \r terminators.
func splitLinesKeep(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\n':
			out = append(out, s[start:i+1])
			start = i + 1
		case '\r':
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
			out = append(out, s[start:i+1])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

// Indent adds prefix to every line that is not whitespace-only.
func Indent(text, prefix string) string {
	var b strings.Builder
	for _, l := range splitLinesKeep(text) {
		if !isSpaceOnly(l) {
			b.WriteString(prefix)
		}
		b.WriteString(l)
	}
	return b.String()
}
