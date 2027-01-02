//go:build nativets && cgo

// The native parsers must give the trees the wasm bundle gives, on whatever
// platform this runs. CTX_NATIVE_TREES is a list of directories whose files are
// added to the built-in hostile inputs.
package code

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type both struct{ native, wasm *Instance }

func newBoth(tb testing.TB) both {
	tb.Helper()
	ctx := context.Background()
	var b both
	for _, e := range []struct {
		dst *(*Instance)
		new func() (*Engine, error)
	}{
		{&b.native, func() (*Engine, error) { return NewEngine(ctx) }},
		{&b.wasm, func() (*Engine, error) { return NewEngineFromBytes(ctx, wasmModule) }},
	} {
		eng, err := e.new()
		if err != nil {
			tb.Fatal(err)
		}
		if *e.dst, err = eng.NewInstance(ctx); err != nil {
			tb.Fatal(err)
		}
		tb.Cleanup(func() { eng.Close(ctx) })
	}
	return b
}

// diff says how the two engines differ on src, or "".
func (b *both) diff(tb testing.TB, lang int, src []byte) string {
	ctx := context.Background()
	n, nerr := b.native.Parse(ctx, lang, src)
	w, werr := b.wasm.Parse(ctx, lang, src)
	if werr != nil {
		// A trapped instance is not to be trusted again.
		eng, err := NewEngineFromBytes(ctx, wasmModule)
		if err != nil {
			tb.Fatal(err)
		}
		if b.wasm, err = eng.NewInstance(ctx); err != nil {
			tb.Fatal(err)
		}
	}
	if (nerr == nil) != (werr == nil) {
		return fmt.Sprintf("native err=%v, wasm err=%v", nerr, werr)
	}
	if !slices.Equal(n, w) {
		for i := range min(len(n), len(w)) {
			if n[i] != w[i] {
				return fmt.Sprintf("node %d: native %+v, wasm %+v", i, n[i], w[i])
			}
		}
		return fmt.Sprintf("native %d nodes, wasm %d", len(n), len(w))
	}
	return ""
}

// hostile inputs reach the places where a C library can differ by platform:
// non-ASCII spaces and letters, CRLF, NUL bytes, bad UTF-8, deep nesting and
// unfinished constructs.
func hostile() map[string][]byte {
	uni := "a\u00a0b\u2003c\u3000d\u0085e\u2028f \u00fcn\u00efcode_\u540d\u524d \u0394x \U0001d4b3 \ufeff"
	m := map[string]string{
		"unicode":    "def \u00e9():\n\tx = 1" + uni + "\nclass \u00dcnit:\n  pass\n\u00a0\u3000y=2\nfn \u540d\u524d() {}\nfunc \u0394() { x\u2003:= 1 }\n",
		"rawstrings": "R\"\u03b4(abc)\u03b4\"; r#\"x\"#; br##\"y\"##; $@\"{a}\"; \"\"\"\n  {b}\n  \"\"\"; f'{x!r:>{w}}'; \x60t \x24{1+\x60n\x24{2}\x60}\x60;",
		"crlf":       "def f():\r\n    if x:\r\n        return 1\r\n\r\nfunction g() {\r\n  return <a b='c'>d</a>\r\n}\r\n",
		"nul":        "int main(){\x00 return 0; }\x00\x00",
		"badutf8":    "x = '\xff\xfe\xc3' \x80\x80 def \xed\xa0\x80():",
		"openers":    strings.Repeat("({[<\"'/*", 200),
		"parens":     "x = " + strings.Repeat("(", 20000) + strings.Repeat(")", 20000),
		"indent": func() string {
			var s strings.Builder
			for i := range 600 {
				s.WriteString(strings.Repeat(" ", i) + "if x:\n")
			}
			return s.String()
		}(),
		"interp": strings.Repeat("f'{", 3000) + strings.Repeat("$\"{", 3000),
	}
	m["emspace"] = "0\u2003" // found by fuzzing: the TypeScript scanner asks iswspace
	out := map[string][]byte{}
	for k, v := range m {
		out[k] = []byte(v)
	}
	return out
}

