package app

// B0 and C1 beyond the matrix: what reuse promises that a graph comparison
// alone cannot show (who it linked from, what survives a rewrite, the
// residual's reasons) and the gc verb's liveness rules. Same harness as the
// matrix (worktree_matrix_*_test.go): everything through Run, graphs compared
// to a cold gather in a plain clone.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/extract/code"
	"github.com/muthuishere/ctx-optimize/internal/freshness"
	"github.com/muthuishere/ctx-optimize/internal/gitwt"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// wtmBlock returns the lines of the "== label" block of a multi-module add.
func wtmBlock(out, label string) string {
	var body []string
	in := false
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "== ") {
			in = strings.TrimSpace(strings.TrimPrefix(l, "== ")) == label
			continue
		}
		if in {
			body = append(body, l)
		}
	}
	return strings.Join(body, "\n")
}

func wtmMonorepo(t *testing.T) *wtmWorld {
	t.Helper()
	wtmIsolate(t)
	return wtmBuild(t, wtmFixtureByName("monorepo"))
}

func TestReuseLinksEveryModuleAndSurvivesRegathersOnBothSides(t *testing.T) {
	w := wtmMonorepo(t)
	wt, key, out := w.gatherWT("wt-link", w.head())
	for _, label := range append([]string{"."}, w.fx.modules...) {
		if b := wtmBlock(out, label); !strings.Contains(b, "reused (linked) from") {
			t.Errorf("module %q was not reused by link:\n%s", label, b)
		}
	}
	w.requireSameGraph("reused worktree", wtmGraph(t, w.store, key), w.oracleFor(w.head(), nil).graph)

	// main edited and re-gathered AFTER the worktree was linked: the worktree's
	// store stays byte-identical, and its files no longer share an inode.
	wtSnap := wtmSnap(t, filepath.Join(w.store, key))
	edits := w.edits(w.main)
	wtmApplyEdits(t, w.main, edits)
	w.add(w.main)
	if d := wtmDiffSnap(wtSnap, wtmSnap(t, filepath.Join(w.store, key))); d != "" {
		t.Fatalf("re-gathering main changed the linked worktree's store:\n%s", d)
	}
	rel := filepath.Join(filepath.FromSlash(w.fx.editModule), "graph", "nodes.ndjson")
	if wtmSameFile(t, filepath.Join(w.store, key, rel), filepath.Join(w.mainDir(), rel)) {
		t.Fatalf("%s: main re-gathered this module and must have replaced its inode", rel)
	}
	w.resetMain()

	// and the other way round: the worktree edits and re-gathers, main stays put.
	mainSnap := wtmSnap(t, w.mainDir())
	wtmApplyEdits(t, wt, edits)
	w.add(wt)
	w.requireSameGraph("worktree after its own edit", wtmGraph(t, w.store, key), w.oracleFor(w.head(), edits).graph)
	w.requireMainUntouched(mainSnap, "re-gathering the linked worktree")
}

