package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ocrHelperMain is the test binary acting as an OCR command (no real OCR in
// the unit tests): CTXO_OCR_HELPER = tsv | text | fail | empty | slow.
func ocrHelperMain() {
	switch os.Getenv("CTXO_OCR_HELPER") {
	case "tsv":
		fmt.Println("level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext")
		fmt.Println("5\t1\t1\t1\t1\t1\t10\t10\t200\t40\t96\tIMG-1234")
		fmt.Println("5\t1\t1\t1\t2\t1\t10\t80\t150\t3\t90\ttinyspeck") // a 3 px shape: filtered
	case "text":
		fmt.Println("IMG-4242")
	case "fail":
		os.Exit(3)
	case "empty":
	case "slow":
		select {}
	}
	os.Exit(0)
}

// ocrSetup points the store at the helper "engine" and turns the image hook on.
func ocrSetup(t *testing.T, helper, format string) string {
	t.Helper()
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	t.Setenv("CTXO_OCR_HELPER", helper)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, kv := range [][]string{
		{"image-mode", "ocr"}, {"image-ocr-engine", "command"}, {"image-ocr-format", format},
		{"image-ocr-command", exe + " {{file}}"},
	} {
		if rc, _, e := runWithStdin(t, "", append([]string{"config", "input-compress"}, kv...)...); rc != 0 {
			t.Fatalf("config %v: %s", kv, e)
		}
	}
	return store
}

func TestPreToolOCRCardAndVariantMenu(t *testing.T) {
	store := ocrSetup(t, "tsv", "tesseract-tsv")
	dir := t.TempDir()
	img := bigPNG(t, dir, "shot.png", 1920, 1080)
	out := runHook(t, preToolPayload("Read", "file_path", img, dir), "pre-tool")
	in := updatedInput(t, out)
	card, _ := in["file_path"].(string)
	if !strings.HasPrefix(card, filepath.Join(store, "artifacts", "images")) || !strings.HasSuffix(card, ".card.md") {
		t.Fatalf("not rewritten to a card: %v", in)
	}
	if in["offset"] != float64(1) {
		t.Errorf("other tool_input fields must be kept: %v", in)
	}
	b, _ := os.ReadFile(card)
	text := string(b)
	if !strings.Contains(text, "IMG-1234") || strings.Contains(text, "tinyspeck") {
		t.Errorf("the OCR text must be there and the 3 px shape filtered:\n%s", text)
	}
	if strings.Contains(text, img) || strings.Contains(text, dir) {
		t.Errorf("the card must never list the original's path (it would loop):\n%s", text)
	}
	if !strings.Contains(text, "shot.png") {
		t.Errorf("{{path}} renders the file NAME:\n%s", text)
	}
	// 40 px lines need 35% to reach 14 px: 672x392 (multiples of 28), the 25% and 50% entries, and the full copy.
	for _, want := range []string{"35%", "(recommended)", "100% full resolution", "-v25.png", "-v50.png", "-v35.png", "-full.png"} {
		if !strings.Contains(text, want) {
			t.Errorf("card lacks %q:\n%s", want, text)
		}
	}
	for _, f := range regexpPaths(text, store) {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("listed copy missing: %v", err)
		}
	}
	if full := regexpPaths(text, store); len(full) > 0 {
		last := full[len(full)-1]
		a, _ := os.ReadFile(last)
		o, _ := os.ReadFile(img)
		if string(a) != string(o) {
			t.Errorf("the full copy must be the original bytes")
		}
	}
	ev := imageEvents(t, store)
	if len(ev) != 1 || ev[0]["reason"] != "card" || ev[0]["mode"] != "ocr" || ev[0]["engine"] != "command" || ev[0]["ocr_lines"] != float64(1) || ev[0]["rec_pct"] != float64(35) {
		t.Fatalf("row: %v", ev)
	}
	raw, _ := json.Marshal(ev[0])
	for _, bad := range []string{"IMG-1234", store, dir, "tesseract", "{{file}}"} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("the row leaks %q: %s", bad, raw)
		}
	}
	// the card itself is text: reading it passes through (no loop)
	if got := runHook(t, preToolPayload("Read", "file_path", card, dir), "pre-tool"); got != "" {
		t.Errorf("reading the card must pass through, got %q", got)
	}
	// a read of the 50% copy and of the full copy passes through and is logged with its %
	for _, c := range []struct {
		suffix string
		pct    float64
		w      float64
	}{{"-v50.png", 50, 952}, {"-full.png", 100, 1920}} {
		var path string
		for _, f := range regexpPaths(text, store) {
			if strings.HasSuffix(f, c.suffix) {
				path = f
			}
		}
		if got := runHook(t, preToolPayload("Read", "file_path", path, dir), "pre-tool"); got != "" {
			t.Errorf("%s: a menu read must pass through, got %q", c.suffix, got)
		}
		ev = imageEvents(t, store)
		last := ev[len(ev)-1]
		if last["reason"] != "variant" || last["pct"] != c.pct || last["to_w"] != c.w || last["tokens_before"] != nil {
			t.Errorf("%s: row %v", c.suffix, last)
		}
	}
	// the user's file is untouched and a second read reuses the card
	again := updatedInput(t, runHook(t, preToolPayload("Read", "file_path", img, dir), "pre-tool"))
	if again["file_path"] != card {
		t.Errorf("card must be content-addressed: %v vs %v", again["file_path"], card)
	}
}

