// Package updatefuzz checks with generated edits that gathering again gives the
// same graph as a fresh build. Its own package: internal/app's tests do not
// compile on Windows.
package updatefuzz

import (
	"bytes"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/app"
	"github.com/muthuishere/ctx-optimize/internal/testpin"
)

func TestMain(m *testing.M) {
	cleanup := testpin.Pin()
	code := m.Run()
	cleanup()
	os.Exit(code)
}

// Property: gathering again after edits gives the same graph, byte for byte, as
// gathering the final tree into an empty store.

var fuzzFiles = []string{"a.go", "b.go", "sub/c.go", "d.py", "e.ts", "README.md"}

// fuzzSource is a file body built from pieces that refer to each other across
// files: unique names, names defined twice, imports, headings.
func fuzzSource(file string, picks []byte) string {
	var b strings.Builder
	ext := filepath.Ext(file)
	if ext == ".go" {
		b.WriteString("package p\n")
	}
	if ext == ".ts" {
		b.WriteString("import { Alpha } from \"./a\";\n")
	}
	if ext == ".py" {
		b.WriteString("import os\n")
	}
	names := []string{"Alpha", "Beta", "Gamma", "Delta"}
	seen := map[string]bool{}
	for _, p := range picks {
		name, callee := names[int(p)%4], names[int(p/4)%4]
		switch ext {
		case ".go":
			switch p / 64 {
			case 0, 1:
				if !seen[name] {
					fmt.Fprintf(&b, "func %s() { %s() }\n", name, callee)
				}
			case 2:
				if !seen[name] {
					fmt.Fprintf(&b, "type %s struct{ V int }\n", name)
				}
			default:
				fmt.Fprintf(&b, "func (x T%s) %s() {}\n", callee, name)
			}
			seen[name] = true
		case ".py":
			fmt.Fprintf(&b, "def %s():\n    %s()\n", name, callee)
		case ".ts":
			fmt.Fprintf(&b, "export function %s() { %s(); }\n", name, callee)
		default:
			fmt.Fprintf(&b, "## %s\n\nSee `%s`.\n\n", name, callee)
		}
	}
	return b.String()
}

// editTree applies one edit read from three or more bytes and returns the rest.
func editTree(t *testing.T, repo string, ops []byte) []byte {
	var op [6]byte
	n := copy(op[:], ops)
	file := filepath.Join(repo, filepath.FromSlash(fuzzFiles[int(op[1])%len(fuzzFiles)]))
	switch op[0] % 4 {
	case 0, 1: // write
		os.MkdirAll(filepath.Dir(file), 0o755)
		if err := os.WriteFile(file, []byte(fuzzSource(file, op[2:2+int(op[0]/4)%4+1])), 0o644); err != nil {
			t.Fatal(err)
		}
	case 2: // delete
		os.Remove(file)
	case 3: // rename onto another name of the same language
		to := filepath.Join(repo, "moved"+filepath.Ext(file))
		os.Rename(file, to)
	}
	return ops[n:]
}

func gatherFuzz(t *testing.T, repo, storeDir string) (refused bool) {
	var out, errb bytes.Buffer
	if code := app.Run([]string{"add", repo, "--store", storeDir}, &out, &errb); code != 0 {
		all := out.String() + errb.String()
		if strings.Contains(all, "refusing to shrink") {
			return true // the guard, by design
		}
		t.Fatalf("add failed: %s", all)
	}
	return false
}

func readGraph(t *testing.T, storeDir, repo string) string {
	var all strings.Builder
	for _, f := range []string{"nodes.ndjson", "edges.ndjson"} {
		p := filepath.Join(storeDir, filepath.Base(repo), "graph", f)
		file, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(file)
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&all, "== %s\n%s", f, data)
	}
	return all.String()
}

func FuzzUpdateEqualsFreshBuild(f *testing.F) {
	f.Add([]byte{0, 1, 5, 2, 2, 0, 0, 0, 3, 3, 0, 0, 0, 0}, uint8(1))
	f.Add([]byte{0, 0, 1, 0, 0, 0, 4, 2, 0, 9, 0, 0, 2, 1, 0, 0, 0, 0}, uint8(2))
	f.Add([]byte{8, 5, 1, 6, 11, 0, 3, 0, 0, 0, 0, 0}, uint8(3))
	f.Fuzz(updateEqualsFresh)
}

// TestUpdateEqualsFreshSampled runs the same property on random edit lists
// without Go's fuzzer, whose instrumentation makes the wasm parser so slow that
// few inputs get tried. Sampled, not exhaustive. CTX_OPTIMIZE_TEST_SAMPLES and
// CTX_OPTIMIZE_TEST_SEED widen it.
func TestUpdateEqualsFreshSampled(t *testing.T) {
	samples, seed := 12, int64(1)
	if v, err := strconv.Atoi(os.Getenv("CTX_OPTIMIZE_TEST_SAMPLES")); err == nil {
		samples = v
	}
	if v, err := strconv.Atoi(os.Getenv("CTX_OPTIMIZE_TEST_SEED")); err == nil {
		seed = int64(v)
	}
	skipped := 0
	for i := range samples {
		r := rand.New(rand.NewSource(seed*1_000_000 + int64(i)))
		ops := make([]byte, 6*(1+r.Intn(8)))
		r.Read(ops)
		every := uint8(r.Intn(3))
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			defer func() {
				if t.Skipped() {
					skipped++
				}
				if t.Failed() {
					t.Logf("ops %v every %d", ops, every)
				}
			}()
			updateEqualsFresh(t, ops, every)
		})
		if t.Failed() {
			break
		}
	}
	t.Logf("%d edit lists, %d stopped by the shrink guard", samples, skipped)
	if samples > 0 && skipped*2 > samples {
		t.Fatal("most edit lists never reached the comparison")
	}
}

func updateEqualsFresh(t *testing.T, ops []byte, every uint8) {
	if len(ops) == 0 || len(ops) > 60 {
		t.Skip()
	}
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	os.MkdirAll(repo, 0o755)
	// a base that does not change shape much, so the shrink guard is rare
	for i, name := range []string{"a.go", "b.go", "base.go", "d.py", "README.md"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(fuzzSource(name, []byte{byte(i), byte(i + 5), byte(i + 10)})), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	updated, fresh := filepath.Join(dir, "updated"), filepath.Join(dir, "fresh")
	gatherFuzz(t, repo, updated)
	for edits := 1; len(ops) > 0; edits++ {
		ops = editTree(t, repo, ops)
		if edits%(1+int(every)%3) == 0 || len(ops) == 0 {
			if gatherFuzz(t, repo, updated) {
				t.Skip("shrink guard")
			}
		}
	}
	gatherFuzz(t, repo, fresh)
	if got, want := readGraph(t, updated, repo), readGraph(t, fresh, repo); got != want {
		t.Fatalf("updated and fresh graphs differ\n%s", firstDifference(got, want))
	}
}

func firstDifference(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < len(g) && i < len(w); i++ {
		if g[i] != w[i] {
			return fmt.Sprintf("line %d\n updated: %s\n fresh:   %s", i+1, g[i], w[i])
		}
	}
	return fmt.Sprintf("%d lines updated, %d fresh", len(g), len(w))
}
