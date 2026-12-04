package imgcard

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/imgocr"
)

type fakeEngine struct {
	lines []imgocr.Line
	calls *int
}

func (f fakeEngine) Name() string { return "command" }
func (f fakeEngine) Recognize(string) ([]imgocr.Line, error) {
	*f.calls++
	return f.lines, nil
}

func shot(t *testing.T, dir string, w, h int) string {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.SetRGBA(x, y, color.RGBA{uint8(x), uint8(y), 7, 255})
		}
	}
	var b bytes.Buffer
	png.Encode(&b, m)
	p := filepath.Join(dir, "secret-dir-name", "shot.png")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, b.Bytes(), 0o644)
	return p
}

func params(root, src string, calls *int, lines []imgocr.Line) Params {
	return Params{Root: root, Src: src, Host: "claude", Engine: fakeEngine{lines, calls}, Edge: 1024, Floor: 25, Variants: []int{25, 50}}
}

func TestEveryDefaultCardHidesTheOriginalPathAndListsOnlyOurCopies(t *testing.T) {
	for _, host := range Hosts() {
		root, dir := t.TempDir(), t.TempDir()
		src := shot(t, dir, 1400, 700)
		n := 0
		p := params(root, src, &n, []imgocr.Line{{Text: "hello world", H: 40}})
		p.Host = host
		c, err := Build(p)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(c.Text, dir) || strings.Contains(c.Text, "secret-dir-name") || strings.Contains(c.Text, src) {
			t.Errorf("%s: the card names the original's path:\n%s", host, c.Text)
		}
		for _, l := range strings.Split(c.Text, "\n") {
			if strings.HasPrefix(l, "- ") && !strings.Contains(l, filepath.Join(root, "artifacts", "images")) {
				t.Errorf("%s: a menu entry outside the artifacts folder: %s", host, l)
			}
		}
		if !strings.Contains(c.Text, "hello world") || !strings.Contains(c.Text, "100% full resolution") {
			t.Errorf("%s:\n%s", host, c.Text)
		}
	}
}

// The Claude default must stay text-first (owner, 2026-12-04): the product e2e
// showed Claude reading the 25% copy on a pure-text question whenever the card
// invited a pixel check ("exact characters matter / OCR can misread"). The
// loop guard sits on the full-resolution menu entry instead.
func TestClaudeDefaultIsTextFirstAndTheLoopGuardIsOnTheFullEntry(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	src := shot(t, dir, 1400, 700)
	n := 0
	c, err := Build(params(root, src, &n, []imgocr.Line{{Text: "hello world", H: 40}}))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"exact characters", "misread", "verify", "double-check", "recommended:"} {
		if strings.Contains(strings.ToLower(c.Text), bad) {
			t.Errorf("the Claude card invites a pixel check (%q):\n%s", bad, c.Text)
		}
	}
	if !strings.Contains(c.Text, "COMPLETE text") || !strings.Contains(c.Text, "only if the text above is not enough") {
		t.Errorf("text-first wording missing:\n%s", c.Text)
	}
	var full string
	for _, l := range strings.Split(c.Text, "\n") {
		if strings.Contains(l, "100% full resolution") {
			full = l
		}
	}
	if !strings.Contains(full, "reading the original file again only returns this card") {
		t.Errorf("the full entry must carry the no-loop note: %q", full)
	}
}

func TestRecommendedMergesWithAnEqualMenuEntryAndDimsAreTiles(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	src := shot(t, dir, 1920, 1080)
	n := 0
	// 28 px lines: 14/28 = 50%, equal to the menu's 50%: one entry marked recommended
	c, err := Build(params(root, src, &n, []imgocr.Line{{Text: "x", H: 28}}))
	if err != nil {
		t.Fatal(err)
	}
	if c.RecPct != 50 || strings.Count(c.Text, "-v50.png") != 1 || strings.Count(c.Text, "(recommended)") != 1 {
		t.Fatalf("rec=%d\n%s", c.RecPct, c.Text)
	}
	for _, v := range c.Variants {
		if !v.Full && (v.W%28 != 0 || v.H%28 != 0) {
			t.Errorf("%+v is not a multiple of the 28 px tile", v)
		}
	}
	// a recommended scale between menu entries gets its own entry; 25% floor applies
	root2 := t.TempDir()
	c2, _ := Build(params(root2, src, &n, []imgocr.Line{{Text: "x", H: 120}}))
	if c2.RecPct != 25 || strings.Count(c2.Text, "-v25.png") != 1 {
		t.Fatalf("floor: rec=%d\n%s", c2.RecPct, c2.Text)
	}
}