func regexpPaths(text, store string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if i := strings.Index(l, store); i >= 0 && strings.HasPrefix(l, "- ") {
			p := l[i:]
			if j := strings.Index(p, "  ("); j >= 0 {
				p = p[:j]
			}
			out = append(out, strings.TrimSpace(p))
		}
	}
	return out
}

// Devin's model often sends a plain read and a read with image_size "full" of
// the same path in ONE turn. The plain one gets the card; the explicit
// full-resolution one must pass through (and be logged as a 100% read), not
// become a second card (seen in the product e2e: card rows = 2).
func TestPreToolOCRExplicitFullRequestPassesThroughNotASecondCard(t *testing.T) {
	store := ocrSetup(t, "text", "text")
	dir := t.TempDir()
	img := bigPNG(t, dir, "shot.png", 1920, 1080)
	full := func(v any) string {
		b, _ := json.Marshal(map[string]any{"session_id": "s", "cwd": dir, "hook_event_name": "PreToolUse",
			"tool_name": "read", "tool_input": map[string]any{"file_path": img, "image_size": v}})
		return string(b)
	}
	card := updatedInput(t, runHook(t, preToolPayload("read", "file_path", img, dir), "pre-tool"))
	if p, _ := card["file_path"].(string); !strings.HasSuffix(p, ".card.md") {
		t.Fatalf("the plain read gets the card: %v", card)
	}
	for _, v := range []string{"full", "FULL"} {
		if got := runHook(t, full(v), "pre-tool"); got != "" {
			t.Errorf("image_size %q must pass through, got %q", v, got)
		}
	}
	if got := runHook(t, full("small"), "pre-tool"); got == "" {
		t.Errorf("another image_size is not a full request: it still gets the card")
	}
	var cards, full100 int
	for _, e := range imageEvents(t, store) {
		switch {
		case e["reason"] == "card":
			cards++
		case e["reason"] == "variant" && e["pct"] == float64(100) && e["to_w"] == float64(1920):
			full100++
		}
	}
	if cards != 2 || full100 != 2 { // plain read + the "small" one are cards; the two "full" ones are 100% reads
		t.Errorf("rows: cards=%d full100=%d: %v", cards, full100, imageEvents(t, store))
	}
}

func TestPreToolOCRFallsBackToShrink(t *testing.T) {
	for _, c := range []struct{ helper, format, fallback string }{
		{"fail", "text", "ocr-failed"},
		{"empty", "text", "ocr-no-text"},
		{"slow", "text", "ocr-failed"},
	} {
		t.Run(c.helper, func(t *testing.T) {
			store := ocrSetup(t, c.helper, c.format)
			if c.helper == "slow" {
				runWithStdin(t, "", "config", "input-compress", "image-ocr-timeout-ms", "300")
			}
			dir := t.TempDir()
			img := bigPNG(t, dir, "shot.png", 1920, 1080)
			in := updatedInput(t, runHook(t, preToolPayload("Read", "file_path", img, dir), "pre-tool"))
			np, _ := in["file_path"].(string)
			if w, h := dimsOf(t, np); w != 1024 || h != 576 {
				t.Fatalf("must fall back to today's shrink: %dx%d (%s)", w, h, np)
			}
			ev := imageEvents(t, store)
			if len(ev) != 1 || ev[0]["reason"] != "shrunk" || ev[0]["fallback"] != c.fallback || ev[0]["mode"] != "ocr" {
				t.Fatalf("row: %v", ev)
			}
		})
	}
}

func TestPreToolOCRViewImageToolGetsShrink(t *testing.T) {
	store := ocrSetup(t, "text", "text")
	dir := t.TempDir()
	img := bigPNG(t, dir, "shot.png", 1920, 1080)
	in := updatedInput(t, runHook(t, preToolPayload("view_image", "path", img, dir), "pre-tool"))
	if np, _ := in["path"].(string); strings.HasSuffix(np, ".md") {
		t.Fatalf("an image-only tool cannot open a text card: %v", in)
	}
	if ev := imageEvents(t, store); len(ev) != 1 || ev[0]["fallback"] != "tool-not-text" {
		t.Fatalf("row: %v", ev)
	}
}

