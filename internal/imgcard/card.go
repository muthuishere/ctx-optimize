package imgcard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/imgocr"
	"github.com/muthuishere/ctx-optimize/internal/imgshrink"
)

// Defaults of compress.image_variants and compress.image_small_floor.
const (
	DefaultVariants = "25,50"
	DefaultFloor    = 25
	tilepx          = 28 // the vision token tile: copies are multiples of it
)

// Fall back reasons (the "reason" of the image row when no card was made).
const (
	ReasonNoText   = "ocr-no-text"
	ReasonOCR      = "ocr-failed"
	ReasonTemplate = "card-template"
	ReasonSource   = "card-source"
	ReasonWrite    = "card-write"
)

// Error carries the reason a card was not made; the hook falls back to shrink.
type Error struct {
	Reason string
	Err    error
}

func (e *Error) Error() string { return e.Reason + ": " + e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

// ReasonOf is the Reason of an *Error, "card-error" for anything else.
func ReasonOf(err error) string {
	var ce *Error
	if errors.As(err, &ce) {
		return ce.Reason
	}
	return "card-error"
}

// ParsePercents reads "25,50" (1..100, any order, duplicates removed, sorted).
// Empty is an empty list.
func ParsePercents(s string) ([]int, error) {
	var out []int
	seen := map[int]bool{}
	for _, f := range strings.Split(s, ",") {
		f = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(f), "%"))
		if f == "" {
			continue
		}
		n, err := strconv.Atoi(f)
		if err != nil || n < 1 || n > 100 {
			return nil, fmt.Errorf("%q is not a percentage between 1 and 100", f)
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Ints(out)
	return out, nil
}

// Params is everything one card needs.
type Params struct {
	Root       string // store root
	Src        string // the image the model asked for
	ProjectDir string // the repo dir the hook runs in ("" = none)
	Host       string // claude | devin
	Engine     imgocr.Engine
	EngineSig  string // identifies the engine settings, for the cache key (never logged)
	Edge       int    // compress.image_max_edge: the default scale when OCR gives no boxes
	Floor      int
	Variants   []int
	Gray       []int
	KeepDays   int
}

// Card is the result: where it is and the numbers the log row needs.
type Card struct {
	Path     string
	Bytes    int
	Text     string
	Engine   string
	MS       int
	OCRLines int
	RecPct   int
	W, H     int
	SrcBytes int
	Cached   bool
	Variants []Variant
	Tokens   int // estimate of the card as text: bytes / 4
	Template string
}

// Variant is one pixel copy offered in the menu.
type Variant struct {
	Pct         int
	W, H        int
	Gray        bool
	Full        bool
	Recommended bool
	Tokens      int
	Path        string
}

type meta struct {
	Engine   string `json:"engine"`
	MS       int    `json:"ms"`
	OCRLines int    `json:"ocr_lines"`
	RecPct   int    `json:"rec_pct"`
	W        int    `json:"w"`
	H        int    `json:"h"`
	SrcBytes int    `json:"src_bytes"`
}

// Build makes (or reuses) the card for p.Src. Any failure is an *Error.
func Build(p Params) (Card, error) {
	tpl, err := Load(p.Root, p.ProjectDir, p.Host)
	if err != nil {
		return Card{}, &Error{ReasonTemplate, err}
	}
	src, err := imgshrink.Open(p.Src)
	if err != nil {
		return Card{}, &Error{ReasonSource, err}
	}
	floor := p.Floor
	if floor <= 0 {
		floor = DefaultFloor
	}
	key := cacheKey(p, src.SHA, tpl.Text, floor)
	cardName, metaName := key+".card.md", key+".card.json"
	cardPath := filepath.Join(imgshrink.Dir(p.Root), cardName)
	if c, ok := reuseCard(p, cardPath, filepath.Join(imgshrink.Dir(p.Root), metaName)); ok {
		c.Template = tpl.Source
		return c, nil
	}

	res, err := imgocr.Run(p.Engine, p.Src)
	if err != nil {
		if imgocr.IsNoText(err) {
			return Card{}, &Error{ReasonNoText, err}
		}
		return Card{}, &Error{ReasonOCR, err}
	}
	rec := imgocr.Recommend(res.Lines, src.W, src.H, p.Edge, floor)
	vars, err := makeVariants(p, src, rec)
	if err != nil {
		return Card{}, &Error{ReasonWrite, err}
	}
	rendered := Render(tpl.Text, map[string]string{
		"path":        filepath.Base(p.Src), // the NAME only: a readable path would send the read back to this card
		"dims":        fmt.Sprintf("%dx%d", src.W, src.H),
		"bytes":       fmt.Sprintf("%d bytes", src.Bytes),
		"engine":      engineLabel(res.Engine),
		"ocr_text":    imgocr.Text(res.Lines),
		"variants":    menu(vars),
		"recommended": recommendedLine(vars),
	})
	out, err := imgshrink.WriteFile(p.Root, cardName, []byte(rendered), p.KeepDays)
	if err != nil {
		return Card{}, &Error{ReasonWrite, err}
	}
	m := meta{Engine: res.Engine, MS: res.MS, OCRLines: len(res.Lines), RecPct: rec, W: src.W, H: src.H, SrcBytes: src.Bytes}
	if b, err := json.Marshal(m); err == nil {
		_, _ = imgshrink.WriteFile(p.Root, metaName, b, p.KeepDays)
	}
	return Card{Path: out, Bytes: len(rendered), Text: rendered, Engine: res.Engine, MS: res.MS, OCRLines: len(res.Lines),
		RecPct: rec, W: src.W, H: src.H, SrcBytes: src.Bytes, Variants: vars, Tokens: (len(rendered) + 3) / 4, Template: tpl.Source}, nil
}

func engineLabel(e string) string {
	if e == "command" {
		return "an OCR command"
	}
	return "the operating system's OCR"
}

func cacheKey(p Params, sha, tpl string, floor int) string {
	h := sha256.New()
	fmt.Fprint(h, "card1|", sha, "|", p.EngineSig, "|", p.Edge, "|", floor, "|", p.Variants, "|", p.Gray, "|", p.Host, "|", tpl)
	return sha[:8] + hex.EncodeToString(h.Sum(nil))[:12]
}

var pathRE = regexp.MustCompile("[0-9a-f]{16}-(?:v[0-9]+g?|full)\\.(?:png|jpg)")

// reuseCard returns a cached card when its file, its meta and every copy the
// menu lists still exist (the age prune may have removed a copy).
func reuseCard(p Params, cardPath, metaPath string) (Card, bool) {
	b, err := os.ReadFile(cardPath)
	if err != nil {
		return Card{}, false
	}
	var m meta
	mb, err := os.ReadFile(metaPath)
	if err != nil || json.Unmarshal(mb, &m) != nil {
		return Card{}, false
	}
	names := pathRE.FindAllString(string(b), -1)
	if len(names) == 0 {
		return Card{}, false
	}
	for _, n := range names {
		if st, err := os.Stat(filepath.Join(imgshrink.Dir(p.Root), n)); err != nil || st.Size() == 0 {
			return Card{}, false
		}
	}
	for _, n := range names {
		imgshrink.Touch(filepath.Join(imgshrink.Dir(p.Root), n))
	}
	imgshrink.Touch(cardPath)
	imgshrink.Touch(metaPath)
	return Card{Path: cardPath, Bytes: len(b), Text: string(b), Engine: m.Engine, OCRLines: m.OCRLines, RecPct: m.RecPct,
		W: m.W, H: m.H, SrcBytes: m.SrcBytes, Cached: true, Tokens: (len(b) + 3) / 4}, true
}

// scaledDims is the copy's size at pct: a multiple of the 28 px token tile
// (no token wasted on a partial tile), never above the original.
func scaledDims(w, h, pct int) (int, int) {
	f := func(v int) int {
		r := (v*pct + 50*tilepx) / (100 * tilepx) * tilepx // round to the nearest multiple of 28
		if r < tilepx {
			r = tilepx
		}
		if r > v {
			r = v
		}
		return r
	}
	return f(w), f(h)
}

func makeVariants(p Params, src *imgshrink.Source, rec int) ([]Variant, error) {
	type want struct {
		pct  int
		gray bool
	}
	var wants []want
	have := map[int]bool{}
	for _, pct := range p.Variants {
		wants = append(wants, want{pct, false})
		have[pct] = true
	}
	if !have[rec] {
		wants = append(wants, want{rec, false})
	}
	for _, pct := range p.Gray {
		wants = append(wants, want{pct, true})
	}
	type dk struct {
		w, h int
		gray bool
	}
	seen := map[dk]int{}
	var out []Variant
	for _, wn := range wants {
		if wn.pct >= 100 {
			continue // the full copy is always last
		}
		w, h := scaledDims(src.W, src.H, wn.pct)
		if !wn.gray && w >= src.W && h >= src.H {
			continue // not smaller than the full copy
		}
		k := dk{w, h, wn.gray}
		if i, dup := seen[k]; dup { // an equal entry: one line, recommended wins
			if wn.pct == rec {
				out[i].Recommended = true
			}
			continue
		}
		tag := "v" + strconv.Itoa(wn.pct)
		if wn.gray {
			tag += "g"
		}
		path, err := src.Scaled(p.Root, w, h, wn.gray, tag, p.KeepDays)
		if err != nil {
			return nil, err
		}
		seen[k] = len(out)
		out = append(out, Variant{Pct: wn.pct, W: w, H: h, Gray: wn.gray, Recommended: wn.pct == rec, Tokens: imgshrink.EstTokens(w, h), Path: path})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].W*out[i].H != out[j].W*out[j].H {
			return out[i].W*out[i].H < out[j].W*out[j].H
		}
		return !out[i].Gray && out[j].Gray
	})
	full, err := src.Full(p.Root, p.KeepDays)
	if err != nil {
		return nil, err
	}
	out = append(out, Variant{Pct: 100, W: src.W, H: src.H, Full: true, Recommended: rec >= 100, Tokens: imgshrink.EstTokens(src.W, src.H), Path: full})
	return out, nil
}

