package app

// Worktree-aware store identity: the cases the matrix does not table
// (openspec/changes/2026-11-29-worktree-aware-store: A1, A1b, A1c, A2 and the
// remote key). Same helpers, same rules: everything through Run, explicit
// --store, nothing under the real home.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/freshness"
	"github.com/muthuishere/ctx-optimize/internal/project"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// A1b: status, fresh, save-result and the read verbs all resolve the store
// the way add/up/query do, from a subdirectory too; a read never creates a
// store dir.
func TestWorktreeIdentityOneResolutionForEveryVerb(t *testing.T) {
	wtmIsolate(t)
	w := wtmBuild(t, wtmFixtureByName("go-single"))
	before := wtmTopDirs(t, w.store)
	wt := w.worktree("wt-verbs", w.head(), false)
	w.gather(wt)
	key := w.ownKey(before)
	sub := filepath.Join(wt, "util")

	for _, dir := range []string{wt, sub} {
		st := wtmOK(t, "status", "--path", dir, "--store", w.store)
		if !strings.Contains(st, filepath.Join(w.store, key)) {
			t.Fatalf("status --path %s must name the worktree's store %s:\n%s", dir, key, st)
		}
		if out, code := wtmRun("fresh", "--path", dir, "--store", w.store); code != 0 {
			t.Fatalf("fresh --path %s: exit %d: %s", dir, code, out)
		}
	}
	// status from a subdirectory of MAIN lands on main's store, not on one named after the subdirectory.
	st := wtmOK(t, "status", "--path", filepath.Join(w.main, "util"), "--store", w.store)
	if !strings.Contains(st, w.mainDir()) {
		t.Fatalf("status from a subdirectory must read the root store %s:\n%s", w.mainDir(), st)
	}
	// save-result writes into the worktree's store, never into main's.
	snap := wtmSnap(t, w.mainDir())
	wtmOK(t, "save-result", "--question", "q", "--answer", "a", "--path", sub, "--store", w.store)
	if _, err := os.Stat(filepath.Join(w.store, key, "memory", "results.ndjson")); err != nil {
		t.Fatalf("save-result from the worktree must land in %s: %v", key, err)
	}
	w.requireMainUntouched(snap, "save-result from a worktree")
	if dirs := wtmTopDirs(t, w.store); len(dirs) != 2 {
		t.Fatalf("store dirs after the verbs = %v, want main's and the worktree's only", dirs)
	}
}

// A1b: a read verb never creates a store dir (fresh did, for an unknown path).
func TestWorktreeIdentityReadVerbsNeverCreateStoreDirs(t *testing.T) {
	wtmIsolate(t)
	root := wtmReal(t, t.TempDir())
	dir := filepath.Join(root, "unknown-repo")
	wtmApply(t, dir, map[string]string{"main.go": genGo("main", "U", 2)})
	store := filepath.Join(root, "store")
	for _, args := range [][]string{
		{"fresh"}, {"status"}, {"query", "U0"}, {"nodes", "--kind", "file"}, {"card", "U0"}, {"export"},
		{"hubs"}, {"edges", "--relation", "calls"}, {"affected", "U0"}, {"change-plan", "U0"},
		{"boundaries"}, {"path", "U0", "U1"}, {"explain", "U0"}, {"verify", "U0"},
	} {
		wtmRun(append(append([]string{}, args...), "--path", dir, "--store", store)...)
		if dirs := wtmTopDirs(t, store); len(dirs) != 0 {
			t.Fatalf("%v created store dirs %v", args, dirs)
		}
		if _, err := os.Stat(store); err == nil {
			if ents, _ := os.ReadDir(store); len(ents) != 0 {
				t.Fatalf("%v left %d entries in the store root", args, len(ents))
			}
		}
	}
}

