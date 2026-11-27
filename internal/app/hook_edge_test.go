package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fixedLines returns n lines, each exactly width bytes including its newline.
func fixedLines(n, width int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		l := fmt.Sprintf("row %d ", i)
		b.WriteString(l + strings.Repeat("x", width-len(l)-1) + "\n")
	}
	return b.String()
}

// The default threshold (compress.DefaultLines = 25, DefaultBytes = 8192) is
// "more than": exactly at it passes through, one over compresses.
func TestPostToolThresholdBoundary(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	cases := []struct {
		name     string
		body     string
		size     int
		compress bool
	}{
		{"25 lines", fixedLines(25, 100), 2500, false},
		{"26 lines", fixedLines(26, 100), 2600, true},
		{"8192 bytes", fixedLines(8, 1024), 8192, false},
		{"8193 bytes", fixedLines(8, 1024) + "y", 8193, true},
	}
	for _, c := range cases {
		if len(c.body) != c.size {
			t.Fatalf("%s: fixture is %d bytes, want %d", c.name, len(c.body), c.size)
		}
		claude := runHook(t, claudeBashPayload("make", c.body, "", nil), "post-tool")
		devin := runHook(t, devinPayload("make", devinWrap(c.body, "0"), nil), "post-tool")
		for host, out := range map[string]string{"claude": claude, "devin": devin} {
			if got := out != ""; got != c.compress {
				t.Errorf("%s/%s: compressed=%v, want %v", host, c.name, got, c.compress)
			}
		}
	}
}

func devinOverflowFixture(t *testing.T) (dir string) {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	dir = filepath.Join(tmp, "devin-overflows-501", "s")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func devinOverflowView(p string) string {
	return "Output from command in shell x. The full terminal output is being written live to " + p +
		"; read it. Preview:\n" + strings.Repeat("preview line\n", 3000) + "\n\nExit code: 0"
}

// A file over 64 MB is refused on its size alone (stat, before any read). The
// fixture is sparse, so the test stays fast and allocates nothing.
func TestPostToolDevinOverflowOver64MBIgnored(t *testing.T) {
	of := filepath.Join(devinOverflowFixture(t), "big.txt")
	fh, err := os.Create(of)
	if err != nil {
		t.Fatal(err)
	}
	if err := fh.Truncate(maxPersisted + 1); err != nil {
		t.Fatal(err)
	}
	fh.Close()
	if out := runHook(t, devinPayload("make", devinOverflowView(of), map[string]any{"overflow_path": of}), "post-tool"); out != "" {
		t.Fatal("an overflow file over 64 MB must leave Devin's result untouched")
	}
	// Refused before reading: a read would allocate at least 64 MB.
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, ok := devinOverflowFull(of)
	runtime.ReadMemStats(&after)
	if ok {
		t.Fatal("devinOverflowFull accepted a file over maxPersisted")
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
		t.Fatalf("the oversized file was read (%d bytes allocated); the size check must come first", n)
	}
}

func TestPostToolDevinEmptyOverflowIgnored(t *testing.T) {
	of := filepath.Join(devinOverflowFixture(t), "empty.txt")
	os.WriteFile(of, nil, 0o644)
	if _, ok := devinOverflowFull(of); ok {
		t.Fatal("devinOverflowFull accepted an empty file")
	}
	if out := runHook(t, devinPayload("make", devinOverflowView(of), map[string]any{"overflow_path": of}), "post-tool"); out != "" {
		t.Fatal("an empty overflow file must leave Devin's result untouched")
	}
}

func TestPostToolDevinOverflowMustBeOwnedByMe(t *testing.T) {
	of := filepath.Join(devinOverflowFixture(t), "content.txt")
	os.WriteFile(of, []byte(manyLines(5000)), 0o644)
	if _, ok := devinOverflowFull(of); !ok {
		t.Fatal("a file the current user owns must be read")
	}
	orig := ownedByMe
	t.Cleanup(func() { ownedByMe = orig })
	ownedByMe = func(os.FileInfo) bool { return false }
	if out := runHook(t, devinPayload("make", devinOverflowView(of), map[string]any{"overflow_path": of}), "post-tool"); out != "" {
		t.Fatal("an overflow file owned by another user must leave Devin's result untouched")
	}
}

// Claude: an oversized or empty spill file is ignored and the hook falls back
// to compressing the payload's own stdout.
func TestPostToolPersistedOver64MBAndEmptyFallBack(t *testing.T) {
	proj := t.TempDir()
	transcript := filepath.Join(proj, "s.jsonl")
	os.WriteFile(transcript, []byte("{}\n"), 0o600)
	dir := filepath.Join(proj, "sess", "tool-results")
	os.MkdirAll(dir, 0o700)
	big := filepath.Join(dir, "big.txt")
	fh, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := fh.Truncate(maxPersisted + 1); err != nil {
		t.Fatal(err)
	}
	fh.Close()
	empty := filepath.Join(dir, "empty.txt")
	os.WriteFile(empty, nil, 0o600)
	head := strings.Repeat("payload head row\n", 3000)
	for name, c := range map[string]struct {
		path string
		size int
	}{
		"over 64 MB":            {big, maxPersisted + 1},
		"over 64 MB, size lies": {big, 1000},
		"empty":                 {empty, 0},
		"empty, size lies":      {empty, 1},
	} {
		if _, ok := persistedFull(map[string]any{"persistedOutputPath": c.path, "persistedOutputSize": float64(c.size)}, transcript); ok {
			t.Errorf("%s: spill file accepted", name)
		}
		store := t.TempDir()
		resp := map[string]any{"stdout": head, "stderr": "", "interrupted": false, "isImage": false, "persistedOutputPath": c.path, "persistedOutputSize": c.size}
		if out := postWith(t, store, resp, transcript); !strings.Contains(out, "updatedToolOutput") || !fullArtifact(t, store, "payload head row") {
			t.Errorf("%s: must fall back to compressing the payload stdout, got %.200q", name, out)
		}
	}
}
