package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func bigLog(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		switch i {
		case 36:
			b.WriteString("ERROR: Compilation failed\n")
		case n:
			b.WriteString("Build failed\n")
		default:
			fmt.Fprintf(&b, "step %d\n", i)
		}
	}
	return b.String()
}

// runWithStdin runs the CLI with os.Stdin fed from src.
func runWithStdin(t *testing.T, src string, args ...string) (rc int, stdout, stderr string) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(f, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(f)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = in
	defer func() { os.Stdin = old; in.Close() }()
	var out, errb bytes.Buffer
	rc = Run(args, &out, &errb)
	return rc, out.String(), errb.String()
}

func TestCompressVerbSmallPassesThrough(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	rc, out, _ := runWithStdin(t, "hello\nworld\n", "compress")
	if rc != 0 || out != "hello\nworld\n" {
		t.Fatalf("rc=%d out=%q", rc, out)
	}
}

func TestCompressThenReadLinesRecoversExactly(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	orig := bigLog(1000)
	rc, out, errb := runWithStdin(t, orig, "compress", "--command", "go build ./...", "--exit-code", "1")
	if rc != 0 {
		t.Fatalf("rc=%d err=%s", rc, errb)
	}
	if !strings.Contains(out, "36 | ERROR: Compilation failed") || !strings.Contains(out, "exit status: 1") || len(out) >= len(orig) {
		t.Fatalf("not compressed as expected:\n%s", out)
	}
	var art string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "Original: ") {
			art = strings.TrimPrefix(l, "Original: ")
		}
	}
	if saved, _ := os.ReadFile(art); string(saved) != orig {
		t.Fatal("artifact is not the exact original")
	}
	rc, got, errb := runWithStdin(t, "", "read-lines", art, "--from", "35", "--to", "37")
	if rc != 0 || got != "35 | step 35\n36 | ERROR: Compilation failed\n37 | step 37\n" {
		t.Fatalf("read-lines rc=%d out=%q err=%s", rc, got, errb)
	}
	// Retrieval is never recompressed, even for a range bigger than the threshold.
	_, big, _ := runWithStdin(t, "", "read-lines", art, "--from", "1", "--to", "200")
	if strings.Count(big, "\n") != 200 || strings.Contains(big, "Original:") {
		t.Fatal("read-lines must return the exact range, uncompressed")
	}
}

func TestCompressBypassesCtxOptimizeCommands(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	orig := bigLog(500)
	_, out, _ := runWithStdin(t, orig, "compress", "--command", "ctx-optimize code run - --json")
	if out != orig {
		t.Fatal("a ctx-optimize command's output must pass through unchanged")
	}
}

func TestReadLinesRefusesFilesOutsideArtifacts(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	secret := filepath.Join(t.TempDir(), "s.txt")
	os.WriteFile(secret, []byte("x\n"), 0o600)
	rc, _, errb := runWithStdin(t, "", "read-lines", secret, "--from", "1")
	if rc == 0 || !strings.Contains(errb, "artifact") {
		t.Fatalf("must refuse, rc=%d err=%s", rc, errb)
	}
}

func TestCompressConfigThresholdsAndJSON(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	if rc, _, e := runWithStdin(t, "", "config", "compress.lines", "5"); rc != 0 {
		t.Fatalf("config set: %s", e)
	}
	_, out, _ := runWithStdin(t, "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n", "compress", "--json")
	var r struct {
		Changed  bool
		Artifact string
	}
	// 10 tiny lines compress to something LONGER, so Process keeps the original: no fake saving.
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.Changed {
		t.Fatalf("a preview larger than the input must not replace it: %s", out)
	}
	_, out, _ = runWithStdin(t, strings.Repeat("a long enough line to be worth compressing\n", 60), "compress", "--json")
	if err := json.Unmarshal([]byte(out), &r); err != nil || !r.Changed || r.Artifact == "" {
		t.Fatalf("lowered threshold must compress: %s", out)
	}
	if rc, _, _ := runWithStdin(t, "", "config", "compress.nonsense", "1"); rc == 0 {
		t.Fatal("unknown compress key must be rejected")
	}
}

func TestCompressDoesNotChangeOtherVerbs(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	var out, errb bytes.Buffer
	if rc := Run([]string{"compress", "--bogus"}, &out, &errb); rc != 2 {
		t.Fatalf("unknown flags are still rejected, rc=%d", rc)
	}
	if rc := Run([]string{"version"}, &out, &errb); rc != 0 {
		t.Fatal("version broken")
	}
}