// A1: a multi-module worktree replaces only the ROOT segment: <rootKey>--wt-<id>/<module>.
func TestWorktreeIdentityMultiModuleKeys(t *testing.T) {
	wtmIsolate(t)
	w := wtmBuild(t, wtmFixtureByName("monorepo"))
	before := wtmTopDirs(t, w.store)
	wt := w.worktree("wt-mono", w.head(), false)
	w.gather(wt)
	key := w.ownKey(before)
	if !strings.HasPrefix(key, "mono--wt-") {
		t.Fatalf("key = %q, want mono--wt-<id>", key)
	}
	for _, m := range w.fx.modules {
		if _, err := os.Stat(filepath.Join(w.store, key, filepath.FromSlash(m), "graph", "nodes.ndjson")); err != nil {
			t.Fatalf("module store %s/%s missing: %v", key, m, err)
		}
	}
	// A query from inside a module of the worktree answers from the worktree's module store.
	out := wtmOK(t, "query", "ApiUtil0", "--path", filepath.Join(wt, "svc", "api"), "--store", w.store)
	if !strings.Contains(out, "ApiUtil0") {
		t.Fatalf("module-scoped query in the worktree:\n%s", out)
	}
	if dirs := wtmTopDirs(t, w.store); len(dirs) != 2 {
		t.Fatalf("store dirs = %v, want main's and the worktree's", dirs)
	}
}

// A1 open question 3: a bare repository with only linked worktrees. The key is
// the pinned name, else the bare directory's name without ".git".
func TestWorktreeIdentityBareRepository(t *testing.T) {
	wtmIsolate(t)
	w := wtmBuild(t, wtmFixtureByName("go-single"))
	bare := filepath.Join(w.root, "barerepo.git")
	wtmGit(t, w.root, "clone", "-q", "--bare", w.main, bare)
	wt := filepath.Join(w.root, "bare-wt")
	wtmGit(t, bare, "worktree", "add", "-q", "--detach", wt, w.head())
	wt = wtmReal(t, wt)
	store := filepath.Join(w.root, "bare-store")
	// the committed config names the repo "goapp" (init's default): that pin wins
	wtmOK(t, "up", "--path", wt, "--store", store)
	dirs := wtmTopDirs(t, store)
	if len(dirs) != 1 || !strings.HasPrefix(dirs[0], "goapp--wt-") {
		t.Fatalf("pinned name in a bare-repo worktree: store dirs = %v, want goapp--wt-<id>", dirs)
	}
	// no config at all: the bare directory's name minus .git
	nc := wtmFixtureByName("go-single")
	fx := *nc
	fx.name, fx.noInit, fx.dirName = "go-bare-noconfig", true, "someapp"
	w2 := wtmBuild(t, &fx)
	bare2 := filepath.Join(w2.root, "bare2.git")
	wtmGit(t, w2.root, "clone", "-q", "--bare", w2.main, bare2)
	wt2 := filepath.Join(w2.root, "feature-y")
	wtmGit(t, bare2, "worktree", "add", "-q", "--detach", wt2, w2.head())
	wt2 = wtmReal(t, wt2)
	wtmOK(t, "add", wt2, "--path", wt2, "--store", w2.store)
	got := diffStrings([]string{"someapp"}, wtmTopDirs(t, w2.store))
	if len(got) != 1 || !strings.HasPrefix(got[0], "bare2--wt-") {
		t.Fatalf("no config in a bare-repo worktree: new store dirs = %v, want bare2--wt-<id>", got)
	}
}

