package imgocr

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/aos/ocr"
)

func TestMain(m *testing.M) {
	if h := os.Getenv("CTXO_OCR_HELPER"); h != "" { // this binary as an OCR command
		switch h {
		case "json":
			fmt.Println("banner line")
			fmt.Println(`[{"text":"IMG-1","x":1,"y":2,"w":100,"h":30,"confidence":0.9,"words":[{"text":"IMG-1","x":1,"y":2,"w":100,"h":30}]}]`)
		case "slow":
			time.Sleep(10 * time.Second)
		case "fail":
			os.Exit(2)
		case "args":
			fmt.Println(strings.Join(os.Args[1:], "|"))
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestParseText(t *testing.T) {
	l := ParseText([]byte("  hello \n\n world\n"))
	if len(l) != 2 || l[0].Text != "hello" || l[1].Text != "world" || l[0].H != 0 {
		t.Fatalf("%+v", l)
	}
}

func TestParseJSON(t *testing.T) {
	l, err := ParseJSON([]byte("noise\n" + `[{"text":"a b","x":1,"y":2,"w":30,"h":20,"confidence":0.8,"words":[{"text":"a","x":1,"y":2,"w":10,"h":20},{"text":"b","x":20,"y":2,"w":10,"h":20}]}]`))
	if err != nil || len(l) != 1 || l[0].Text != "a b" || l[0].H != 20 || l[0].Confidence != 0.8 || len(l[0].Words) != 2 {
		t.Fatalf("%+v %v", l, err)
	}
	l, err = ParseJSON([]byte(`{"lines":[{"text":"x","h":9}]}`))
	if err != nil || len(l) != 1 || l[0].Text != "x" {
		t.Fatalf("object form: %+v %v", l, err)
	}
	if _, err := ParseJSON([]byte("no json here")); err == nil {
		t.Fatal("must fail")
	}
}

func TestParseTSV(t *testing.T) {
	tsv := "level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext\r\n" +
		"1\t1\t0\t0\t0\t0\t0\t0\t800\t600\t-1\t\r\n" +
		"4\t1\t1\t1\t1\t0\t10\t10\t300\t40\t-1\t\r\n" +
		"5\t1\t1\t1\t1\t1\t10\t12\t100\t30\t95.5\tfunc\r\n" +
		"5\t1\t1\t1\t1\t2\t120\t10\t200\t40\t91\tmain()\r\n" +
		"5\t1\t1\t1\t2\t1\t10\t70\t50\t5\t10\tz\r\n"
	l, err := ParseTSV([]byte(tsv))
	if err != nil || len(l) != 2 {
		t.Fatalf("%+v %v", l, err)
	}
	if l[0].Text != "func main()" || l[0].X != 10 || l[0].Y != 10 || l[0].W != 310 || l[0].H != 40 || len(l[0].Words) != 2 {
		t.Fatalf("line box: %+v", l[0])
	}
	if got := Filter(l); len(got) != 1 || got[0].Text != "func main()" {
		t.Fatalf("the 5 px low-confidence word must be filtered: %+v", got)
	}
}

func TestFilterRebuildsLinesAndDropsShapes(t *testing.T) {
	in := []Line{
		{Text: "keep tiny", H: 20, Words: []Word{{Text: "keep", H: 20}, {Text: "tiny", H: 3}}},
		{Text: "T", H: 6},                      // a shape read as a letter
		{Text: "weak", H: 20, Confidence: 0.1}, // low confidence (macOS reports it)
		{Text: "no confidence", H: 20},         // Windows gives none: kept
		{Text: "  ", H: 20},
	}
	got := Filter(in)
	if len(got) != 2 || got[0].Text != "keep" || got[1].Text != "no confidence" {
		t.Fatalf("%+v", got)
	}
}

func TestRecommend(t *testing.T) {
	boxed := []Line{{Text: "a", H: 40}, {Text: "b", H: 70}}
	for _, c := range []struct {
		lines             []Line
		w, h, edge, floor int
		want              int
	}{
		{boxed, 1920, 1080, 1024, 25, 35},                       // 14/40
		{[]Line{{Text: "a", H: 146}}, 1920, 1080, 1024, 25, 25}, // 10% clamped to the floor
		{[]Line{{Text: "a", H: 8}}, 1920, 1080, 1024, 25, 100},  // 175% clamped to 100
		{[]Line{{Text: "a"}}, 1920, 1080, 1024, 25, 54},         // no boxes: the long edge fits 1024
		{[]Line{{Text: "a"}}, 800, 400, 1024, 25, 100},
		{boxed, 1920, 1080, 1024, 0, 35},
	} {
		if got := Recommend(c.lines, c.w, c.h, c.edge, c.floor); got != c.want {
			t.Errorf("Recommend(%+v) = %d, want %d", c, got, c.want)
		}
	}
}

func helperTemplate(mode string) (string, func()) {
	exe, _ := os.Executable()
	os.Setenv("CTXO_OCR_HELPER", mode)
	return exe + " {{file}}", func() { os.Unsetenv("CTXO_OCR_HELPER") }
}

func TestCommandEngine(t *testing.T) {
	tpl, done := helperTemplate("json")
	defer done()
	e, err := Config{Engine: "command", Command: tpl, Format: "json"}.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(e, "/tmp/some file.png")
	if err != nil || res.Engine != "command" || len(res.Lines) != 1 || res.Lines[0].Text != "IMG-1" {
		t.Fatalf("%+v %v", res, err)
	}
	// {{file}} is ONE argv element, never shell-split: a path with spaces and shell metacharacters survives
	tpl, done2 := helperTemplate("args")
	defer done2()
	e, _ = Config{Engine: "command", Command: tpl + " -x", Format: "text"}.Resolve()
	res, err = Run(e, "/tmp/a b;rm -rf $HOME.png")
	if err != nil || res.Lines[0].Text != "/tmp/a b;rm -rf $HOME.png|-x" {
		t.Fatalf("argv: %+v %v", res, err)
	}
}

func TestCommandEngineFailures(t *testing.T) {
	tpl, done := helperTemplate("fail")
	defer done()
	e, _ := Config{Engine: "command", Command: tpl}.Resolve()
	if _, err := Run(e, "x.png"); err == nil || IsNoText(err) {
		t.Fatalf("a non-zero exit must be an error: %v", err)
	}
	tpl, done2 := helperTemplate("slow")
	defer done2()
	e, _ = Config{Engine: "command", Command: tpl, TimeoutMS: 200}.Resolve()
	start := time.Now()
	_, err := Run(e, "x.png")
	if err == nil || !strings.Contains(err.Error(), "timed out") || time.Since(start) > 3*time.Second {
		t.Fatalf("timeout: %v after %v", err, time.Since(start))
	}
	tpl, done3 := helperTemplate("none")
	defer done3()
	e, _ = Config{Engine: "command", Command: tpl}.Resolve()
	if _, err := Run(e, "x.png"); !IsNoText(err) {
		t.Fatalf("empty output is the no-text error: %v", err)
	}
	for _, bad := range []string{"", "tesseract", "{{file}} x", "   "} {
		if _, err := (Config{Engine: "command", Command: bad}).Resolve(); err == nil {
			t.Errorf("command %q must be rejected", bad)
		}
	}
	if _, err := (Config{Engine: "weird"}).Resolve(); err == nil {
		t.Error("an unknown engine must be rejected")
	}
}

func withSeams(os_ string, wsl bool, rec func(string) ([]ocr.Line, error), f func()) {
	g, w, r := goos, inWSL, osRecognize
	defer func() { goos, inWSL, osRecognize = g, w, r }()
	goos, inWSL, osRecognize = os_, func() bool { return wsl }, rec
	f()
}

func TestAutoSelection(t *testing.T) {
	cmd := "tesseract {{file}} - tsv"
	ok := func(string) ([]ocr.Line, error) { return []ocr.Line{{Text: "hi", H: 30}}, nil }
	for _, c := range []struct {
		goos    string
		wsl     bool
		command string
		want    string // "" = no engine
	}{
		{"darwin", false, "", "os"}, {"windows", false, "", "os"}, {"linux", true, "", "os"},
		{"linux", false, cmd, "command"}, {"linux", false, "", ""},
		{"darwin", false, cmd, "os"}, // auto prefers the OS engine
	} {
		withSeams(c.goos, c.wsl, ok, func() {
			e, err := Config{Command: c.command}.Resolve()
			if c.want == "" {
				if err == nil {
					t.Errorf("%+v: want no engine", c)
				}
				return
			}
			if err != nil || e.Name() != c.want {
				t.Errorf("%+v: %v %v", c, e, err)
			}
		})
	}
}

// A missing or too-old aos.exe inside WSL comes back from the library as an
// error wrapping ErrUnsupported with the install line; we surface it as is and,
// in auto, only then try the user's command.
func TestWSLMissingAosExeIsAClearErrorAndFallsToCommand(t *testing.T) {
	msg := "ocr: no OS text recognition on this platform: inside WSL, OCR runs on Windows through aos.exe, but not found; install aos on Windows"
	hop := func(string) ([]ocr.Line, error) { return nil, fmt.Errorf("%w: %s", ocr.ErrUnsupported, msg) }
	withSeams("linux", true, hop, func() {
		e, _ := Config{}.Resolve()
		_, err := Run(e, "x.png")
		if err == nil || !errors.Is(err, ocr.ErrUnsupported) || !strings.Contains(err.Error(), "install aos on Windows") {
			t.Fatalf("the library's message must come through: %v", err)
		}
		tpl, done := helperTemplate("json")
		defer done()
		e, _ = Config{Command: tpl, Format: "json"}.Resolve()
		res, err := Run(e, "x.png")
		if err != nil || res.Lines[0].Text != "IMG-1" {
			t.Fatalf("auto must fall to the user's command when the OS engine is unsupported: %+v %v", res, err)
		}
	})
}

func TestOSEnginePanicAndTimeoutBecomeErrors(t *testing.T) {
	withSeams("darwin", false, func(string) ([]ocr.Line, error) { panic("boom") }, func() {
		e, _ := Config{Engine: "os"}.Resolve()
		if _, err := Run(e, "x.png"); err == nil || !strings.Contains(err.Error(), "panicked") {
			t.Fatalf("%v", err)
		}
	})
	withSeams("darwin", false, func(string) ([]ocr.Line, error) { time.Sleep(3 * time.Second); return nil, nil }, func() {
		e, _ := Config{Engine: "os", TimeoutMS: 100}.Resolve()
		if _, err := Run(e, "x.png"); err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("%v", err)
		}
	})
}

// The one real OS test: Apple Vision on macOS, Windows.Media.Ocr on Windows.
func TestRealOSEngineReadsTheSample(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("OS OCR exists on macOS and Windows only")
	}
	p := t.TempDir() + "/sample.png"
	if err := os.WriteFile(p, SamplePNG(), 0o600); err != nil {
		t.Fatal(err)
	}
	// This test asks whether the OS engine reads the sample, not whether it does so
	// inside the hook's 5 s budget: that budget is wall-clock, and Vision calls
	// queue behind every other caller on a loaded machine.
	e, err := Config{Engine: "os", TimeoutMS: 60000}.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(e, p)
	t.Logf("os ocr took %d ms", res.MS)
	if err != nil || !strings.Contains(strings.ToUpper(Text(res.Lines)), "4242") {
		t.Fatalf("%+v %v", res, err)
	}
	if MinLineHeight(res.Lines) <= 0 {
		t.Fatal("the OS engines give boxes")
	}
}
