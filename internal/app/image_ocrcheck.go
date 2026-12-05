package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/imgcard"
	"github.com/muthuishere/ctx-optimize/internal/imgocr"
	"github.com/muthuishere/ctx-optimize/internal/project"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

const linuxInstall = "curl -fsSL https://raw.githubusercontent.com/muthuishere/ctx-optimize/main/scripts/install-ocr.sh | sh"

// cmdImageCard is `image card <file> [--host claude|devin] [--json]` (ADR 56):
// print the card the hook would hand the model for this image, with the
// current settings. The shared primitive, as `image shrink` is for ADR 55.
// It makes the same copies in the store the hook makes.
func cmdImageCard(f *flags, stdout io.Writer) error {
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	host := f.strs["host"]
	if host == "" {
		host = "claude"
	}
	if host != "claude" && host != "devin" {
		return fmt.Errorf("--host must be claude or devin")
	}
	path, err := filepath.Abs(f.args[1])
	if err != nil {
		return err
	}
	cwd, _ := os.Getwd()
	hookCwd = cwd
	defer func() { hookCwd = "" }()
	cfg := imageSettings(root, 0)
	card, err := buildCard(root, path, cwd, host, cfg)
	if err != nil {
		return fmt.Errorf("no card: %v%s", err, ocrHint(err))
	}
	if f.bools["json"] || f.strs["json"] != "" {
		writeHookJSON(stdout, map[string]any{"path": card.Path, "engine": card.Engine, "ms": card.MS, "ocr_lines": card.OCRLines,
			"recommended_pct": card.RecPct, "card_bytes": card.Bytes, "cached": card.Cached, "template": card.Template})
		return nil
	}
	_, err = io.WriteString(stdout, card.Text)
	return err
}

func ocrHint(err error) string {
	if err == nil || !strings.Contains(err.Error(), "no OCR engine") {
		return ""
	}
	return "\n  " + installHint()
}

func installHint() string {
	switch {
	case imgocr.InWSL():
		return "inside WSL OCR runs on Windows through aos.exe (v0.20.0 or newer): install or update aos on the Windows side, then run: ctx-optimize config input-compress image ocr-check"
	case imgocr.OSPlatform():
		return "run: ctx-optimize config input-compress image ocr-check"
	}
	return "this system has no OS OCR; install tesseract and set it up with: " + linuxInstall
}

// cmdOCRCheck is `config input-compress image ocr-check`: run the engine the
// settings select on an embedded sample image and print the engine, the time,
// the text and any problem. It is the one-line way to see whether OCR works on
// this machine. Returns an error (exit 1) when it does not.
func cmdOCRCheck(root string, stdout io.Writer) error {
	cfg := imageSettings(root, 0)
	cwd, _ := os.Getwd()
	hookCwd = cwd
	defer func() { hookCwd = "" }()
	if cfg.mode == "ocr" {
		fmt.Fprintf(stdout, "image-mode:    ocr\n")
	} else {
		fmt.Fprintf(stdout, "image-mode:    %s (ocr is opt-in; turn it on with: config input-compress image-mode ocr)\n", cfg.mode)
	}
	fmt.Fprintf(stdout, "engine:        %s", orDefault(cfg.engine, "auto"))
	if imgocr.InWSL() {
		fmt.Fprint(stdout, "  (WSL: OCR runs on Windows through aos.exe)")
	}
	fmt.Fprintln(stdout)
	problem := ""
	for _, h := range imgcard.Hosts() {
		if _, err := imgcard.Load(root, projectDirOf(cwd), h); err != nil {
			problem = err.Error()
		}
	}
	if problem != "" {
		fmt.Fprintf(stdout, "card template: PROBLEM %s\n", problem)
		return fmt.Errorf("ocr-check: card template is not valid")
	}
	if t, err := imgcard.Load(root, projectDirOf(cwd), "claude"); err == nil {
		fmt.Fprintf(stdout, "card template: %s\n", t.Source)
	}
	eng, err := cfg.ocrConfig().Resolve()
	if err != nil {
		fmt.Fprintf(stdout, "problem:       %v\n  %s\n", err, installHint())
		return fmt.Errorf("ocr-check: no OCR engine")
	}
	tmp, err := os.CreateTemp("", "ctxo-ocr-check-*.png")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.Write(imgocr.SamplePNG())
	if cerr := tmp.Close(); werr != nil || cerr != nil {
		return fmt.Errorf("ocr-check: cannot write the sample image")
	}
	res, err := imgocr.Run(eng, tmp.Name())
	fmt.Fprintf(stdout, "engine used:   %s\n", eng.Name())
	fmt.Fprintf(stdout, "time:          %d ms\n", res.MS)
	if err != nil {
		fmt.Fprintf(stdout, "problem:       %v\n  %s\n", err, installHint())
		return fmt.Errorf("ocr-check: OCR failed")
	}
	text := imgocr.Text(res.Lines)
	fmt.Fprintf(stdout, "text:          %s\n", strings.ReplaceAll(text, "\n", " / "))
	if !strings.Contains(strings.ToUpper(text), "4242") {
		fmt.Fprintf(stdout, "problem:       expected %q in the text; this engine misread the sample (OCR can be wrong: keep exact characters in mind)\n", imgocr.SampleText)
		return fmt.Errorf("ocr-check: the sample was misread")
	}
	fmt.Fprintln(stdout, "result:        OK")
	return nil
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

// checkImageModeSet validates what turning image-mode on to ocr depends on, at
// config time (never in the hook): the card templates must have no unknown
// placeholder.
func checkImageModeSet(root string, pc *project.Config, scopeDir string) error {
	for _, h := range imgcard.Hosts() {
		if _, err := imgcard.Load(root, scopeDir, h); err != nil {
			return err
		}
	}
	return nil
}
