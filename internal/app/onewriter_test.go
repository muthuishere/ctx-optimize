package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/store"
	"github.com/muthuishere/ctx-optimize/internal/storecap"
)

// realRun is one real ctx-optimize process (this test binary as the CLI).
func realRun(t *testing.T, storeRoot string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), "CTXO_PIPE_HELPER=1", "CTX_OPTIMIZE_STORE="+storeRoot)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

// twice runs the same command in two processes at once and fails on any error
// either of them prints.
func twice(t *testing.T, storeRoot string, between func(), args ...string) {
	t.Helper()
	type res struct {
		out string
		err error
	}
	done := make(chan res, 2)
	run := func() {
		out, err := realRun(t, storeRoot, args...)
		done <- res{out, err}
	}
	go run()
	between()
	go run()
	for range 2 {
		r := <-done
		low := strings.ToLower(r.out)
		if r.err != nil || strings.Contains(low, "error") || strings.Contains(low, "failed") ||
			strings.Contains(low, "warning") || strings.Contains(low, "not rebuilt") || strings.Contains(low, "panic") {
			t.Errorf("update failed: %v\n%s", r.err, r.out)
		}
	}
}

// goFile is a file whose size and symbols depend on v.
func goFile(pkg string, i, v int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n\nfunc Base%d() {}\n", pkg, i)
	for k := range 40 + (v+i)%7 {
		fmt.Fprintf(&b, "\n// F%d_%d does a step.\nfunc F%d_%d() { Base%d() }\n", i, k, i, k, i)
	}
	return b.String()
}

// graphsOf is every graph file of a store root, by store-relative path.
func graphsOf(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.Contains(d.Name(), ".tmp") {
			t.Errorf("temp file left behind: %s", p)
		}
		if n := d.Name(); n == "nodes.ndjson" || n == "edges.ndjson" {
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			rel, _ := filepath.Rel(root, p)
			out[filepath.ToSlash(rel)] = string(data)
		}
		return nil
	})
	return out
}

// torn checks what must hold between any two updates: the manifest describes
// the graph files, and no edge of the code graph points at a node that is gone.
func torn(t *testing.T, root string) {
	t.Helper()
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "manifest.json" {
			return nil
		}
		s := &store.Store{Dir: filepath.Dir(p)}
		m, err := s.Manifest()
		if err != nil {
			t.Errorf("manifest: %v", err)
			return nil
		}
		nodes, nerr := s.Nodes()
		edges, eerr := s.Edges()
		if nerr != nil || eerr != nil {
			t.Errorf("graph unreadable: %v %v", nerr, eerr)
			return nil
		}
		for _, f := range []string{"graph/nodes.ndjson", "graph/edges.ndjson"} {
			if e, ok := m.Files[f]; ok {
				if fi, err := os.Stat(filepath.Join(s.Dir, filepath.FromSlash(f))); err != nil || fi.Size() != e.Size {
					t.Errorf("%s: manifest says %d bytes, the file differs", f, e.Size)
				}
			}
		}
		ids := map[string]bool{}
		for _, n := range nodes {
			ids[n.ID] = true
		}
		for _, e := range edges {
			if e.Relation == "contains" && (!ids[e.Source] || !ids[e.Target]) {
				t.Errorf("torn graph: edge %s -> %s without its node", e.Source, e.Target)
				return nil
			}
		}
		return nil
	})
}

func sameAsCleanBuild(t *testing.T, got, repo string) {
	t.Helper()
	clean := t.TempDir()
	if out, err := realRun(t, clean, "add", repo); err != nil {
		t.Fatalf("clean build: %v\n%s", err, out)
	}
	a, b := graphsOf(t, got), graphsOf(t, clean)
	if len(a) != len(b) || len(a) == 0 {
		t.Fatalf("%d graph files, a clean build has %d", len(a), len(b))
	}
	for p, data := range b {
		if a[p] != data {
			t.Errorf("%s differs from a clean build (%d bytes, want %d)", p, len(a[p]), len(data))
		}
	}
}

