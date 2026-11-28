package textwrap

import (
	"strings"
	"unicode"
)

// isWS reports whether r is one of the ASCII whitespace characters Python's
// textwrap recognises: tab, newline, vertical tab, form feed, carriage return, space.
func isWS(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ':
		return true
	}
	return false
}

// isWord mirrors Python's \w for the inputs this port supports:
// letters, decimal digits and underscore.
func isWord(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// isLetter mirrors the regex class [^\d\W]: a word character that is not a digit.
func isLetter(r rune) bool {
	return isWord(r) && !unicode.IsDigit(r)
}

// isWordPunct mirrors the class [\w!"'&.,?].
func isWordPunct(r rune) bool {
	return isWord(r) || strings.ContainsRune("!\"'&.,?", r)
}

// dashEnd returns the index just past the run of '-' starting at i.
func dashEnd(rs []rune, i int) int {
	for i < len(rs) && rs[i] == '-' {
		i++
	}
	return i
}

// emDashAt reports whether rs[j:] starts with -{2,}\w.
func emDashAt(rs []rune, j int) bool {
	k := dashEnd(rs, j)
	return k-j >= 2 && k < len(rs) && isWord(rs[k])
}

// hyphenSplitAt reports whether the '-' at rs[j] ends a hyphenated chunk:
// it must be preceded by two letters, or by letter-hyphen-letter, and
// followed by letter, optional hyphen, letter.
func hyphenSplitAt(rs []rune, j int) bool {
	n := len(rs)
	before := (j >= 2 && isLetter(rs[j-1]) && isLetter(rs[j-2])) ||
		(j >= 3 && isLetter(rs[j-1]) && rs[j-2] == '-' && isLetter(rs[j-3]))
	if !before {
		return false
	}
	if j+2 >= n || !isLetter(rs[j+1]) {
		return false
	}
	if isLetter(rs[j+2]) {
		return true
	}
	return rs[j+2] == '-' && j+3 < n && isLetter(rs[j+3])
}

// splitHyphen splits text into indivisible chunks the way TextWrapper.wordsep_re
// does with break_on_hyphens=True. Each iteration emulates one regex match.
func splitHyphen(text string) []string {
	rs := []rune(text)
	n := len(rs)
	var out []string
	i := 0
	for i < n {
		// whitespace run
		if isWS(rs[i]) {
			j := i
			for j < n && isWS(rs[j]) {
				j++
			}
			out = append(out, string(rs[i:j]))
			i = j
			continue
		}
		// em-dash between words
		if i > 0 && rs[i] == '-' && isWordPunct(rs[i-1]) && emDashAt(rs, i) {
			k := dashEnd(rs, i)
			out = append(out, string(rs[i:k]))
			i = k
			continue
		}
		// a word, lazily extended until a terminator matches
		for j := i + 1; j <= n; j++ {
			if j < n && rs[j] == '-' && hyphenSplitAt(rs, j) {
				out = append(out, string(rs[i:j+1]))
				i = j + 1
				break
			}
			if j == n || isWS(rs[j]) {
				out = append(out, string(rs[i:j]))
				i = j
				break
			}
			if isWordPunct(rs[j-1]) && emDashAt(rs, j) {
				out = append(out, string(rs[i:j]))
				i = j
				break
			}
		}
	}
	return out
}

// splitSimple splits on whitespace runs only (break_on_hyphens=False).
func splitSimple(text string) []string {
	var out []string
	rs := []rune(text)
	start := 0
	for i := 1; i <= len(rs); i++ {
		if i == len(rs) || isWS(rs[i]) != isWS(rs[i-1]) {
			out = append(out, string(rs[start:i]))
			start = i
		}
	}
	return out
}
