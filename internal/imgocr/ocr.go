// Package imgocr reads the text in an image for the OCR card (ADR 56): the
// operating system's own OCR through github.com/muthuishere/aos/ocr (macOS
// Vision, Windows.Media.Ocr, and inside WSL the Windows OCR through aos.exe),
// or the user's own command (tesseract and friends) with its output parsed here.
// Deterministic for one engine and one image; no network, no LLM, no shell
// (a command's {{file}} is one argv element). Every failure is an error the
// caller turns into a fall back to plain shrinking.
package imgocr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/muthuishere/aos/ocr"
)

// Word is one word of a Line, boxed in image pixels. H == 0 means "no box".
type Word struct {
	Text       string
	X, Y, W, H float64
	Confidence float64 // 0..1; 0 = the engine gives none
}

// Line is one line of text in reading order.
type Line struct {
	Text       string
	X, Y, W, H float64
	Confidence float64 // 0..1; 0 = the engine gives none
	Words      []Word
}

// Filter thresholds (ADR 56 rule 3): shapes read as letters are tiny and, on
// engines that report it, low-confidence. These are fixed, not settings.
const (
	MinTextHeight = 8.0  // px: a line or word shorter than this is dropped
	MinConfidence = 0.30 // dropped when the engine reports a confidence below this
)

// Engine reads one image file.
type Engine interface {
	// Name is "os" or "command": the only engine labels ever logged.
	Name() string
	Recognize(path string) ([]Line, error)
}

// Config selects and drives the engine (the compress.image_ocr_* settings).
type Config struct {
	Engine    string // auto | os | command ("" = auto)
	Command   string // template with {{file}}
	Format    string // text | json | tesseract-tsv ("" = text)
	TimeoutMS int    // 0 = DefaultTimeoutMS
}

// DefaultTimeoutMS is compress.image_ocr_timeout_ms when unset. The host's own
// hook budget is 15 s; this keeps OCR well inside it.
const DefaultTimeoutMS = 5000

// Testing seams.
var (
	goos         = runtime.GOOS
	inWSL        = detectWSL
	osRecognize  = func(path string) ([]ocr.Line, error) { return ocr.RecognizeFile(path, ocr.Options{}) }
	errNoEngine  = errors.New("no OCR engine: this system has no OS OCR and no compress.image_ocr_command is set")
	errEmptyOCR  = errors.New("the engine returned no text")
	maxCmdOutput = 8 << 20
)

// detectWSL is true inside Windows Subsystem for Linux.
func detectWSL() bool {
	if goos != "linux" {
		return false
	}
	if os.Getenv("WSL_DISTRO_NAME") != "" {
		return true
	}
	_, err := os.Stat("/proc/sys/fs/binfmt_misc/WSLInterop")
	return err == nil
}

// InWSL reports whether OCR on this machine would hop to Windows.
func InWSL() bool { return inWSL() }

// OSPlatform reports whether this machine has an OS OCR engine we can reach:
// macOS, Windows, or WSL (which uses the Windows one).
func OSPlatform() bool {
	return goos == "darwin" || goos == "windows" || (goos == "linux" && inWSL())
}

// Resolve picks the engine. auto = the OS engine where there is one (then the
// user's command if the OS engine says it is unsupported), else the command,
// else no engine (an error: the caller falls back to shrink).
func (c Config) Resolve() (Engine, error) {
	timeout := time.Duration(c.TimeoutMS) * time.Millisecond
	if c.TimeoutMS <= 0 {
		timeout = DefaultTimeoutMS * time.Millisecond
	}
	cmd := &commandEngine{template: c.Command, format: c.Format, timeout: timeout}
	osE := &osEngine{timeout: timeout}
	switch c.Engine {
	case "os":
		return osE, nil
	case "command":
		if err := cmd.validate(); err != nil {
			return nil, err
		}
		return cmd, nil
	case "", "auto":
		hasCmd := cmd.validate() == nil
		switch {
		case OSPlatform() && hasCmd:
			return &autoEngine{first: osE, second: cmd}, nil
		case OSPlatform():
			return osE, nil
		case hasCmd:
			return cmd, nil
		}
		return nil, errNoEngine
	}
	return nil, fmt.Errorf("compress.image_ocr_engine must be auto, os or command, got %q", c.Engine)
}

// autoEngine tries the OS engine and, only when it is unsupported here (a WSL
// without a new enough aos.exe), the user's command.
type autoEngine struct{ first, second Engine }

func (a *autoEngine) Name() string { return a.first.Name() }

func (a *autoEngine) Recognize(path string) ([]Line, error) {
	lines, err := a.first.Recognize(path)
	if err != nil && errors.Is(err, ocr.ErrUnsupported) {
		if l2, err2 := a.second.Recognize(path); err2 == nil {
			return l2, nil
		}
	}
	return lines, err
}

type osEngine struct{ timeout time.Duration }

func (*osEngine) Name() string { return "os" }

func (e *osEngine) Recognize(path string) ([]Line, error) {
	type res struct {
		lines []ocr.Line
		err   error
	}
	ch := make(chan res, 1)
	go func() {
		defer func() { // a panic in a platform library must be an error, never a crash
			if r := recover(); r != nil {
				ch <- res{err: fmt.Errorf("os ocr panicked: %v", r)}
			}
		}()
		l, err := osRecognize(path)
		ch <- res{l, err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			return nil, r.err
		}
		return fromOS(r.lines), nil
	case <-time.After(e.timeout):
		return nil, fmt.Errorf("os ocr timed out after %d ms", e.timeout.Milliseconds())
	}
}

