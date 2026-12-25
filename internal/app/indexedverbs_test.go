package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/store"
)

func write(t *testing.T, root, name, body string) {
	t.Helper()
	p := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Every lookup verb must print the same with the index and without it, from the
// repo root of a multi-module config, from inside a module, and in a plain repo.
func TestIndexedVerbsMatchFullLoad(t *testing.T) {
	names := []string{"Run", "Help", "help", "Store.Merge", "Merge", "merge", "Store::Merge", "Merge()", "pkg.Store.Merge", "Load", "Twice", "twice",
		"api/main.go", "main.go", "api/main.go::Run", "lib/store.go::Store.Merge", "Nowhere", "Hepl", "run the store", "guide", "é", "API_TOKEN", "fmt"}
	var asks [][]string
	for _, n := range names {
		for _, v := range []string{"card", "affected", "change-plan", "query"} {
			asks = append(asks, []string{v, n}, []string{v, n, "--json"})
			if v != "query" {
				asks = append(asks, []string{v, n, "--include-ambiguous"}, []string{v, n, "--fuzzy"}, []string{v, n, "--root"})
			}
		}
		asks = append(asks, []string{"affected", n, "--kind", "function"}, []string{"query", n, "--kind", "function"}, []string{"affected", n, "--ndjson"},
			[]string{"query", n, "--root"}, []string{"query", n, "--modules", "lib"})
	}
	for _, multi := range []bool{false, true} {
		root, st := t.TempDir(), t.TempDir()
		t.Setenv("CTX_OPTIMIZE_STORE", st)
		write(t, root, "api/go.mod", "module example.com/api\n\ngo 1.22\n")
		write(t, root, "api/main.go", "package main\n\nimport \"fmt\"\n\nfunc main() { Run() }\n\n// Run starts it.\nfunc Run() { Help(); fmt.Println(os.Getenv(\"API_TOKEN\")) }\n\nfunc Help() {}\n\nfunc Twice() {}\n")
		write(t, root, "api/main_test.go", "package main\n\nfunc TestRun() { Run() }\n")
		write(t, root, "lib/go.mod", "module example.com/lib\n\ngo 1.22\n")
		write(t, root, "lib/store.go", "package lib\n\ntype Store struct{}\n\nfunc (s *Store) Merge() { s.Load() }\n\nfunc (s *Store) Load() {}\n\nfunc Twice() {}\n\nfunc Use(x any) { x.Merge() }\n")
		write(t, root, "docs/guide.md", "# Guide\n\n## Run the store\n\nmerge things\n")
		run := func(args ...string) string {
			var out, errb bytes.Buffer
			code := Run(args, &out, &errb)
			return out.String() + "\n--stderr--\n" + errb.String() + "\n" + string(rune('0'+code))
		}
		if multi {
			if got := run("init", "--scan", "--yes", "--path", root); !strings.HasSuffix(got, "0") {
				t.Fatal(got)
			}
		}
		if got := run("add", root, "--path", root); !strings.HasSuffix(got, "0") {
			t.Fatal(got)
		}
		var dirs []string // of the indexes
		err := filepath.WalkDir(st, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() && filepath.Base(p) == "index" {
				dirs = append(dirs, p)
			}
			return err
		})
		if want := map[bool]int{false: 1, true: 3}[multi]; err != nil || len(dirs) != want {
			t.Fatalf("multi=%v: %d indexes, want %d (%v)", multi, len(dirs), want, err)
		}
		from := []string{root}
		if multi {
			from = append(from, filepath.Join(root, "api"), filepath.Join(root, "lib"))
		}
		ask := func() map[string]string {
			got := map[string]string{}
			for _, p := range from {
				for _, a := range asks {
					got[p+" "+strings.Join(a, " ")] = run(append(append([]string{}, a...), "--path", p)...)
				}
			}
			return got
		}
		withIndex := ask()
		// The comparison means nothing unless the index answers.
		f := parseFlags([]string{"Merge", "--path", root})
		l, ok := locate(f)
		if !ok || l.found == nil || l.via != "member-name" {
			t.Fatalf("multi=%v: the index did not resolve a member name (ok=%v)", multi, ok)
		}
		l.Close()
		for _, d := range dirs {
			if err := os.RemoveAll(d); err != nil {
				t.Fatal(err)
			}
		}
		if _, ok := locate(f); ok {
			t.Fatal("answered from an index that is gone")
		}
		for k, want := range ask() {
			if withIndex[k] != want {
				t.Errorf("multi=%v %s\n full  %s\n index %s", multi, k, want, withIndex[k])
			}
		}
	}
}

// A store indexed by an older binary gets the new index from a gather that has
// nothing else to do.
func TestUnchangedGatherRepairsIndex(t *testing.T) {
	root, st := t.TempDir(), t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", st)
	write(t, root, "a.go", "package a\n\nfunc A() {}\n")
	add := func() string {
		var out, errb bytes.Buffer
		if code := Run([]string{"add", root, "--path", root}, &out, &errb); code != 0 {
			t.Fatal(out.String() + errb.String())
		}
		return out.String()
	}
	add()
	s := store.Handle(st, filepath.Base(root))
	if err := os.Remove(s.IndexFile("words.idx")); err != nil {
		t.Fatal(err)
	}
	if s.IndexCurrent() {
		t.Fatal("an index without its word file is not current")
	}
	if got := add(); !strings.Contains(got, "unchanged") {
		t.Fatalf("the tree did not change: %s", got)
	}
	if !s.IndexCurrent() {
		t.Fatal("the index was left behind")
	}
}