// A1c: a submodule's tree is another repository: not part of the parent's graph.
func TestWorktreeIdentityNestedCheckoutsAreNotGathered(t *testing.T) {
	wtmIsolate(t)
	root := wtmReal(t, t.TempDir())
	store := filepath.Join(root, "store")
	sub := filepath.Join(root, "libsub-src")
	wtmApply(t, sub, map[string]string{"go.mod": "module example.com/libsub\n\ngo 1.22\n", "lib.go": genGo("libsub", "SubOnly", 3)})
	wtmGit(t, sub, "init", "-q", "-b", "main")
	wtmCommitAll(t, sub, "sub c1")
	parent := filepath.Join(root, "parentrepo")
	wtmApply(t, parent, map[string]string{"go.mod": "module example.com/parent\n\ngo 1.22\n", "main.go": genGo("main", "Par", 2)})
	wtmGit(t, parent, "init", "-q", "-b", "main")
	wtmCommitAll(t, parent, "parent c1")
	wtmGit(t, parent, "submodule", "add", "-q", sub, "vendor/libsub")
	wtmCommitAll(t, parent, "add submodule")
	// a plain nested clone (a .git DIRECTORY) as well
	wtmGit(t, root, "clone", "-q", sub, filepath.Join(parent, "nestedclone"))

	wtmOK(t, "add", parent, "--path", parent, "--store", store)
	g := wtmGraph(t, store, "parentrepo")
	all := strings.Join(mapValues(g), "\n")
	if strings.Contains(all, "SubOnly") || strings.Contains(all, "libsub") {
		t.Fatalf("a submodule / nested checkout was gathered into the parent's graph")
	}
	if !strings.Contains(all, "Par0") {
		t.Fatalf("the parent's own code is missing from its graph")
	}
	// treeSignature agrees: changing a file inside the nested checkout is not a change to the parent.
	sig1, err := treeSignature(parent, nil)
	if err != nil {
		t.Fatal(err)
	}
	wtmWrite(t, filepath.Join(parent, "nestedclone"), "extra.go", genGo("libsub", "Extra", 1))
	wtmWrite(t, filepath.Join(parent, "vendor", "libsub"), "extra.go", genGo("libsub", "Extra", 1))
	sig2, err := treeSignature(parent, nil)
	if err != nil {
		t.Fatal(err)
	}
	if sig1 != sig2 {
		t.Fatalf("treeSignature moved when only a nested checkout changed")
	}
	// ... while the nested checkout, gathered ON ITS OWN, is a root and keeps its code.
	wtmOK(t, "add", sub, "--path", sub, "--store", filepath.Join(root, "store-sub"))
	if !strings.Contains(strings.Join(mapValues(wtmGraph(t, filepath.Join(root, "store-sub"), "libsub-src")), "\n"), "SubOnly") {
		t.Fatalf("a nested checkout gathered as the root lost its own code")
	}
}

// remote push / pull from a linked worktree run under the worktree's key
// (CTX_STORE_KEY): never main's.
func TestWorktreeIdentityRemotePushUsesTheWorktreeKey(t *testing.T) {
	wtmIsolate(t)
	w := wtmBuild(t, wtmFixtureByName("go-single"))
	out := filepath.Join(w.root, "push-env.txt")
	cfg, err := project.Load(w.main)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Remote = &project.Remote{Push: "printf '%s' \"$CTX_STORE_KEY\" > '" + out + "'", Pull: "true"}
	if err := project.Save(w.main, cfg); err != nil {
		t.Fatal(err)
	}
	wtmCommitAll(t, w.main, "declare remote")
	before := wtmTopDirs(t, w.store)
	wt := w.worktree("wt-push", "HEAD", false)
	w.gather(wt)
	key := w.ownKey(before)
	wtmOK(t, "remote", "push", "--path", wt, "--store", w.store)
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != key {
		t.Fatalf("CTX_STORE_KEY in a worktree = %q, want the worktree's key %q", b, key)
	}
	wtmOK(t, "remote", "push", "--path", w.main, "--store", w.store)
	if b, _ := os.ReadFile(out); string(b) != w.mainKey() {
		t.Fatalf("CTX_STORE_KEY in the main checkout = %q, want %q", b, w.mainKey())
	}
}