func TestGrayVariantAndSmallImageDropsNonSmallerCopies(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	src := shot(t, dir, 56, 56) // 50% = 28x28 only; recommended 100 => no copy at all
	n := 0
	p := params(root, src, &n, []imgocr.Line{{Text: "x", H: 9}})
	p.Gray = []int{50}
	c, err := Build(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.Text, "grayscale") || !strings.Contains(c.Text, "-v50g.png") {
		t.Fatalf("\n%s", c.Text)
	}
	if c.RecPct != 100 || !c.Variants[len(c.Variants)-1].Recommended {
		t.Fatalf("recommended should be the full copy: %+v", c.Variants)
	}
}

func TestCacheReusesTheCardAndRebuildsWhenACopyIsGone(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	src := shot(t, dir, 1400, 700)
	n := 0
	p := params(root, src, &n, []imgocr.Line{{Text: "a", H: 30}})
	c1, _ := Build(p)
	c2, err := Build(p)
	if err != nil || !c2.Cached || c2.Path != c1.Path || n != 1 || c2.OCRLines != 1 {
		t.Fatalf("cached=%v n=%d %v", c2.Cached, n, err)
	}
	os.Remove(c1.Variants[0].Path)
	c3, _ := Build(p)
	if c3.Cached || n != 2 {
		t.Fatalf("a missing copy must rebuild: cached=%v n=%d", c3.Cached, n)
	}
}

func TestErrorsCarryReasons(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	src := shot(t, dir, 400, 300)
	n := 0
	if _, err := Build(params(root, src, &n, nil)); ReasonOf(err) != ReasonNoText {
		t.Errorf("no text: %v", err)
	}
	if _, err := Build(params(root, src, &n, []imgocr.Line{{Text: "tiny", H: 3}})); ReasonOf(err) != ReasonNoText {
		t.Errorf("only small shapes is no text: %v", err)
	}
	bad := filepath.Join(dir, "bad.png")
	os.WriteFile(bad, []byte("nope"), 0o644)
	if _, err := Build(params(root, bad, &n, []imgocr.Line{{Text: "a", H: 20}})); ReasonOf(err) != ReasonSource {
		t.Errorf("corrupt: %v", err)
	}
	os.WriteFile(filepath.Join(root, FileName), []byte("{{bogus}}"), 0o644)
	if _, err := Build(params(root, src, &n, []imgocr.Line{{Text: "a", H: 20}})); ReasonOf(err) != ReasonTemplate {
		t.Errorf("template: %v", err)
	}
}

func TestTemplateLayersAndValidation(t *testing.T) {
	root, proj := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(proj, ".ctxoptimize"), 0o755)
	if tp, _ := Load(root, proj, "devin"); tp.Source != "default (devin)" {
		t.Errorf("%+v", tp)
	}
	if tp, _ := Load(root, proj, "karya"); tp.Source != "default (claude)" {
		t.Errorf("an unknown host gets claude's: %+v", tp)
	}
	os.WriteFile(filepath.Join(root, FileName), []byte("G {{ocr_text}}"), 0o644)
	if tp, _ := Load(root, proj, "claude"); tp.Source != "global" || tp.Text != "G {{ocr_text}}" {
		t.Errorf("%+v", tp)
	}
	os.WriteFile(filepath.Join(proj, ".ctxoptimize", FileName), []byte("P {{ocr_text}}"), 0o644)
	if tp, _ := Load(root, proj, "claude"); tp.Source != "project" {
		t.Errorf("the repo beats the machine: %+v", tp)
	}
	for _, bad := range []string{"{{nope}}", "{{ocr_text}} {{ dims", "{{}}", "{{a b}}"} {
		if Validate(bad) == nil {
			t.Errorf("%q must be invalid", bad)
		}
	}
	for _, good := range Placeholders {
		if err := Validate("{{" + good + "}} {{ " + good + " }}"); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	if got := Render("{{ocr_text}}", map[string]string{"ocr_text": "{{dims}}"}); got != "{{dims}}" {
		t.Errorf("values must not be expanded again: %q", got)
	}
}

func TestParsePercentsAndVariantPct(t *testing.T) {
	if l, err := ParsePercents("50, 25%,50"); err != nil || len(l) != 2 || l[0] != 25 || l[1] != 50 {
		t.Errorf("%v %v", l, err)
	}
	for _, bad := range []string{"0", "101", "x", "25,,abc"} {
		if _, err := ParsePercents(bad); err == nil {
			t.Errorf("%q", bad)
		}
	}
	if l, err := ParsePercents(""); err != nil || len(l) != 0 {
		t.Errorf("empty: %v %v", l, err)
	}
	for name, want := range map[string][3]any{
		"0123456789abcdef-v25.png": {25, false, true}, "0123456789abcdef-v50g.jpg": {50, true, true},
		"0123456789abcdef-full.png": {100, false, true}, "0123456789abcdef.card.md": {0, false, false}, "shot.png": {0, false, false},
	} {
		p, g, ok := VariantPct(name)
		if p != want[0] || g != want[1] || ok != want[2] {
			t.Errorf("%s: %d %v %v", name, p, g, ok)
		}
	}
}
