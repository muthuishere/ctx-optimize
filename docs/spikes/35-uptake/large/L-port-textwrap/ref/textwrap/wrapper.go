package textwrap

import (
	"strings"
	"unicode/utf8"
)

// wrapper carries the TextWrapper options. Only the defaults are exposed by
// the package API; the fields exist so the port keeps the original structure.
type wrapper struct {
	width          int
	initialIndent  string
	subsequent     string
	expandTabs     bool
	replaceWS      bool
	dropWS         bool
	breakLongWords bool
	breakOnHyphens bool
	tabsize        int
	maxLines       int // 0 means unlimited
	placeholder    string
}

func newWrapper(width int) *wrapper {
	return &wrapper{
		width:          width,
		expandTabs:     true,
		replaceWS:      true,
		dropWS:         true,
		breakLongWords: true,
		breakOnHyphens: true,
		tabsize:        8,
		placeholder:    " [...]",
	}
}

func rlen(s string) int { return utf8.RuneCountInString(s) }

func pyStrip(s string) string  { return strings.TrimFunc(s, isWS) }
func pyLstrip(s string) string { return strings.TrimLeftFunc(s, isWS) }
func pyRstrip(s string) string { return strings.TrimRightFunc(s, isWS) }
func blankChunk(s string) bool { return pyStrip(s) == "" }

// expandTabsStr behaves like str.expandtabs: columns are counted in code points
// and reset after a newline or carriage return.
func expandTabsStr(s string, tabsize int) string {
	var b strings.Builder
	col := 0
	for _, r := range s {
		switch r {
		case '\t':
			if tabsize > 0 {
				n := tabsize - col%tabsize
				b.WriteString(strings.Repeat(" ", n))
				col += n
			}
		case '\n', '\r':
			b.WriteRune(r)
			col = 0
		default:
			b.WriteRune(r)
			col++
		}
	}
	return b.String()
}

func (w *wrapper) munge(text string) string {
	if w.expandTabs {
		text = expandTabsStr(text, w.tabsize)
	}
	if w.replaceWS {
		text = strings.Map(func(r rune) rune {
			if isWS(r) {
				return ' '
			}
			return r
		}, text)
	}
	return text
}

func (w *wrapper) split(text string) []string {
	if w.breakOnHyphens {
		return splitHyphen(text)
	}
	return splitSimple(text)
}

// handleLongWord deals with a chunk too long for any line. chunks is the
// reversed chunk stack (top is the last element); it returns the updated stack
// and current line.
func (w *wrapper) handleLongWord(chunks []string, cur []string, curLen, width int) ([]string, []string) {
	spaceLeft := width - curLen
	if width < 1 {
		spaceLeft = 1
	}
	if w.breakLongWords && spaceLeft > 0 {
		end := spaceLeft
		rs := []rune(chunks[len(chunks)-1])
		if w.breakOnHyphens && len(rs) > spaceLeft {
			hyphen := -1
			for k := spaceLeft - 1; k >= 0; k-- {
				if rs[k] == '-' {
					hyphen = k
					break
				}
			}
			if hyphen > 0 {
				for _, c := range rs[:hyphen] {
					if c != '-' {
						end = hyphen + 1
						break
					}
				}
			}
		}
		if end > len(rs) {
			end = len(rs)
		}
		cur = append(cur, string(rs[:end]))
		chunks[len(chunks)-1] = string(rs[end:])
	} else if len(cur) == 0 {
		cur = append(cur, chunks[len(chunks)-1])
		chunks = chunks[:len(chunks)-1]
	}
	return chunks, cur
}

func sumLen(parts []string) int {
	n := 0
	for _, p := range parts {
		n += rlen(p)
	}
	return n
}

func (w *wrapper) wrapChunks(chunks []string) []string {
	var lines []string
	if w.width <= 0 {
		panic("textwrap: invalid width (must be > 0)")
	}
	if w.maxLines > 0 {
		indent := w.subsequent
		if w.maxLines <= 1 {
			indent = w.initialIndent
		}
		if rlen(indent)+rlen(pyLstrip(w.placeholder)) > w.width {
			panic("textwrap: placeholder too large for max width")
		}
	}
	for i, j := 0, len(chunks)-1; i < j; i, j = i+1, j-1 {
		chunks[i], chunks[j] = chunks[j], chunks[i]
	}
	for len(chunks) > 0 {
		var cur []string
		curLen := 0
		indent := w.initialIndent
		if len(lines) > 0 {
			indent = w.subsequent
		}
		width := w.width - rlen(indent)
		if w.dropWS && blankChunk(chunks[len(chunks)-1]) && len(lines) > 0 {
			chunks = chunks[:len(chunks)-1]
		}
		for len(chunks) > 0 {
			l := rlen(chunks[len(chunks)-1])
			if curLen+l > width {
				break
			}
			cur = append(cur, chunks[len(chunks)-1])
			chunks = chunks[:len(chunks)-1]
			curLen += l
		}
		if len(chunks) > 0 && rlen(chunks[len(chunks)-1]) > width {
			chunks, cur = w.handleLongWord(chunks, cur, curLen, width)
			curLen = sumLen(cur)
		}
		if w.dropWS && len(cur) > 0 && blankChunk(cur[len(cur)-1]) {
			curLen -= rlen(cur[len(cur)-1])
			cur = cur[:len(cur)-1]
		}
		if len(cur) == 0 {
			continue
		}
		last := len(chunks) == 0 || (w.dropWS && len(chunks) == 1 && blankChunk(chunks[0]))
		if w.maxLines == 0 || len(lines)+1 < w.maxLines || (last && curLen <= width) {
			lines = append(lines, indent+strings.Join(cur, ""))
			continue
		}
		// truncate with the placeholder
		placed := false
		for len(cur) > 0 {
			tail := cur[len(cur)-1]
			if !blankChunk(tail) && curLen+rlen(w.placeholder) <= width {
				cur = append(cur, w.placeholder)
				lines = append(lines, indent+strings.Join(cur, ""))
				placed = true
				break
			}
			curLen -= rlen(tail)
			cur = cur[:len(cur)-1]
		}
		if !placed {
			if len(lines) > 0 {
				prev := pyRstrip(lines[len(lines)-1])
				if rlen(prev)+rlen(w.placeholder) <= w.width {
					lines[len(lines)-1] = prev + w.placeholder
					return lines
				}
			}
			lines = append(lines, indent+pyLstrip(w.placeholder))
		}
		break
	}
	return lines
}

func (w *wrapper) wrap(text string) []string {
	return w.wrapChunks(w.split(w.munge(text)))
}

func (w *wrapper) fill(text string) string {
	return strings.Join(w.wrap(text), "\n")
}