// A2 end to end through up: a store recorded from another checkout is not "up
// to date" for this one, and one gather makes it fresh for good.
func TestWorktreeIdentityFreshnessNamesTheCheckout(t *testing.T) {
	wtmIsolate(t)
	w := wtmBuild(t, wtmFixtureByName("go-single"))
	cp := w.copyOf(w.head(), "copy-a2")
	out, code := w.fresh(cp)
	if code == 0 || !strings.Contains(out, "not from this checkout") {
		t.Fatalf("fresh in a copy: exit %d, %q", code, out)
	}
	if up := w.gather(cp); strings.Contains(up, "up to date") || !strings.Contains(up, "gathered from another checkout") {
		t.Fatalf("up in a copy must re-gather:\n%s", up)
	}
	if out, code := w.fresh(cp); code == 2 && strings.Contains(out, "not from this checkout") {
		t.Fatalf("after the gather the copy must be judged on its own record: %s", out)
	}
	// the copy took over the shared key (A1 cannot see a copy), and its record
	// replaced main's: main is no longer "up to date" from a record that is not its own.
	if out, code := w.fresh(w.main); code == 0 {
		t.Fatalf("main after a copy gathered into the same key must not be fresh: %s", out)
	}
}

// Two configs below one worktree root (no root config) stay two stores, as they
// are in the main checkout: the key follows the directory, not just the repo.
func TestWorktreeIdentityTwoConfigsBelowTheTopKeepTwoKeys(t *testing.T) {
	wtmIsolate(t)
	w := wtmBuild(t, wtmFixtureByName("go-single"))
	for _, d := range []string{"backend", "frontend"} {
		wtmApply(t, w.main, map[string]string{d + "/main.go": genGo("main", strings.ToUpper(d[:1])+"Fn", 2)})
		wtmOK(t, "init", "--path", filepath.Join(w.main, d), "--store", filepath.Join(w.root, "scratch-store"))
	}
	// the repo-level config is the fixture's; remove it so only the two sub-configs exist
	wtmGit(t, w.main, "rm", "-q", "-r", "--cached", ".ctxoptimize")
	os.RemoveAll(filepath.Join(w.main, ".ctxoptimize"))
	wtmCommitAll(t, w.main, "two sub-configs")
	wt := w.worktree("wt-two", "HEAD", false)
	store := filepath.Join(w.root, "two-store")
	for _, d := range []string{"backend", "frontend"} {
		wtmOK(t, "add", "--path", filepath.Join(wt, d), "--store", store)
	}
	dirs := wtmTopDirs(t, store)
	if len(dirs) != 2 || !strings.HasPrefix(dirs[0], "backend--wt-") || !strings.HasPrefix(dirs[1], "frontend--wt-") {
		t.Fatalf("store dirs = %v, want backend--wt-<id> and frontend--wt-<id>", dirs)
	}
	for _, d := range dirs {
		if g := wtmGraph(t, store, d); len(g) == 0 {
			t.Fatalf("%s holds no graph", d)
		}
	}
}

// A2 must not wedge up: a copy that shares main's pinned key but holds a tree
// far smaller than main's gets a forced, full re-gather, not the shrink guard.
func TestWorktreeIdentityForeignStoreRegathersInFull(t *testing.T) {
	wtmIsolate(t)
	w := wtmBuild(t, wtmFixtureByName("pinned-name"))
	cp := w.copyOf(w.head(), "tiny-copy")
	os.RemoveAll(filepath.Join(cp, "lib"))
	wtmWrite(t, cp, "main.go", "package main\n\nfunc Only() {}\n")
	out, code := wtmRun("up", "--path", cp, "--store", w.store)
	if code != 0 || !strings.Contains(out, "gathered from another checkout") || strings.Contains(out, "refusing to shrink") {
		t.Fatalf("up in a much smaller copy: exit %d\n%s", code, out)
	}
	if out, code := w.fresh(cp); code == 1 && strings.Contains(out, "not from this checkout") {
		t.Fatalf("after the forced gather the copy is judged on its own record: %s", out)
	}
	// the store now describes the copy; main is the foreign one and says so
	// (the copy is a non-git directory, so its record carries no head: main reads
	// "unknown", never "up to date")
	if out, code := w.fresh(w.main); code == 0 {
		t.Fatalf("main after a copy took over the key must not be fresh: %s", out)
	}
}

