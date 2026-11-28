// Package textutil provides small, pure string helpers.
package textutil

import (
	"strings"
	"unicode"
)

// Slugify lowercases s and joins its letter/digit runs with single hyphens.
// Any other character acts as a separator; leading and trailing separators
// are dropped. "Hello, World!" becomes "hello-world".
func Slugify(s string) string {
	var parts []string
	var cur []rune
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur = append(cur, unicode.ToLower(r))
			continue
		}
		if len(cur) > 0 {
			parts = append(parts, string(cur))
			cur = cur[:0]
		}
	}
	if len(cur) > 0 {
		parts = append(parts, string(cur))
	}
	return strings.Join(parts, "-")
}

// WordCount returns the number of whitespace-separated words in s.
func WordCount(s string) int {
	return len(strings.Fields(s))
}

// Truncate shortens s to at most n runes, including suffix. If s already fits
// it is returned unchanged. If n is smaller than the suffix length the suffix
// itself is cut to n runes. A negative n is treated as zero.
func Truncate(s string, n int, suffix string) string {
	if n < 0 {
		n = 0
	}
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	sf := []rune(suffix)
	if n <= len(sf) {
		return string(sf[:n])
	}
	return string(rs[:n-len(sf)]) + suffix
}

// TitleCase upper-cases the first letter of every space-separated word and
// lower-cases the rest. Runs of spaces are preserved.
func TitleCase(s string) string {
	rs := []rune(s)
	start := true
	for i, r := range rs {
		if r == ' ' {
			start = true
			continue
		}
		if start {
			rs[i] = unicode.ToUpper(r)
		} else {
			rs[i] = unicode.ToLower(r)
		}
		start = false
	}
	return string(rs)
}

// Reverse returns s with its runes in reverse order.
func Reverse(s string) string {
	rs := []rune(s)
	for i, j := 0, len(rs)-1; i < j; i, j = i+1, j-1 {
		rs[i], rs[j] = rs[j], rs[i]
	}
	return string(rs)
}

// IsPalindrome reports whether s reads the same forwards and backwards when
// only letters and digits are considered and case is ignored. The empty
// string (and a string with no letters or digits) is a palindrome.
func IsPalindrome(s string) bool {
	var rs []rune
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			rs = append(rs, unicode.ToLower(r))
		}
	}
	for i, j := 0, len(rs)-1; i < j; i, j = i+1, j-1 {
		if rs[i] != rs[j] {
			return false
		}
	}
	return true
}

// CamelToSnake converts "helloWorldHTTP" style identifiers to snake_case:
// an underscore is inserted before each upper-case letter that follows a
// lower-case letter or digit, or that starts a new word after an acronym
// ("HTTPServer" -> "http_server"). The result is lower-case.
func CamelToSnake(s string) string {
	rs := []rune(s)
	var b strings.Builder
	for i, r := range rs {
		if unicode.IsUpper(r) && i > 0 {
			prev := rs[i-1]
			nextLower := i+1 < len(rs) && unicode.IsLower(rs[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
				b.WriteByte('_')
			}
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// SnakeToCamel converts snake_case to lowerCamelCase. Empty segments (from
// leading, trailing or doubled underscores) are ignored.
func SnakeToCamel(s string) string {
	var b strings.Builder
	first := true
	for _, p := range strings.Split(s, "_") {
		if p == "" {
			continue
		}
		rs := []rune(strings.ToLower(p))
		if !first {
			rs[0] = unicode.ToUpper(rs[0])
		}
		first = false
		b.WriteString(string(rs))
	}
	return b.String()
}

// WrapLines greedily wraps s at word boundaries so that no line is longer
// than width runes, joining lines with "\n". A word longer than width is
// placed on its own line unbroken. A width below 1 returns s unchanged.
// Input whitespace is normalised to single spaces; empty input gives "".
func WrapLines(s string, width int) string {
	if width < 1 {
		return s
	}
	var lines []string
	cur := ""
	curLen := 0
	for _, w := range strings.Fields(s) {
		wl := len([]rune(w))
		switch {
		case curLen == 0:
			cur, curLen = w, wl
		case curLen+1+wl <= width:
			cur += " " + w
			curLen += 1 + wl
		default:
			lines = append(lines, cur)
			cur, curLen = w, wl
		}
	}
	if curLen > 0 {
		lines = append(lines, cur)
	}
	return strings.Join(lines, "\n")
}

// PadCenter pads s with spaces to width runes, centring it. When the padding
// is odd the extra space goes on the right. If s is already at least width
// runes it is returned unchanged.
func PadCenter(s string, width int) string {
	n := len([]rune(s))
	if n >= width {
		return s
	}
	total := width - n
	left := total / 2
	return strings.Repeat(" ", left) + s + strings.Repeat(" ", total-left)
}

// Levenshtein returns the edit distance (insert, delete, substitute; each
// cost 1) between a and b, measured in runes.
func Levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	if len(ra) == 0 {
		return len(rb)
	}
	if len(rb) == 0 {
		return len(ra)
	}
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

// Anagrams reports whether a and b contain the same letters and digits with
// the same multiplicities, ignoring case, spaces and punctuation. Two strings
// with no letters or digits are anagrams of each other.
func Anagrams(a, b string) bool {
	count := map[rune]int{}
	for _, r := range a {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			count[unicode.ToLower(r)]++
		}
	}
	for _, r := range b {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			count[unicode.ToLower(r)]--
		}
	}
	for _, c := range count {
		if c != 0 {
			return false
		}
	}
	return true
}