func (v Variant) label() string {
	switch {
	case v.Full:
		return "100% full resolution"
	case v.Gray:
		return fmt.Sprintf("%d%% grayscale", v.Pct)
	}
	return fmt.Sprintf("%d%%", v.Pct)
}

func menu(vs []Variant) string {
	lines := make([]string, len(vs))
	for i, v := range vs {
		note := ""
		if v.Gray {
			note = "  (fewer bytes, same tokens)"
		}
		if v.Recommended {
			note += "  (recommended)"
		}
		if v.Full {
			// The loop guard lives on the entry, not in the card's prose: the
			// model sees it only when it is already weighing this copy, so the
			// text-first wording above it stays untouched. The original path
			// itself is never listed (a read of it returns the card).
			note += "  (the full-resolution picture; reading the original file again only returns this card)"
		}
		lines[i] = fmt.Sprintf("- %s  %dx%d  ~%d tokens  %s%s", v.label(), v.W, v.H, v.Tokens, v.Path, note)
	}
	return strings.Join(lines, "\n")
}

func recommendedLine(vs []Variant) string {
	for _, v := range vs {
		if v.Recommended && !v.Gray {
			return fmt.Sprintf("the %s copy (%dx%d, ~%d tokens)", v.label(), v.W, v.H, v.Tokens)
		}
	}
	return "the smallest copy"
}

var variantNameRE = regexp.MustCompile("^[0-9a-f]{16}-(?:v([0-9]+)(g?)|(full))\\.(?:png|jpg)$")

// VariantPct reads which menu copy a file in the artifacts folder is: its
// percentage (100 for the full copy) and whether it is grayscale.
func VariantPct(name string) (pct int, gray, ok bool) {
	m := variantNameRE.FindStringSubmatch(filepath.Base(name))
	if m == nil {
		return 0, false, false
	}
	if m[3] == "full" {
		return 100, false, true
	}
	n, _ := strconv.Atoi(m[1])
	return n, m[2] == "g", true
}