func TestNativeMatchesWasm(t *testing.T) {
	b := newBoth(t)
	ctx := context.Background()
	for _, l := range Languages {
		n, nerr := b.native.Symbols(ctx, l.ID)
		w, werr := b.wasm.Symbols(ctx, l.ID)
		if nerr != nil || werr != nil || !slices.Equal(n, w) {
			t.Fatalf("%s symbols differ: %v %v", l.Name, nerr, werr)
		}
	}
	trees, differ := 0, 0
	check := func(lang int, name string, src []byte) {
		trees++
		if d := b.diff(t, lang, src); d != "" {
			if differ++; differ <= 30 {
				t.Errorf("lang %d %s: %s", lang, name, d)
			}
		}
	}
	for name, src := range hostile() {
		for _, l := range Languages {
			check(l.ID, name, src)
		}
	}
	rng := rand.New(rand.NewSource(1))
	files := 0
	for _, root := range filepath.SplitList(os.Getenv("CTX_NATIVE_TREES")) {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				if err == nil && d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules") {
					return filepath.SkipDir
				}
				return err
			}
			l := LangForFile(d.Name())
			if l == nil {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil || len(src) > maxFileBytes {
				return nil
			}
			files++
			check(l.ID, path, src)
			if files%7 == 0 && len(src) > 80 {
				check(l.ID, path+" (cut)", src[:len(src)/2])
				check(l.ID, path+" (slice out)", append(bytes.Clone(src[:len(src)/3]), src[len(src)/3+40:]...))
				flip := bytes.Clone(src)
				for range 1 + len(flip)/200 {
					flip[rng.Intn(len(flip))] = byte(rng.Intn(256))
				}
				check(l.ID, path+" (bytes flipped)", flip)
				check(l.ID, path+" (CRLF)", bytes.ReplaceAll(src, []byte("\n"), []byte("\r\n")))
				check((l.ID+1+rng.Intn(len(Languages)-1))%len(Languages), path+" (wrong language)", src)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%d files, %d trees compared, %d differ", files, trees, differ)
}

// The C scanners ask the C library what is a space or a letter, and libraries
// disagree outside ASCII. This puts many code points where a scanner looks.
func TestNativeUnicode(t *testing.T) {
	if os.Getenv("CTX_NATIVE_UNICODE") != "1" {
		t.Skip("set CTX_NATIVE_UNICODE=1")
	}
	b := newBoth(t)
	templates := []string{"0~", "~x~=1~\n~y", "a = b~\n~(c)", "R\"~(a)~\";", "SELECT $~$a$~$;", "x = <a~b>~</a~>;", "r#~\"a\"~#;"}
	var points []rune
	for r := rune(0x80); r < 0x3100; r++ {
		points = append(points, r)
	}
	for r := rune(0x3100); r < 0x30000; r += 97 {
		if r < 0xd800 || r > 0xdfff {
			points = append(points, r)
		}
	}
	points = append(points, 0xfeff, 0xff01, 0xff21, 0x10000, 0x1d4b3, 0x20000)
	for _, l := range Languages {
		differ, first := 0, ""
		for _, r := range points {
			for _, tpl := range templates {
				src := []byte(strings.ReplaceAll(tpl, "~", string(r)))
				if d := b.diff(t, l.ID, src); d != "" {
					if differ++; first == "" {
						first = fmt.Sprintf("U+%04X in %q: %s", r, tpl, d)
					}
				}
			}
		}
		if differ > 0 {
			t.Errorf("%s: %d of %d inputs differ, first %s", l.Name, differ, len(points)*len(templates), first)
		}
	}
}

// FuzzNative runs arbitrary bytes through the C parsers. A C crash kills the
// fuzz worker, which Go reports with the input. With CTX_NATIVE_FUZZ_DIFF=1
// the trees must also match the wasm bundle's.
func FuzzNative(f *testing.F) {
	for _, src := range hostile() {
		if len(src) < 4096 {
			for _, l := range Languages {
				f.Add(byte(l.ID), src)
			}
		}
	}
	seeds, _ := filepath.Glob("*.go")
	for _, p := range seeds {
		if src, err := os.ReadFile(p); err == nil {
			f.Add(byte(0), src[:min(len(src), 2000)])
		}
	}
	diff := os.Getenv("CTX_NATIVE_FUZZ_DIFF") == "1"
	b := newBoth(f) // one pair for every input: closing it per input would unmap the wasm memory
	f.Fuzz(func(t *testing.T, lang byte, src []byte) {
		if len(src) > 64<<10 {
			return
		}
		id := int(lang) % len(Languages)
		if diff {
			if d := b.diff(t, id, src); d != "" {
				t.Fatalf("lang %d: %s", id, d)
			}
		} else if _, err := b.native.Parse(context.Background(), id, src); err != nil {
			t.Fatalf("lang %d: %v", id, err)
		}
	})
}