// Two real processes update one store many times while the tree changes: the
// graph ends equal to one clean build, nobody prints an error, nothing is left.
func TestTwoProcessesOneStore(t *testing.T) {
	repo, root := t.TempDir(), t.TempDir()
	const files = 12
	change := func(i, v int) {
		p := filepath.Join(repo, fmt.Sprintf("f%d.go", i))
		if err := os.WriteFile(p, []byte(goFile("p", i, v)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i := range files {
		change(i, 0)
	}
	for round := 1; round <= 25 && !t.Failed(); round++ {
		change(round%files, round)
		twice(t, root, func() {
			time.Sleep(time.Duration(round%5) * 3 * time.Millisecond)
			change((round+5)%files, round+3)
		}, "add", repo)
		torn(t, root)
	}
	if out, err := realRun(t, root, "add", repo); err != nil {
		t.Fatalf("last update: %v\n%s", err, out)
	}
	sameAsCleanBuild(t, root, repo)
}

// A multi-module update (many stores at once, then the root store), twice at once.
func TestTwoProcessesMultiModule(t *testing.T) {
	repo, root := fakeMonorepo(t), t.TempDir()
	if out, err := realRun(t, root, "init", "--scan", "--yes", "--path", repo); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	for round := range 10 {
		for _, dir := range []string{"services/api", "services/worker", "services/api/plugin"} {
			p := filepath.Join(repo, filepath.FromSlash(dir), "gen.go")
			if err := os.WriteFile(p, []byte(goFile(filepath.Base(dir), 1, round)), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		twice(t, root, func() {}, "add", repo)
		torn(t, root)
		if t.Failed() {
			return
		}
	}
	if out, err := realRun(t, root, "add", repo); err != nil {
		t.Fatalf("last update: %v\n%s", err, out)
	}
	clean := t.TempDir()
	if out, err := realRun(t, clean, "add", repo); err != nil {
		t.Fatalf("clean build: %v\n%s", err, out)
	}
	a, b := graphsOf(t, root), graphsOf(t, clean)
	for p, data := range b {
		if a[p] != data {
			t.Errorf("%s differs from a clean build", p)
		}
	}
}

// An update that another update passed (here: one run from its own adapter,
// between its first read and its commit) does not call the store unchanged.
func TestOvertakenUpdateDoesNotVouch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the adapter is a shell script")
	}
	repo, root, flag := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "once")
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	t.Setenv("CTXO_BIN", os.Args[0])
	t.Setenv("CTXO_ONCE", flag)
	writeRepoAt(t, repo, map[string]string{
		"a.go":                     "package a\n\nfunc Real() {}\n",
		".ctxoptimize/config.json": `{"name":"over"}`,
		".ctxoptimize/adapters/over.sh": `if [ ! -e "$CTXO_ONCE" ]; then
  : > "$CTXO_ONCE"
  printf '\nfunc Later() {}\n' >> a.go
  CTXO_PIPE_HELPER=1 "$CTXO_BIN" add . --no-adapters >&2 || exit 1
fi
echo '{"producer":"adapter:over","nodes":[{"id":"x://over","label":"over","kind":"concept","file_type":"document","source":"x://over"}],"edges":[]}'
`,
	})
	runCLI(t, 0, "add", repo)
	data, err := os.ReadFile(filepath.Join(root, "over", "source.json"))
	if err != nil {
		t.Fatal(err)
	}
	var recs []struct {
		TreeSig string `json:"tree_sig"`
		Clean   bool   `json:"clean"`
	}
	if err := json.Unmarshal(data, &recs); err != nil || len(recs) != 1 {
		t.Fatalf("%v: %s", err, data)
	}
	if recs[0].TreeSig != "" || recs[0].Clean {
		t.Fatalf("an overtaken update vouched for the store: %s", data)
	}
	out, _ := runCLI(t, 0, "add", repo)
	if strings.Contains(out, "unchanged — source tree matches") {
		t.Fatalf("the next update did not look again:\n%s", out)
	}
	if nodes, _ := runCLI(t, 0, "nodes", "--path", repo, "--json"); !strings.Contains(nodes, "Later") {
		t.Fatalf("the newest symbol is missing:\n%s", nodes)
	}
}

// A store root far over the limit, left by an older version: the update works,
// the notice comes first, nothing goes for an hour after it, the repo in use stays.
func TestStoreFarOverTheLimit(t *testing.T) {
	root, repo := t.TempDir(), t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	t.Setenv("CTX_OPTIMIZE_CACHE_DIR", t.TempDir())
	fakeDisk(t, 1<<28) // 256 MB disk: the default limit is about 13 MB
	writeRepoAt(t, repo, map[string]string{"a.go": "package a\n\nfunc Real() {}\n", ".ctxoptimize/config.json": `{"name":"inuse"}`})
	runCLI(t, 0, "add", repo)
	var big []string
	old := time.Now().Add(-96 * time.Hour)
	for _, key := range []string{"one", "two", "three"} {
		p := filepath.Join(root, key, "graph", "nodes.ndjson")
		mkTestStore(t, root, key, 1, 96*time.Hour)
		if err := os.Truncate(p, 200<<20); err != nil { // sparse: no real disk
			t.Fatal(err)
		}
		os.Chtimes(p, old, old)
		big = append(big, p)
	}
	kept := filepath.Join(root, "inuse", "graph", "nodes.ndjson")
	all := func(when string) {
		t.Helper()
		for _, p := range append(big, kept) {
			if !has(p) {
				t.Fatalf("%s: %s was deleted", when, p)
			}
		}
	}
	clean := func() string {
		t.Helper()
		var out bytes.Buffer
		if err := cmdStoreClean([]string{"--path", repo}, &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	writeRepoAt(t, repo, map[string]string{"b.go": "package a\n\nfunc Second() {}\n"})
	runCLI(t, 0, "add", repo)
	all("after an update")
	clean() // the first check only leaves the notice
	all("first check")
	out, _ := runCLI(t, 0, "add", repo)
	if !strings.Contains(out, "Nothing was deleted") {
		t.Fatalf("no notice:\n%s", out)
	}
	clean()
	all("within an hour of the notice")
	shown := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(filepath.Join(root, storecap.NoticedName), shown, shown); err != nil {
		t.Fatal(err)
	}
	clean()
	if !has(kept) {
		t.Fatal("the repo in use was deleted")
	}
	if has(big[0]) && has(big[1]) && has(big[2]) {
		t.Fatal("an hour after the notice the old stores should go")
	}
}
