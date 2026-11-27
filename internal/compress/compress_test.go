package compress

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// buildLog is the issue's example: 1000 lines, a warning at 25, an error at 36
// and the verdict at the end.
func buildLog() string {
	var b strings.Builder
	for i := 1; i <= 1000; i++ {
		switch i {
		case 1:
			b.WriteString("Build started\n")
		case 25:
			b.WriteString("WARNING: Deprecated API\n")
		case 36:
			b.WriteString("ERROR: Compilation failed\n")
		case 998:
			b.WriteString("Tests passed: 98\n")
		case 999:
			b.WriteString("Tests failed: 2\n")
		case 1000:
			b.WriteString("Build failed\n")
		default:
			fmt.Fprintf(&b, "step %d\n", i)
		}
	}
	return b.String()
}

func TestSelectFirstMiddleLastAndDiagnostics(t *testing.T) {
	got := Select(Lines(buildLog()))
	want := []int{0, 1, 2, 24, 25, 32, 33, 34, 35, 36, 37, 38, 39, 498, 499, 500, 995, 996, 997, 998, 999}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("selected %v, want %v", got, want)
	}
}

func TestPreviewKeepsOriginalNumbersAndEllipses(t *testing.T) {
	p, gap := Preview(Lines(buildLog()), Options{})
	for _, w := range []string{"1 | Build started\n", "25 | WARNING: Deprecated API\n", "36 | ERROR: Compilation failed\n",
		"499 | step 499\n", "500 | step 500\n", "501 | step 501\n", "998 | Tests passed: 98\n", "1000 | Build failed\n"} {
		if !strings.Contains(p, w) {
			t.Errorf("preview missing %q:\n%s", w, p)
		}
	}
	if strings.Count(p, "...\n") != 4 {
		t.Errorf("expected 4 omitted regions:\n%s", p)
	}
	if gap != [2]int{4, 24} {
		t.Errorf("first gap = %v, want [4 24]", gap)
	}
	// No counts, no prose.
	for _, bad := range []string{"omitted", "total", "lines)", "summary"} {
		if strings.Contains(strings.ToLower(p), bad) {
			t.Errorf("preview must carry no metadata, found %q", bad)
		}
	}
}

func TestOverlappingSelectionsAreDeduplicated(t *testing.T) {
	// error on line 2 (inside "first three") and on the last line.
	var ls []string
	for i := 1; i <= 40; i++ {
		ls = append(ls, fmt.Sprintf("l%d", i))
	}
	ls[1] = "error: boom"
	ls[39] = "error: end"
	sel := Select(ls)
	seen := map[int]bool{}
	for _, i := range sel {
		if seen[i] {
			t.Fatalf("line %d selected twice: %v", i+1, sel)
		}
		seen[i] = true
	}
	p, _ := Preview(ls, Options{})
	if strings.Count(p, "2 | error: boom") != 1 || strings.Count(p, "40 | error: end") != 1 {
		t.Errorf("a line must print once:\n%s", p)
	}
}

func TestSmallOutputPassesThroughAndBoundary(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= DefaultLines; i++ {
		fmt.Fprintf(&b, "l%d\n", i)
	}
	if Eligible(b.String(), Options{}) {
		t.Fatal("exactly the threshold must pass through")
	}
	b.WriteString("one more\n")
	if !Eligible(b.String(), Options{}) {
		t.Fatal("one line over the threshold must be eligible")
	}
	out, changed, _ := Process(t.TempDir(), Input{Text: "tiny\n"}, Options{}, 0)
	if changed || out != "tiny\n" {
		t.Fatal("small output must be returned unchanged")
	}
}

func TestLongLineByteGuard(t *testing.T) {
	long := strings.Repeat("é", 20000) // one 40 KB line (multi-byte runes)
	if !Eligible(long, Options{}) {
		t.Fatal("a single huge line must trigger the byte guard")
	}
	p, _ := Preview([]string{long}, Options{})
	if len(p) > 1000 {
		t.Fatalf("preview line not clipped: %d bytes", len(p))
	}
	if !strings.Contains(p, "…") {
		t.Fatal("a clipped line must be marked")
	}
	for _, r := range p { // never a broken rune
		if r == '\uFFFD' {
			t.Fatal("clipped in the middle of a UTF-8 sequence")
		}
	}
}