func TestReuseQueriesNeverTouchTheSourceStore(t *testing.T) {
	w := wtmMonorepo(t)
	wt, key, _ := w.gatherWT("wt-q", w.head())
	snap := wtmSnap(t, w.mainDir())
	label := w.oracleFor(w.head(), nil).label
	if got := wtmBattery(t, wt, w.store, label); got != w.oracleFor(w.head(), nil).battery {
		t.Fatalf("queries over the linked store differ from the cold store:\n%s", wtmFirstDiff(got, w.oracleFor(w.head(), nil).battery))
	}
	w.fresh(wt)
	wtmRun("status", "--path", wt, "--store", w.store)
	w.requireMainUntouched(snap, "queries against a linked worktree store")
	// usage and friends are written, but into the worktree's own files
	err := filepath.WalkDir(filepath.Join(w.store, key), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(filepath.Join(w.store, key), p)
		rel = filepath.ToSlash(rel)
		if strings.HasSuffix(rel, "graph/nodes.ndjson") || strings.HasSuffix(rel, "graph/edges.ndjson") || strings.Contains(rel, "graph/index/") {
			return nil
		}
		fi, _ := d.Info()
		if n := wtmNlink(fi); n > 1 {
			t.Errorf("%s has %d links after queries", rel, n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestReuseFallsBackToASiblingWorktreeWhenMainWasDirty(t *testing.T) {
	w := wtmMonorepo(t)
	_, keyA, _ := w.gatherWT("wt-a", w.head())
	// main's edited module is recorded NOT clean from now on
	wtmApplyEdits(t, w.main, w.edits(w.main))
	w.add(w.main)
	wtB := w.worktree("wt-b", w.head(), false)
	out := w.gather(wtB)
	edited := wtmBlock(out, w.fx.editModule)
	if want := "reused (linked) from " + filepath.Join(w.store, keyA, filepath.FromSlash(w.fx.editModule)); !strings.Contains(edited, want) {
		t.Fatalf("the module main left dirty must come from the clean sibling worktree:\nwant %q in\n%s", want, edited)
	}
	for _, m := range w.fx.modules {
		if m == w.fx.editModule || m == "py" {
			continue
		}
		if b := wtmBlock(out, m); !strings.Contains(b, "reused (linked) from "+filepath.Join(w.mainDir(), filepath.FromSlash(m))) {
			t.Errorf("module %s is clean in main and must be taken from main:\n%s", m, b)
		}
	}
	w.resetMain()
}

func TestReuseCopiedStoresAreCompleteAfterTheHistoryLane(t *testing.T) {
	w := wtmMonorepo(t)
	_, key, out := w.gatherWT("wt-copy", w.base())
	if b := wtmBlock(out, "py"); !strings.Contains(b, "reused (copied) from") || strings.Contains(b, "LANE FAILED") {
		t.Fatalf("py has the same tree at c1 and head: expected a copy plus a history refresh:\n%s", b)
	}
	for _, m := range w.fx.touched {
		if b := wtmBlock(out, m); strings.Contains(b, "reused") {
			t.Errorf("module %s differs between the commits and must not be reused:\n%s", m, b)
		}
	}
	w.requireSameGraph("worktree at c1", wtmGraph(t, w.store, key), w.oracleFor(w.base(), nil).graph)
	for _, m := range append([]string{""}, w.fx.modules...) {
		s := store.Handle(w.store, filepath.ToSlash(filepath.Join(key, m)))
		if !s.IndexCurrent() {
			t.Errorf("store %q: the lookup index is not current after reuse", m)
		}
		srcs, _ := s.Sources()
		if len(srcs) != 1 {
			t.Fatalf("store %q: want exactly this checkout's record, got %v", m, srcs)
		}
		if srcs[0].HistoryStale || srcs[0].Head != w.base() {
			t.Errorf("store %q: record after the history lane = %+v, want head %s and no stale flag", m, srcs[0], w.base())
		}
	}
	// a second run has nothing to do
	if again := w.gather(filepath.Join(w.root, "wt-copy")); strings.Contains(again, "reused") {
		t.Errorf("second gather reused again:\n%s", again)
	}
}

func TestForceNeverSeeds(t *testing.T) {
	w := wtmMonorepo(t)
	wt := w.worktree("wt-force", w.head(), false)
	out := wtmOK(t, "add", wt, "--path", wt, "--store", w.store, "--force")
	if strings.Contains(out, "reused") {
		t.Fatalf("add --force asks for a rebuild and must not seed:\n%s", out)
	}
}

// A graph gathered without the repo's adapter scripts lacks their nodes: a
// gather that runs them must not start from it.
func TestReuseRefusesASourceThatSkippedAdapters(t *testing.T) {
	w := wtmMonorepo(t)
	st := store.Handle(w.store, w.mainKey()+"/svc/api")
	srcs, err := st.Sources()
	if err != nil || len(srcs) != 1 {
		t.Fatalf("sources = %v, %v", srcs, err)
	}
	srcs[0].AdaptersSkipped = true
	b, _ := json.MarshalIndent(srcs, "", "  ")
	if err := os.WriteFile(filepath.Join(st.Dir, "source.json"), append(b, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	_, key, out := w.gatherWT("wt-adapters", w.head())
	if strings.Contains(wtmBlock(out, "svc/api"), "reused") {
		t.Fatalf("svc/api's source skipped adapters and must not be reused:\n%s", wtmBlock(out, "svc/api"))
	}
	if !strings.Contains(wtmBlock(out, "web"), "reused (linked)") {
		t.Fatalf("an untouched module is still reused:\n%s", wtmBlock(out, "web"))
	}
	w.requireSameGraph("worktree", wtmGraph(t, w.store, key), w.oracleFor(w.head(), nil).graph)
}

func TestReuseRecordsCleanSourcesOnly(t *testing.T) {
	w := wtmMonorepo(t)
	srcs, err := store.Handle(w.store, w.mainKey()+"/svc/api").Sources()
	if err != nil || len(srcs) != 1 {
		t.Fatalf("main's svc/api sources = %v, %v", srcs, err)
	}
	s := srcs[0]
	if !s.Clean || s.InputsSig == "" || s.ScopeSig == "" || s.Tool == "" || s.HistoryStale {
		t.Fatalf("a clean gather must record what reuse is judged on: %+v", s)
	}
	wtmApplyEdits(t, w.main, w.edits(w.main))
	w.add(w.main)
	srcs, _ = store.Handle(w.store, w.mainKey()+"/svc/api").Sources()
	if srcs[0].Clean {
		t.Fatal("a gather over an uncommitted edit must record the module as not clean")
	}
	w.resetMain()
}

// ---- the residual ----

func wtmResidualFixture() *wtmFixture {
	files := map[string]string{
		"main.go":      genGo("main", "RootMain", 2),
		"svc/a/go.mod": "module example.com/res/a\n\ngo 1.22\n",
		"svc/a/a.go":   genGo("a", "A", 3),
		"svc/b/go.mod": "module example.com/res/b\n\ngo 1.22\n",
		"svc/b/b.go":   genGo("b", "B", 3),
	}
	for i := 0; i < 20; i++ {
		files["big/f"+string(rune('a'+i))+".go"] = genGo("big", "Big"+string(rune('A'+i)), 4)
	}
	return &wtmFixture{
		name: "residual", dirName: "resid", scan: true, files: files,
		later:   []map[string]string{{"svc/a/a.go": genGo("a", "A", 4)}},
		modules: []string{"svc/a", "svc/b"}, touched: []string{"svc/a"},
		editFile: "svc/a/a.go", editAppend: "\nfunc EditedProbe() { A0() }\n", editModule: "svc/a",
		ignoreRule: "tmpgen/",
	}
}

// declareModule appends {"path": p} to the main checkout's modules[] (uncommitted).
func declareModule(t *testing.T, dir, p string) {
	t.Helper()
	cfgPath := filepath.Join(dir, ".ctxoptimize", "config.json")
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	mods, _ := cfg["modules"].([]any)
	cfg["modules"] = append(mods, map[string]any{"path": p})
	nb, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(cfgPath, append(nb, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func rootNodeCount(t *testing.T, w *wtmWorld) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(w.mainDir(), "graph", "nodes.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(b), "\n")
}

// The reason the residual is allowed past the shrink guard: declaring a module
// moves most of the root's nodes into it, and that is not a broken run.
func TestResidualMayShrinkPastTheGuardWhenAModuleIsDeclared(t *testing.T) {
	wtmIsolate(t)
	w := wtmBuild(t, wtmResidualFixture())
	before := rootNodeCount(t, w)
	declareModule(t, w.main, "big")
	out, code := wtmRun("add", "--path", w.main, "--store", w.store)
	if code != 0 || strings.Contains(out, "refusing to shrink") {
		t.Fatalf("declaring a module that holds most of the root's code must not be refused (exit %d):\n%s", code, out)
	}
	if after := rootNodeCount(t, w); after*2 >= before {
		t.Fatalf("fixture error: the root store went from %d to %d nodes, the guard would not have fired", before, after)
	}
}

// What the old unconditional force hid: a changed module list must re-gather
// the residual even when its tree signature did not move, and an unchanged
// residual must now short-circuit. (The config file is part of the residual's
// tree, so the test rewrites it with the same size and mtime: only the module
// list differs.)
func TestResidualFollowsTheModuleListAndShortCircuitsOtherwise(t *testing.T) {
	wtmIsolate(t)
	w := wtmBuild(t, wtmResidualFixture())
	cfgPath := filepath.Join(w.main, ".ctxoptimize", "config.json")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	baseMods, _ := cfg["modules"].([]any)
	marshal := func(mods []any) []byte {
		cfg["modules"] = mods
		b, _ := json.MarshalIndent(cfg, "", "  ")
		return append(b, '\n')
	}
	plain := marshal(baseMods)
	// a module whose only content the .gitignore hides: the residual's files are identical
	wtmWrite(t, w.main, "ghost/tmpgen/x.go", "package x\n")
	withGhost := marshal(append(append([]any{}, baseMods...), map[string]any{"path": "ghost"}))
	padded := append(append([]byte{}, plain...), []byte(strings.Repeat(" ", len(withGhost)-len(plain)))...)
	fixed := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	write := func(b []byte) {
		if err := os.WriteFile(cfgPath, b, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(cfgPath, fixed, fixed); err != nil {
			t.Fatal(err)
		}
	}
	write(padded)
	wtmOK(t, "add", "--path", w.main, "--store", w.store)
	if out := wtmOK(t, "add", "--path", w.main, "--store", w.store); !strings.Contains(wtmBlock(out, "."), wtmUnchangedMarker) {
		t.Fatalf("an unchanged residual must short-circuit:\n%s", out)
	}
	write(withGhost)
	out := wtmOK(t, "add", "--path", w.main, "--store", w.store)
	if strings.Contains(wtmBlock(out, "."), wtmUnchangedMarker) {
		t.Fatalf("the module list changed, the residual must re-gather:\n%s", out)
	}
	if out := wtmOK(t, "add", "--path", w.main, "--store", w.store); !strings.Contains(wtmBlock(out, "."), wtmUnchangedMarker) {
		t.Fatalf("and then be unchanged again:\n%s", out)
	}
}

// ---- gc ----

func TestStoreGCRemovedMovedAndLockedWorktrees(t *testing.T) {
	w := wtmMonorepo(t)
	wtGone, keyGone, _ := w.gatherWT("wt-rm", w.head())
	wtMoved, keyMoved, _ := w.gatherWT("wt-mv", w.head())
	wtLocked, keyLocked, _ := w.gatherWT("wt-lk", w.head())
	_, keyLive, _ := w.gatherWT("wt-live", w.head())

	// rm -rf without telling git: still registered, but its .git file is gone
	if err := os.RemoveAll(wtGone); err != nil {
		t.Fatal(err)
	}
	// moved through git: recorded path gone, worktree alive elsewhere
	moved := filepath.Join(w.root, "wt-mv-moved")
	wtmGit(t, w.main, "worktree", "move", wtMoved, moved)
	// locked: its checkout is on a drive that is not mounted right now
	wtmGit(t, w.main, "worktree", "lock", wtLocked)
	if err := os.RemoveAll(wtLocked); err != nil {
		t.Fatal(err)
	}

	mainSnap := wtmSnap(t, w.mainDir())
	out, code := wtmStoreGC(w, false)
	if code != 0 || !wtmMentions(out, keyGone) {
		t.Fatalf("gc must list the rm -rf'd worktree's store %q (exit %d):\n%s", keyGone, code, out)
	}
	for _, k := range []string{keyMoved, keyLocked, keyLive, w.mainKey()} {
		if wtmMentions(out, k) {
			t.Errorf("gc named %q, which is live:\n%s", k, out)
		}
	}
	if !strings.Contains(out, "dry run") {
		t.Errorf("a dry run says so:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(w.store, keyGone)); err != nil {
		t.Fatalf("dry run deleted the store: %v", err)
	}

	// up in main prints one line about THIS repo's orphans and deletes nothing
	up := wtmOK(t, "up", "--path", w.main, "--store", w.store)
	if !strings.Contains(up, "1 orphaned worktree store(s)") || !strings.Contains(up, "store gc") {
		t.Fatalf("up must mention the orphaned store and the gc command:\n%s", up)
	}
	if _, err := os.Stat(filepath.Join(w.store, keyGone)); err != nil {
		t.Fatalf("up deleted a store: %v", err)
	}

	if out, code = wtmStoreGC(w, true); code != 0 || !strings.Contains(out, "deleted 1 of 1") {
		t.Fatalf("gc --yes (exit %d):\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(w.store, keyGone)); !os.IsNotExist(err) {
		t.Fatalf("gc --yes left the store (err %v)", err)
	}
	for _, k := range []string{keyMoved, keyLocked, keyLive} {
		if _, err := os.Stat(filepath.Join(w.store, k)); err != nil {
			t.Errorf("gc --yes removed the live store %q: %v", k, err)
		}
	}
	w.requireMainUntouched(mainSnap, "store gc --yes")
	if b, _ := os.ReadFile(filepath.Join(w.store, "audit.ndjson")); !strings.Contains(string(b), "store.gc") || !strings.Contains(string(b), keyGone) {
		t.Fatalf("the delete must be audited:\n%s", b)
	}
	if out, _ = wtmStoreGC(w, false); !strings.Contains(out, "no orphaned worktree stores") {
		t.Fatalf("second gc:\n%s", out)
	}
	// the hint is gone too
	if up := wtmOK(t, "up", "--path", w.main, "--store", w.store); strings.Contains(up, "orphaned") {
		t.Fatalf("up still mentions orphans:\n%s", up)
	}
}

func TestStoreGCNeverLooksAtAMainStoreOrOtherReposWorktrees(t *testing.T) {
	wtmIsolate(t)
	root := t.TempDir()
	// a main store whose checkout is gone, and a lookalike with a record that no longer exists
	for _, key := range []string{"gone-main", "other--wt-x"} {
		st, err := store.Open(root, key)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.RecordSource(freshness.Source{Path: filepath.Join(root, "no-such-checkout", key)}); err != nil {
			t.Fatal(err)
		}
	}
	out, code := wtmRun("store", "gc", "--store", root)
	if code != 0 || wtmMentions(out, "gone-main") {
		t.Fatalf("a main store is never gc's business (exit %d):\n%s", code, out)
	}
	if !wtmMentions(out, "other--wt-x") {
		t.Fatalf("a worktree store with no live checkout is listed:\n%s", out)
	}
	// a store with no recorded checkout at all cannot be judged
	if _, err := store.Open(root, "blank--wt-y"); err != nil {
		t.Fatal(err)
	}
	if out, _ = wtmRun("store", "gc", "--store", root); wtmMentions(out, "blank--wt-y") {
		t.Fatalf("a store that says nothing about its checkout must not be listed:\n%s", out)
	}
}

// ---- units ----

func TestTaskScopeTouches(t *testing.T) {
	mod := taskScope{dirs: []string{"svc/api"}}
	root := taskScope{dirs: []string{"."}, excl: []string{"svc/api", "web"}}
	cases := []struct {
		sc    taskScope
		paths []string
		want  bool
	}{
		{mod, []string{"svc/api/a.go"}, true},
		{mod, []string{"svc/apix/a.go"}, false},
		{mod, []string{"web/x.ts"}, false},
		{mod, []string{"svc/"}, true}, // an untracked directory that contains the module
		{mod, []string{"svc/api/new/"}, true},
		{root, []string{"main.go"}, true},
		{root, []string{"svc/api/a.go"}, false}, // inside an excluded module
		{root, []string{"svc/other/a.go"}, true},
		{root, []string{"web/"}, false},
	}
	for _, c := range cases {
		if got := c.sc.touches(c.paths); got != c.want {
			t.Errorf("%+v touches %v = %v, want %v", c.sc, c.paths, got, c.want)
		}
	}
}

func TestScopeSignatureIsRelativeAndOrderFree(t *testing.T) {
	a := scopeSignature("/x/repo", []string{"/x/repo"}, []string{"/x/repo/b", "/x/repo/a"})
	b := scopeSignature("/y/wt", []string{"/y/wt"}, []string{"/y/wt/a", "/y/wt/b"})
	if a != b {
		t.Fatalf("same scope in two checkouts must hash the same: %s vs %s", a, b)
	}
	if a == scopeSignature("/x/repo", []string{"/x/repo"}, []string{"/x/repo/a"}) {
		t.Fatal("a different exclude list must change the signature")
	}
}

func TestReuseKeysAreExactToTheWorktree(t *testing.T) {
	in := gitwt.Info{Linked: true, ID: "feat-x"}
	base, rest, ok := reuseKeys("mono--wt-feat-x/svc/api", in)
	if !ok || base != "mono" || rest != "/svc/api" {
		t.Fatalf("reuseKeys = %q %q %v", base, rest, ok)
	}
	if _, _, ok := reuseKeys("mono--wt-other/svc", in); ok {
		t.Fatal("another worktree's key is not this worktree's")
	}
	if _, _, ok := reuseKeys("mono/svc", in); ok {
		t.Fatal("a main store key is not a worktree key")
	}
}

// A worktree on another branch cannot take a sibling's graph, but it reads the
// sibling's per-file extractions for every file the two share.
func TestDifferentBranchReadsTheSiblingsExtractions(t *testing.T) {
	w := wtmMonorepo(t)
	wt := w.worktree("wt-branch", w.head(), false)
	edits := w.edits(wt)
	wtmApplyEdits(t, wt, edits)
	mod := filepath.FromSlash(w.fx.editModule)
	mainKey := filepath.Join(filepath.Base(w.mainDir()), mod)
	key := filepath.Base(w.mainDir()) + wtSuffix(gitwt.Find(wt))
	s := store.Handle(w.store, filepath.Join(key, mod))
	g := &gatherCtx{storeRoot: w.store, storeKey: filepath.ToSlash(filepath.Join(key, mod)), view: newCheckoutView(wt)}
	want := store.Handle(w.store, filepath.ToSlash(mainKey)).IndexFile(code.CacheName)
	if got := g.siblingFiles(s, filepath.Join(wt, mod), code.CacheName); len(got) == 0 || got[0] != want {
		t.Fatalf("siblings = %v, want %s first", got, want)
	}
	before, err := os.ReadFile(want)
	if err != nil {
		t.Fatal(err)
	}
	w.gather(wt)
	w.requireSameGraph("edited worktree", wtmGraph(t, w.store, key), w.oracleFor(w.head(), edits).graph)
	if after, _ := os.ReadFile(want); string(after) != string(before) {
		t.Fatal("gathering the worktree changed the sibling's cache")
	}
	if got := g.siblingFiles(s, filepath.Join(wt, mod), code.CacheName); got != nil {
		t.Fatalf("a store with its own cache asked for %v", got)
	}
}