// Migration (ADR "Migration"): a store holding a record from another checkout
// besides main's own is stale for main; one up drops the foreign record.
func TestWorktreeIdentityMixedSourcesAreDroppedByUp(t *testing.T) {
	wtmIsolate(t)
	w := wtmBuild(t, wtmFixtureByName("go-single"))
	s, err := store.Open(w.store, w.mainKey())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordSource(freshness.Source{Path: filepath.Join(w.root, "elsewhere"), Head: "deadbeef", AddedUnix: 1}); err != nil {
		t.Fatal(err)
	}
	if out, code := w.fresh(w.main); code != 1 || !strings.Contains(out, "not from this checkout") {
		t.Fatalf("fresh with a foreign record beside main's: exit %d: %s", code, out)
	}
	w.gather(w.main)
	srcs, _ := s.Sources()
	if len(srcs) != 1 || !wtmSamePath(srcs[0].Path, w.main) {
		t.Fatalf("sources after up = %+v, want main's only", srcs)
	}
	if out, code := w.fresh(w.main); code != 0 {
		t.Fatalf("fresh after up: exit %d: %s", code, out)
	}
}

// A store recorded at exactly this clone's HEAD (a pulled store) is fresh for
// the clone; one recorded at another HEAD is not.
func TestWorktreeIdentityPulledStoreFollowsTheCloneHead(t *testing.T) {
	wtmIsolate(t)
	w := wtmBuild(t, wtmFixtureByName("pinned-name"))
	clone := filepath.Join(w.root, "git-clone")
	wtmGit(t, w.root, "clone", "-q", "--local", w.main, clone)
	if out, code := w.fresh(clone); code != 0 {
		t.Fatalf("a git clone at the recorded HEAD must be fresh: exit %d: %s", code, out)
	}
	wtmGit(t, clone, "checkout", "-q", "--detach", w.base())
	if out, code := w.fresh(clone); code != 1 {
		t.Fatalf("a git clone at another HEAD must be stale: exit %d: %s", code, out)
	}
}

// Reads on a multi-module worktree that has a config and no store yet create nothing.
func TestWorktreeIdentityMultiModuleReadsCreateNothing(t *testing.T) {
	wtmIsolate(t)
	w := wtmBuild(t, wtmFixtureByName("monorepo"))
	wt := w.worktree("wt-nostore", "HEAD", false)
	store := filepath.Join(w.root, "empty-store")
	for _, args := range [][]string{
		{"query", "ApiUtil0"}, {"hook", "session-start"}, {"hook", "user-prompt"}, {"card", "ApiUtil0"},
		{"nodes", "--kind", "file"}, {"fresh"}, {"status"}, {"boundaries"}, {"hubs"},
	} {
		for _, dir := range []string{wt, filepath.Join(wt, "svc", "api")} {
			wtmRun(append(append([]string{}, args...), "--path", dir, "--store", store)...)
			if _, err := os.Stat(store); err == nil {
				ents, _ := os.ReadDir(store)
				if len(ents) != 0 {
					t.Fatalf("%v from %s created store entries (%d): %v", args, dir, len(ents), wtmTopDirs(t, store))
				}
			}
		}
	}
}

func TestWorktreeIdentityPointerBlockNamesTheWorktreeStore(t *testing.T) {
	wtmIsolate(t)
	w := wtmBuild(t, wtmFixtureByName("go-single"))
	b, err := os.ReadFile(filepath.Join(w.main, "CLAUDE.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "--wt-<id>") {
		t.Fatalf("the committed pointer block must say a linked worktree has its own store:\n%s", b)
	}
}