func TestProcessSavesExactBytesAndRecovers(t *testing.T) {
	root := t.TempDir()
	orig := buildLog()
	code := 1
	out, changed, art := Process(root, Input{Command: "make build", Text: orig, ExitCode: &code}, Options{}, 0)
	if !changed {
		t.Fatal("a 1000-line log must compress")
	}
	if !strings.Contains(out, "exit status: 1\n") {
		t.Errorf("real exit status must be shown:\n%s", out)
	}
	if !strings.Contains(out, "Original: "+filepath.FromSlash(art)) {
		t.Errorf("artifact path missing:\n%s", out)
	}
	if !strings.Contains(out, "ctx-optimize read-lines ") || !strings.Contains(out, "--from 4 --to 24") {
		t.Errorf("recovery hint missing:\n%s", out)
	}
	saved, err := os.ReadFile(art)
	if err != nil || string(saved) != orig {
		t.Fatal("artifact must preserve the original byte for byte")
	}
	info, _ := os.Stat(art)
	if runtimeUnix() && info.Mode().Perm() != 0o600 {
		t.Errorf("artifact mode %v, want 0600", info.Mode().Perm())
	}
	text, err := Open(root, art)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Range(text, 36, 37)
	if err != nil || r != "36 | ERROR: Compilation failed\n37 | step 37\n" {
		t.Fatalf("Range = %q, %v", r, err)
	}
}

func TestSuccessIsNeverInferredFromAbsence(t *testing.T) {
	root := t.TempDir()
	zero := 0
	out, changed, _ := Process(root, Input{Text: strings.Repeat("noise\n", 100), ExitCode: &zero}, Options{}, 0)
	if !changed || !strings.Contains(out, "exit status: 0\n") {
		t.Fatalf("exit 0 must be stated, not implied:\n%s", out)
	}
	out2, _, _ := Process(root, Input{Text: strings.Repeat("noise\n", 100)}, Options{}, 0)
	if strings.Contains(out2, "exit status") {
		t.Fatal("an unknown exit status must not be invented")
	}
}

func TestBypassCtxOptimizeCommands(t *testing.T) {
	for _, c := range []string{
		"ctx-optimize query foo", "/usr/local/bin/ctx-optimize card X", "cd repo && ctx-optimize code run -",
		"ctx-optimize code run - <<'JS'\nx\nJS", "FOO=1 ctx-optimize read-lines /x --from 1", "cat f | ctx-optimize search x",
		"npx -y @muthuishere/ctx-optimize query x", "time ctx-optimize hubs", "echo $(ctx-optimize path a b)", "ctx-optimize.exe version",
	} {
		if !BypassCommand(c) {
			t.Errorf("must bypass: %q", c)
		}
	}
	for _, c := range []string{"go test ./...", "echo ctx-optimizer", "cat ctx-optimize.md", "grep ctx-optimize-x file", ""} {
		if BypassCommand(c) {
			t.Errorf("must NOT bypass: %q", c)
		}
	}
	root := t.TempDir()
	big := strings.Repeat("x\n", 5000)
	if out, changed, _ := Process(root, Input{Command: "ctx-optimize code run -", Text: big}, Options{}, 0); changed || out != big {
		t.Fatal("ctx-optimize output must never be compressed, however large")
	}
}

func TestNoRecursiveCompression(t *testing.T) {
	root := t.TempDir()
	out, changed, _ := Process(root, Input{Text: buildLog()}, Options{}, 0)
	if !changed {
		t.Fatal("setup")
	}
	again, changed2, _ := Process(root, Input{Text: out + strings.Repeat("pad\n", 200)}, Options{}, 0)
	if changed2 || !strings.Contains(again, "Original:") {
		t.Fatal("a result that names our artifact must not be recompressed")
	}
}

func TestStorageFailureLeavesOriginal(t *testing.T) {
	f := filepath.Join(t.TempDir(), "file")
	os.WriteFile(f, []byte("x"), 0o644)
	// a store "root" that is a file: MkdirAll(artifacts) must fail
	orig := buildLog()
	out, changed, _ := Process(f, Input{Text: orig}, Options{}, 0)
	if changed || out != orig {
		t.Fatal("when the artifact cannot be saved the original must be returned")
	}
}

func TestOpenRefusesOutsideArtifactDir(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.txt")
	os.WriteFile(outside, []byte("nope\n"), 0o600)
	if _, err := Open(root, outside); err == nil {
		t.Fatal("read-lines must not read arbitrary files")
	}
	Save(root, "a\nb\n", 0)
	os.MkdirAll(Dir(root), 0o700)
	link := filepath.Join(Dir(root), "evil.txt")
	if err := os.Symlink(outside, link); err == nil {
		if _, err := Open(root, link); err == nil {
			t.Fatal("a symlink out of the artifact dir must be refused")
		}
	}
	if _, err := Open(root, "../x"); err == nil {
		t.Fatal("traversal must be refused")
	}
}