func fromOS(in []ocr.Line) []Line {
	out := make([]Line, 0, len(in))
	for _, l := range in {
		o := Line{Text: l.Text, X: l.X, Y: l.Y, W: l.W, H: l.H, Confidence: l.Confidence}
		for _, w := range l.Words {
			o.Words = append(o.Words, Word{Text: w.Text, X: w.X, Y: w.Y, W: w.W, H: w.H})
		}
		out = append(out, o)
	}
	return out
}

type commandEngine struct {
	template, format string
	timeout          time.Duration
}

func (*commandEngine) Name() string { return "command" }

func (e *commandEngine) validate() error { return ValidateCommand(e.template) }

// ValidateCommand checks a compress.image_ocr_command template.
func ValidateCommand(t string) error {
	f := strings.Fields(t)
	if len(f) == 0 {
		return errors.New("compress.image_ocr_command is empty")
	}
	if !strings.Contains(t, "{{file}}") {
		return errors.New("compress.image_ocr_command must contain {{file}}, e.g. \"tesseract {{file}} - tsv\"")
	}
	if strings.Contains(f[0], "{{") {
		return errors.New("compress.image_ocr_command: the program name cannot be a placeholder")
	}
	return nil
}

func (e *commandEngine) Recognize(path string) ([]Line, error) {
	argv := strings.Fields(e.template)
	if len(argv) == 0 {
		return nil, errors.New("no OCR command")
	}
	for i := range argv {
		argv[i] = strings.ReplaceAll(argv[i], "{{file}}", path) // one argv element, never a shell
	}
	ctx, cancel := context.WithTimeout(context.Background(), e.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	var out bytes.Buffer
	cmd.Stdout = &limitWriter{w: &out, max: maxCmdOutput}
	cmd.WaitDelay = 500 * time.Millisecond
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("ocr command timed out after %d ms", e.timeout.Milliseconds())
		}
		return nil, fmt.Errorf("ocr command failed: %w", err)
	}
	return Parse(e.format, out.Bytes())
}

type limitWriter struct {
	w   *bytes.Buffer
	max int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if l.w.Len()+len(p) > l.max {
		return 0, errors.New("ocr command output too large")
	}
	return l.w.Write(p)
}

// Result is one recognition: the filtered lines and what it cost.
type Result struct {
	Lines  []Line
	Engine string
	MS     int
	Raw    int // lines before the small-text / confidence filter
}

// Run recognizes path with e and filters the result. Empty text is an error
// (the caller falls back to shrink).
func Run(e Engine, path string) (Result, error) {
	start := time.Now()
	lines, err := e.Recognize(path)
	res := Result{Engine: e.Name(), MS: int(time.Since(start).Milliseconds())}
	if err != nil {
		return res, err
	}
	res.Raw = len(lines)
	res.Lines = Filter(lines)
	if len(res.Lines) == 0 {
		return res, errEmptyOCR
	}
	return res, nil
}

// IsNoText reports the empty-result error (a photo or a diagram).
func IsNoText(err error) bool { return errors.Is(err, errEmptyOCR) }

// Filter drops words and lines smaller than MinTextHeight px or below
// MinConfidence (when the engine gives one): OCR engines read small shapes as
// letters. A line with some words dropped is rebuilt from the kept ones.
func Filter(in []Line) []Line {
	out := make([]Line, 0, len(in))
	for _, l := range in {
		if len(l.Words) > 0 {
			kept := make([]Word, 0, len(l.Words))
			for _, w := range l.Words {
				if smallOrWeak(w.H, w.Confidence) || strings.TrimSpace(w.Text) == "" {
					continue
				}
				kept = append(kept, w)
			}
			if len(kept) == 0 {
				continue
			}
			if len(kept) != len(l.Words) {
				parts := make([]string, len(kept))
				for i, w := range kept {
					parts[i] = w.Text
				}
				l.Text, l.Words = strings.Join(parts, " "), kept
			}
		}
		if smallOrWeak(l.H, l.Confidence) || strings.TrimSpace(l.Text) == "" {
			continue
		}
		l.Text = strings.TrimSpace(l.Text)
		out = append(out, l)
	}
	return out
}

func smallOrWeak(h, conf float64) bool {
	if h > 0 && h < MinTextHeight {
		return true
	}
	return conf > 0 && conf < MinConfidence
}

// Text joins the lines, one per row, in reading order.
func Text(lines []Line) string {
	parts := make([]string, len(lines))
	for i, l := range lines {
		parts[i] = l.Text
	}
	return strings.Join(parts, "\n")
}

// MinLineHeight is the smallest line height with a box, 0 when no line has one.
func MinLineHeight(lines []Line) float64 {
	min := 0.0
	for _, l := range lines {
		if l.H > 0 && (min == 0 || l.H < min) {
			min = l.H
		}
	}
	return min
}

// TargetLineHeight is the smallest text height (px) the model still reads
// comfortably: the recommended copy scales the smallest line up to this.
const TargetLineHeight = 14.0

// Recommend is the recommended scale in percent (ADR 56 rule 4): the smallest
// scale at which the smallest OCR line is still TargetLineHeight px tall,
// clamped to [floor, 100]. Without boxes (the text format) it is the scale at
// which the long edge fits edge px.
func Recommend(lines []Line, w, h, edge, floor int) int {
	if floor < 1 {
		floor = 1
	}
	pct := 100
	if mh := MinLineHeight(lines); mh > 0 {
		pct = int(TargetLineHeight*100/mh + 0.999999)
	} else {
		long := w
		if h > long {
			long = h
		}
		if long > 0 && edge > 0 {
			pct = (edge*100 + long - 1) / long
		}
	}
	if pct < floor {
		pct = floor
	}
	if pct > 100 {
		pct = 100
	}
	return pct
}