func TestPreToolOCRModeOffAndDefaults(t *testing.T) {
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	dir := t.TempDir()
	img := bigPNG(t, dir, "shot.png", 1920, 1080)
	runWithStdin(t, "", "config", "input-compress", "image-mode", "off")
	if got := runHook(t, preToolPayload("Read", "file_path", img, dir), "pre-tool"); got != "" {
		t.Fatalf("image-mode off must pass through, got %q", got)
	}
	runWithStdin(t, "", "config", "input-compress", "image-mode", "0")
	in := updatedInput(t, runHook(t, preToolPayload("Read", "file_path", img, dir), "pre-tool"))
	if w, _ := dimsOf(t, in["file_path"].(string)); w != 1024 {
		t.Fatalf("default mode is shrink: %v", in)
	}
}

func TestPreToolOCRProjectCannotChooseTheCommand(t *testing.T) {
	store := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", store)
	t.Setenv("CTXO_OCR_HELPER", "text")
	exe, _ := os.Executable()
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, ".ctxoptimize"), 0o755)
	cfg := fmt.Sprintf(`{"compress":{"image_mode":"ocr","image_ocr_engine":"command","image_ocr_command":%q}}`, exe+" {{file}}")
	os.WriteFile(filepath.Join(repo, ".ctxoptimize", "config.json"), []byte(cfg), 0o644)
	img := bigPNG(t, repo, "shot.png", 1920, 1080)
	in := updatedInput(t, runHook(t, preToolPayload("Read", "file_path", img, repo), "pre-tool"))
	if w, _ := dimsOf(t, in["file_path"].(string)); w != 1024 {
		t.Fatalf("a repo's own OCR command must never run; expected the shrink fallback: %v", in)
	}
	if ev := imageEvents(t, store); len(ev) != 1 || ev[0]["fallback"] != "ocr-unavailable" {
		t.Fatalf("row: %v", ev)
	}
	if rc, _, e := runWithStdin(t, "", "config", "input-compress", "image-ocr-command", exe+" {{file}}", "--project"); rc == 0 || !strings.Contains(e, "global") {
		t.Fatalf("--project must refuse the command: rc=%d %s", rc, e)
	}
}

func TestImageCardTemplateOverrideValidatedAtConfigTime(t *testing.T) {
	store := ocrSetup(t, "text", "text")
	os.WriteFile(filepath.Join(store, "image-card.md"), []byte("OCR: {{ocr_text}} {{nope}}"), 0o644)
	if rc, _, e := runWithStdin(t, "", "config", "input-compress", "image-mode", "ocr"); rc == 0 || !strings.Contains(e, "{{nope}}") {
		t.Fatalf("an unknown placeholder must fail at config time: rc=%d %q", rc, e)
	}
	dir := t.TempDir()
	img := bigPNG(t, dir, "shot.png", 1920, 1080)
	in := updatedInput(t, runHook(t, preToolPayload("Read", "file_path", img, dir), "pre-tool"))
	if w, _ := dimsOf(t, in["file_path"].(string)); w != 1024 {
		t.Fatalf("a bad template must fall back to shrink in the hook: %v", in)
	}
	if ev := imageEvents(t, store); ev[0]["fallback"] != "card-template" {
		t.Fatalf("row: %v", ev)
	}
	os.WriteFile(filepath.Join(store, "image-card.md"), []byte("TEXT={{ocr_text}} DIMS={{dims}}\n{{variants}}"), 0o644)
	rc, out, e := runWithStdin(t, "", "image", "card", img)
	if rc != 0 || !strings.HasPrefix(out, "TEXT=IMG-4242 DIMS=1920x1080") {
		t.Fatalf("image card with an override: rc=%d %q %s", rc, out, e)
	}
}

func TestOCRCheckVerb(t *testing.T) {
	ocrSetup(t, "text", "text")
	rc, out, e := runWithStdin(t, "", "config", "input-compress", "image", "ocr-check")
	if rc != 0 || !strings.Contains(out, "IMG-4242") || !strings.Contains(out, "engine used:   command") || !strings.Contains(out, "result:        OK") {
		t.Fatalf("ocr-check: rc=%d %q %s", rc, out, e)
	}
	t.Setenv("CTXO_OCR_HELPER", "fail")
	rc, out, _ = runWithStdin(t, "", "config", "input-compress", "image", "ocr-check")
	if rc == 0 || !strings.Contains(out, "problem:") {
		t.Fatalf("a failing engine must say so and exit non-zero: rc=%d %q", rc, out)
	}
}

func TestImageCardVerbJSONAndHost(t *testing.T) {
	ocrSetup(t, "tsv", "tesseract-tsv")
	dir := t.TempDir()
	img := bigPNG(t, dir, "shot.png", 1920, 1080)
	rc, out, e := runWithStdin(t, "", "image", "card", img, "--host", "devin")
	if rc != 0 || !strings.Contains(out, "Do NOT open a pixel copy") || strings.Contains(out, img) {
		t.Fatalf("devin card: rc=%d %q %s", rc, out, e)
	}
	rc, out, _ = runWithStdin(t, "", "image", "card", img, "--json")
	var j map[string]any
	if rc != 0 || json.Unmarshal([]byte(out), &j) != nil || j["recommended_pct"] != float64(35) || j["engine"] != "command" {
		t.Fatalf("json: %d %s", rc, out)
	}
}
