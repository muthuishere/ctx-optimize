package imgocr

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Formats are the values of compress.image_ocr_format.
var Formats = []string{"text", "json", "tesseract-tsv"}

// Parse reads an OCR command's stdout in one of the Formats ("" = text).
func Parse(format string, data []byte) ([]Line, error) {
	switch format {
	case "", "text":
		return ParseText(data), nil
	case "json":
		return ParseJSON(data)
	case "tesseract-tsv":
		return ParseTSV(data)
	}
	return nil, fmt.Errorf("compress.image_ocr_format must be text, json or tesseract-tsv, got %q", format)
}

// ParseText is one line of text per row; there are no boxes, so the
// recommended size falls back to the default scale.
func ParseText(data []byte) []Line {
	var out []Line
	for _, row := range strings.Split(string(data), "\n") {
		if t := strings.TrimSpace(row); t != "" {
			out = append(out, Line{Text: t})
		}
	}
	return out
}

type jsonWord struct {
	Text       string  `json:"text"`
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	W          float64 `json:"w"`
	H          float64 `json:"h"`
	Confidence float64 `json:"confidence"`
}

type jsonLine struct {
	jsonWord
	Words []jsonWord `json:"words"`
}

func (l *jsonLine) UnmarshalJSON(b []byte) error {
	if err := json.Unmarshal(b, &l.jsonWord); err != nil {
		return err
	}
	var w struct {
		Words []jsonWord `json:"words"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	l.Words = w.Words
	return nil
}

// ParseJSON reads the aos Line shape [{text,x,y,w,h,confidence,words}] (or an
// object holding it as "lines"). Text before the first [ or { is skipped, so a
// banner line does not break it.
func ParseJSON(data []byte) ([]Line, error) {
	i := bytes.IndexAny(data, "[{")
	if i < 0 {
		return nil, fmt.Errorf("ocr json: no JSON in the output")
	}
	data = data[i:]
	var lines []jsonLine
	if data[0] == '{' {
		var o struct {
			Lines []jsonLine `json:"lines"`
		}
		if err := json.Unmarshal(data, &o); err != nil {
			return nil, fmt.Errorf("ocr json: %w", err)
		}
		lines = o.Lines
	} else if err := json.NewDecoder(bytes.NewReader(data)).Decode(&lines); err != nil {
		return nil, fmt.Errorf("ocr json: %w", err)
	}
	out := make([]Line, 0, len(lines))
	for _, l := range lines {
		o := Line{Text: l.Text, X: l.X, Y: l.Y, W: l.W, H: l.H, Confidence: l.Confidence}
		for _, w := range l.Words {
			o.Words = append(o.Words, Word{Text: w.Text, X: w.X, Y: w.Y, W: w.W, H: w.H, Confidence: w.Confidence})
		}
		out = append(out, o)
	}
	return out, nil
}

// ParseTSV reads tesseract's tsv output: word rows (level 5) are grouped by
// page, block, paragraph and line into boxed lines, in the order tesseract
// printed them. Confidence is 0..100 there; it becomes 0..1.
func ParseTSV(data []byte) ([]Line, error) {
	var out []Line
	cur, key := -1, ""
	for n, row := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		f := strings.Split(row, "\t")
		if len(f) < 12 {
			continue
		}
		if n == 0 && f[0] == "level" {
			continue
		}
		if f[0] != "5" {
			continue
		}
		text := strings.TrimSpace(strings.Join(f[11:], "\t"))
		if text == "" {
			continue
		}
		num := func(i int) float64 { v, _ := strconv.ParseFloat(f[i], 64); return v }
		w := Word{Text: text, X: num(6), Y: num(7), W: num(8), H: num(9)}
		if c := num(10); c >= 0 {
			w.Confidence = c / 100
		}
		k := f[1] + "." + f[2] + "." + f[3] + "." + f[4]
		if k != key || cur < 0 {
			out = append(out, Line{})
			cur, key = len(out)-1, k
		}
		l := &out[cur]
		if len(l.Words) == 0 {
			l.X, l.Y, l.W, l.H = w.X, w.Y, w.W, w.H
		} else {
			x2, y2 := max(l.X+l.W, w.X+w.W), max(l.Y+l.H, w.Y+w.H)
			l.X, l.Y = min(l.X, w.X), min(l.Y, w.Y)
			l.W, l.H = x2-l.X, y2-l.Y
		}
		l.Words = append(l.Words, w)
	}
	for i := range out {
		parts := make([]string, len(out[i].Words))
		for j, w := range out[i].Words {
			parts[j] = w.Text
		}
		out[i].Text = strings.Join(parts, " ")
	}
	return out, nil
}