func TestSaveIsContentAddressedAndPrunes(t *testing.T) {
	root := t.TempDir()
	a, _ := Save(root, "same\n", 0)
	b, _ := Save(root, "same\n", 0)
	if a != b {
		t.Fatal("same output must land in the same artifact")
	}
	old := filepath.Join(Dir(root), "0000000000000000.txt")
	os.WriteFile(old, []byte("old"), 0o600)
	past := time.Now().Add(-30 * 24 * time.Hour)
	os.Chtimes(old, past, past)
	Save(root, "fresh\n", 7)
	if _, err := os.Stat(old); err == nil {
		t.Fatal("artifacts older than keep_days must be removed")
	}
	if _, err := os.Stat(a); err != nil {
		t.Fatal("a recent artifact must be kept")
	}
}

func TestRangeErrors(t *testing.T) {
	if _, err := Range("a\nb\n", 5, 6); err == nil {
		t.Error("from past the end must error")
	}
	if _, err := Range("a\nb\n", 2, 1); err == nil {
		t.Error("to < from must error")
	}
	if r, _ := Range("a\nb\n", 1, 99); r != "1 | a\n2 | b\n" {
		t.Errorf("to is clamped: %q", r)
	}
}

func runtimeUnix() bool { return filepath.Separator == '/' }

func TestNewlineSeparatesCommands(t *testing.T) {
	for _, c := range []string{"cd repo\nctx-optimize query x", "set -e\n\nctx-optimize code run -", "echo hi\n  ctx-optimize card X"} {
		if !BypassCommand(c) {
			t.Errorf("a ctx-optimize command on its own line must bypass: %q", c)
		}
	}
	if BypassCommand("echo hi\necho ctx-optimizer") {
		t.Error("a lookalike word must not bypass")
	}
}

func TestBinaryOutputIsNotCompressed(t *testing.T) {
	root := t.TempDir()
	for name, bin := range map[string]string{
		"NUL byte":      strings.Repeat("abc\x00def\n", 500),
		"invalid UTF-8": strings.Repeat("ok\xff\xfe line\n", 500),
	} {
		out, changed, _ := Process(root, Input{Text: bin}, Options{}, 0)
		if changed || out != bin {
			t.Errorf("%s: binary output must pass through unchanged", name)
		}
	}
	if _, err := os.Stat(Dir(root)); err == nil {
		t.Error("no artifact directory should be created for output we decline")
	}
}

func TestNoArtifactWhenPreviewIsNotShorter(t *testing.T) {
	root := t.TempDir()
	// 30 two-byte lines: over the line threshold, but any preview plus the
	// Original/Read lines is longer than the input itself.
	text := strings.Repeat("x\n", 30)
	out, changed, _ := Process(root, Input{Text: text}, Options{}, 0)
	if changed || out != text {
		t.Fatal("a preview that is not shorter must not replace the output")
	}
	if _, err := os.Stat(Dir(root)); err == nil {
		t.Fatal("and no artifact may be written for it")
	}
}

func TestReadLinesHintIsAlwaysPrinted(t *testing.T) {
	root := t.TempDir()
	// one huge line: nothing is "omitted" as whole lines, but it is clipped.
	long := strings.Repeat("word ", 20000)
	out, changed, art := Process(root, Input{Text: long}, Options{}, 0)
	if !changed {
		t.Fatal("a single huge line must compress")
	}
	want := "ctx-optimize read-lines " + filepath.FromSlash(art) + " --from 1 --to 1"
	if !strings.Contains(out, want) {
		t.Fatalf("hint missing %q in:\n%s", want, out)
	}
}

// ADR 2026-11-27-ctxo-alias: the short alias is ours too.
func TestBypassCtxoAlias(t *testing.T) {
	for _, c := range []string{
		"ctxo query foo", "/usr/local/bin/ctxo card X", "cd repo && ctxo code run -", "FOO=1 ctxo read-lines /x --from 1",
		"cat f | ctxo search x", "time ctxo hubs", "echo $(ctxo path a b)", "ctxo.exe version", "ctxo.cmd version",
		`C:\tools\ctxo.cmd query x`, "env ctxo hubs", "echo hi\nctxo card X", "ctxo",
	} {
		if !BypassCommand(c) {
			t.Errorf("must bypass: %q", c)
		}
	}
	for _, c := range []string{"npx ctxo query x", "npx -y ctxo q", "echo ctxo", "cat ctxo.md", "ctxofoo run", "mctxo run", "grep ctxo-x file"} {
		if BypassCommand(c) {
			t.Errorf("must NOT bypass: %q", c)
		}
	}
}
