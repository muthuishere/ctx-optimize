package app

// Worktree-aware stores: the regression matrix (hermetic tier).
//
// Fixture x scenario tables plus the edge cases. Everything runs in task ci:
// the PINS are green today; the pending leaves skip through pendingADR before
// any repository is built, so their cost in CI is zero.
//
// Existing coverage this does NOT repeat (reference, not duplicated):
//   - internal/golden: snapshot goldens, landmark facts, the judged scoreboard,
//     hermetic and corpus determinism of two NON-git gathers
//     (TestGoldenGatherIsDeterministic). The pins here add what golden lacks:
//     determinism and query stability of a GIT checkout against a plain clone
//     (the git-history lane is live), and every store-key shape.
//   - internal/app freshness_cli_test.go: fresh/stale across a new commit.
//   - internal/app incremental_test.go: edit/add/delete byte-identity to a
//     fresh gather in a single non-git checkout.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---- PINS (green today) ----

// TestWorktreeMatrixPins is scenario 1: the main checkout keeps its key and
// its graph, on every codebase shape.
func TestWorktreeMatrixPins(t *testing.T) {
	wtmIsolate(t)
	for _, fx := range wtmFixtures() {
		fx := fx
		t.Run(fx.name, func(t *testing.T) {
			w := wtmBuild(t, fx)
			t.Run("s1-key-shape", func(t *testing.T) {
				dirs := wtmTopDirs(t, w.store)
				if len(dirs) != 1 || dirs[0] != fx.key() {
					t.Fatalf("store dirs = %v, want exactly [%s] (config name, which init sets to the basename unless pinned)", dirs, fx.key())
				}
				if strings.Contains(dirs[0], "--wt-") {
					t.Fatalf("a main checkout must never get a worktree key: %v", dirs)
				}
				for _, m := range fx.modules {
					if _, err := os.Stat(filepath.Join(w.mainDir(), filepath.FromSlash(m), "graph", "nodes.ndjson")); err != nil {
						t.Fatalf("module store %s/%s missing: %v", fx.key(), m, err)
					}
				}
			})
			t.Run("s1-graph-equals-cold-clone", func(t *testing.T) {
				cold := w.oracleFor(w.head(), nil)
				if d := wtmDiffGraph(wtmGraph(t, w.store, w.mainKey()), cold.graph); d != "" {
					t.Fatalf("main's graph differs from a cold gather of the same commit in a plain clone (two gathers of one tree must be byte-identical):\n%s", d)
				}
				// the git-history lane must be live, otherwise this pin says nothing about it
				all := strings.Join(mapValues(cold.graph), "\n")
				if !strings.Contains(all, "co_changed_with") {
					t.Fatalf("fixture error: no co_changed_with edge, the git-history lane is not exercised")
				}
			})
			t.Run("s1-queries-stable", func(t *testing.T) {
				cold := w.oracleFor(w.head(), nil)
				first := wtmBattery(t, w.main, w.store, cold.label)
				if first != cold.battery {
					t.Fatalf("query/card/nodes/hubs on the main checkout differ from the cold clone's:\n%s", wtmFirstDiff(first, cold.battery))
				}
				if again := wtmBattery(t, w.main, w.store, cold.label); again != first {
					t.Fatalf("the same read verbs gave different output twice:\n%s", wtmFirstDiff(first, again))
				}
			})
			t.Run("s1-fresh-reports-main", func(t *testing.T) {
				code, paths, out := w.freshJSON(w.main)
				if code != 0 {
					t.Fatalf("fresh on main right after its gather: exit %d\n%s", code, out)
				}
				if len(paths) != 1 || !wtmSamePath(paths[0], w.main) {
					t.Fatalf("recorded sources = %v, want [%s]", paths, w.main)
				}
			})
		})
	}
}

// TestWorktreeMatrixKeyShapes pins every other way a store key is derived
// today. A1 changes the key of a LINKED worktree only; each of these shapes
// must keep resolving to the dir it resolves to now.
func TestWorktreeMatrixKeyShapes(t *testing.T) {
	wtmIsolate(t)
	fxs := map[string]*wtmFixture{}
	for _, fx := range wtmFixtures() {
		fxs[fx.name] = fx
	}
	// Two worlds are shared by the read-only shapes; shapes that mutate a tree
	// build their own or run last.
	wGo := wtmBuild(t, fxs["go-single"])
	wMono := wtmBuild(t, fxs["monorepo"])

	t.Run("no-config-key-is-directory-basename", func(t *testing.T) {
		fx := *fxs["go-single"]
		fx.name, fx.noInit = "go-noconfig", true
		w := wtmBuild(t, &fx)
		if dirs := wtmTopDirs(t, w.store); len(dirs) != 1 || dirs[0] != "goapp" {
			t.Fatalf("store dirs = %v, want [goapp]", dirs)
		}
		if _, err := os.Stat(filepath.Join(w.main, ".ctxoptimize")); !os.IsNotExist(err) {
			t.Fatalf("add must not scaffold .ctxoptimize/ (err=%v)", err)
		}
	})

	t.Run("module-of-child-config-joins-the-root-store", func(t *testing.T) {
		w := wtmBuild(t, fxs["monorepo"]) // own world: it writes a child config
		child := filepath.Join(w.main, "svc", "api")
		wtmOK(t, "init", "--path", child, "--store", w.store)
		cfg, err := os.ReadFile(filepath.Join(child, ".ctxoptimize", "config.json"))
		if err != nil || !strings.Contains(string(cfg), "module_of") {
			t.Fatalf("init in a declared module must write a module_of child config (err=%v):\n%s", err, cfg)
		}
		out := wtmOK(t, "add", child, "--path", child, "--store", w.store)
		if !strings.Contains(out, filepath.Join(w.store, "mono", "svc", "api")) {
			t.Fatalf("the child add must write into the root's mirrored module dir mono/svc/api:\n%s", out)
		}
		if dirs := wtmTopDirs(t, w.store); len(dirs) != 1 || dirs[0] != "mono" {
			t.Fatalf("store dirs = %v, want [mono]: the child must mirror under the root, never a shadow store", dirs)
		}
		if _, err := os.Stat(filepath.Join(w.store, "mono", "svc", "api", "graph", "nodes.ndjson")); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("cwd-in-subdirectory-single-module-reads-the-root-store", func(t *testing.T) {
		w := wGo
		label := w.oracleFor(w.head(), nil).label
		root, rc := wtmRun("query", label, "--path", w.main, "--store", w.store)
		sub, sc := wtmRun("query", label, "--path", filepath.Join(w.main, "util"), "--store", w.store)
		if rc != 0 || sc != 0 || !strings.Contains(sub, label) {
			t.Fatalf("query from a subdirectory: exit %d/%d\n%s", rc, sc, sub)
		}
		if root != sub {
			t.Fatalf("a subdirectory must read the same store as the root:\n%s", wtmFirstDiff(root, sub))
		}
		if dirs := wtmTopDirs(t, w.store); len(dirs) != 1 {
			t.Fatalf("a read from a subdirectory created a store dir: %v", dirs)
		}
	})

	t.Run("cwd-in-module-dir-scopes-to-that-module", func(t *testing.T) {
		w := wMono
		out := wtmOK(t, "query", "ApiUtil0", "--path", filepath.Join(w.main, "svc", "api"), "--store", w.store)
		if !strings.Contains(out, "ApiUtil0") || strings.Contains(out, "wutil") {
			t.Fatalf("module-scoped query must answer from that module's store only:\n%s", out)
		}
		if dirs := wtmTopDirs(t, w.store); len(dirs) != 1 || dirs[0] != "mono" {
			t.Fatalf("store dirs = %v", dirs)
		}
	})

	t.Run("git-submodule-keeps-its-own-key", func(t *testing.T) {
		wtmIsolate(t)
		root := wtmReal(t, t.TempDir())
		store := filepath.Join(root, "store")
		sub := filepath.Join(root, "libsub-src")
		os.MkdirAll(sub, 0o755)
		wtmGit(t, sub, "init", "-q", "-b", "main")
		wtmApply(t, sub, map[string]string{"go.mod": "module example.com/libsub\n\ngo 1.22\n", "lib.go": genGo("libsub", "Sub", 3)})
		wtmOK(t, "init", "--path", sub, "--store", store)
		os.RemoveAll(store)
		wtmCommitAll(t, sub, "sub c1")
		parent := filepath.Join(root, "parentrepo")
		os.MkdirAll(parent, 0o755)
		wtmGit(t, parent, "init", "-q", "-b", "main")
		wtmApply(t, parent, map[string]string{"go.mod": "module example.com/parent\n\ngo 1.22\n", "main.go": genGo("main", "Par", 2)})
		wtmCommitAll(t, parent, "parent c1")
		wtmGit(t, parent, "submodule", "add", "-q", sub, "vendor/libsub")
		wtmCommitAll(t, parent, "add submodule")
		inner := filepath.Join(parent, "vendor", "libsub")
		if fi, err := os.Stat(filepath.Join(inner, ".git")); err != nil || fi.IsDir() {
			t.Fatalf("fixture error: a submodule's .git must be a FILE (err=%v)", err)
		}
		wtmOK(t, "add", inner, "--path", inner, "--store", store)
		dirs := wtmTopDirs(t, store)
		if len(dirs) != 1 || strings.Contains(dirs[0], "--wt-") {
			t.Fatalf("a submodule must keep a plain key, got %v", dirs)
		}
		if dirs[0] != "libsub-src" {
			t.Fatalf("submodule key = %q, want libsub-src (the name its own committed config carries)", dirs[0])
		}
		if _, err := os.Stat(filepath.Join(store, dirs[0], "graph", "nodes.ndjson")); err != nil {
			t.Fatal(err)
		}
		if out, code := wtmRun("fresh", "--path", inner, "--store", store); code != 0 {
			t.Fatalf("fresh in the submodule: exit %d\n%s", code, out)
		}
	})

	t.Run("non-git-directory", func(t *testing.T) {
		wtmIsolate(t)
		root := wtmReal(t, t.TempDir())
		dir := filepath.Join(root, "plaindir")
		wtmApply(t, dir, fxs["go-single"].files)
		store := filepath.Join(root, "store")
		wtmOK(t, "add", dir, "--path", dir, "--store", store)
		if dirs := wtmTopDirs(t, store); len(dirs) != 1 || dirs[0] != "plaindir" {
			t.Fatalf("store dirs = %v, want [plaindir]", dirs)
		}
		out, code := wtmRun("fresh", "--path", dir, "--store", store)
		if code != 2 || !strings.Contains(out, "unknown") {
			t.Fatalf("a non-git directory has unknown freshness (exit 2); got exit %d: %s", code, out)
		}
	})

	t.Run("non-git-copy-with-pinned-name-shares-the-pinned-key", func(t *testing.T) {
		w := wtmBuild(t, fxs["pinned-name"])
		store := filepath.Join(w.root, "copy-store")
		c1 := w.copyOf(w.head(), "copy-one")
		c2 := w.copyOf(w.head(), "copy-two-in-a-longer-directory-name")
		wtmOK(t, "add", c1, "--path", c1, "--store", store)
		if dirs := wtmTopDirs(t, store); len(dirs) != 1 || dirs[0] != "pinned-key" {
			t.Fatalf("a non-git copy must use the pinned key: %v", dirs)
		}
		g1 := wtmGraph(t, store, "pinned-key")
		store2 := filepath.Join(w.root, "copy-store-2")
		wtmOK(t, "add", c2, "--path", c2, "--store", store2)
		if d := wtmDiffGraph(g1, wtmGraph(t, store2, "pinned-key")); d != "" {
			t.Fatalf("two non-git copies of one tree in different directories gathered differently:\n%s", d)
		}
	})

	t.Run("main-checkout-path-with-spaces", func(t *testing.T) {
		fx := *fxs["go-single"]
		fx.name, fx.dirName = "go-space", "go app with spaces"
		w := wtmBuild(t, &fx)
		dirs := wtmTopDirs(t, w.store)
		if len(dirs) != 1 {
			t.Fatalf("store dirs = %v", dirs)
		}
		if d := wtmDiffGraph(wtmGraph(t, w.store, dirs[0]), w.oracleFor(w.head(), nil).graph); d != "" {
			t.Fatalf("graph from a path with spaces differs from the cold clone:\n%s", d)
		}
	})

	t.Run("nested-dot-directory-worktree-does-not-change-mains-graph", func(t *testing.T) {
		w := wGo
		before := wtmGraph(t, w.store, w.mainKey())
		wtmGit(t, w.main, "worktree", "add", "-q", "--detach", filepath.Join(w.main, ".worktrees", "n1"), w.base())
		wtmOK(t, "add", w.main, "--path", w.main, "--store", w.store, "--force")
		if d := wtmDiffGraph(before, wtmGraph(t, w.store, w.mainKey())); d != "" {
			t.Fatalf("main's gather changed when a worktree sits in .worktrees/ inside it:\n%s", d)
		}
	})

	t.Run("verbs-scaffold-what-the-oracle-comment-says", func(t *testing.T) {
		wtmIsolate(t)
		root := wtmReal(t, t.TempDir())
		dir := filepath.Join(root, "scaffoldcheck")
		store := filepath.Join(root, "store")
		wtmApply(t, dir, map[string]string{"go.mod": "module example.com/sc\n\ngo 1.22\n", "main.go": genGo("main", "Sc", 2)})
		wtmGit(t, dir, "init", "-q", "-b", "main")
		wtmCommitAll(t, dir, "c1")
		untracked := func() string { return strings.TrimSpace(wtmGit(t, dir, "status", "--porcelain", "-uall")) }
		wtmOK(t, "add", dir, "--path", dir, "--store", store)
		if s := untracked(); s != "" {
			t.Fatalf("add must scaffold nothing, found:\n%s", s)
		}
		wtmOK(t, "init", "--path", dir, "--store", store)
		s := untracked()
		for _, want := range []string{"CLAUDE.md", "AGENTS.md", ".ctxoptimize/config.json", ".ctxoptimize/instructions.md"} {
			if !strings.Contains(s, want) {
				t.Fatalf("init must scaffold %s; git status:\n%s", want, s)
			}
		}
		wtmCommitAll(t, dir, "scaffold")
		wtmOK(t, "up", "--path", dir, "--store", store)
		if s := untracked(); s != "" {
			t.Fatalf("up after a committed init must write nothing, found:\n%s", s)
		}
	})
}

// TestWorktreeMatrixLinkedWorktreePins: a REAL linked worktree gathered into
// its own store root (so it cannot touch main's) must equal the cold clone of
// the same commit. This is the oracle's premise for the pending tests, checked
// today with real git worktrees (the pending tests only get that far once A1
// exists). Not a pin on the key: the store root is separate on purpose.
func TestWorktreeMatrixLinkedWorktreePins(t *testing.T) {
	wtmIsolate(t)
	gatherAlone := func(t *testing.T, w *wtmWorld, wt string) map[string]string {
		store := filepath.Join(w.root, fmt.Sprintf("wt-store-%d", w.seq))
		wtmOK(t, "up", "--path", wt, "--store", store)
		// A1: the worktree gathers into its own key; the store root is separate
		// on purpose, so it holds exactly that one.
		dirs := wtmTopDirs(t, store)
		if len(dirs) != 1 || !strings.HasPrefix(dirs[0], w.fx.key()+"--wt-") {
			t.Fatalf("store dirs = %v, want one <%s>--wt-<id>", dirs, w.fx.key())
		}
		return wtmGraph(t, store, dirs[0])
	}
	for _, name := range []string{"go-single", "monorepo", "docs-manifests"} {
		fx := wtmFixtureByName(name)
		for _, at := range []string{"head", "base"} {
			t.Run(name+"/"+at, func(t *testing.T) {
				w := wtmBuild(t, fx)
				sha := w.head()
				if at == "base" {
					sha = w.base()
				}
				wt := w.worktree("wt-"+at, sha, false)
				if d := wtmDiffGraph(gatherAlone(t, w, wt), w.oracleFor(sha, nil).graph); d != "" {
					t.Fatalf("a real linked worktree at %s differs from the cold clone:\n%s", at, d)
				}
			})
		}
	}
	fx := wtmFixtureByName("go-single")
	for _, c := range []struct {
		name   string
		dir    string
		detach bool
		nested bool
	}{
		{"detached-head", "wt-detached", true, false},
		{"path-with-spaces", "wt with  spaces", false, false},
		{"nested-in-dot-directory", "", true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := wtmBuild(t, fx)
			var wt string
			if c.nested {
				p := filepath.Join(w.main, ".worktrees", "inner")
				wtmGit(t, w.main, "worktree", "add", "-q", "--detach", p, w.base())
				wt = wtmReal(t, p)
			} else {
				wt = w.worktree(c.dir, w.base(), c.detach)
			}
			if d := wtmDiffGraph(gatherAlone(t, w, wt), w.oracleFor(w.base(), nil).graph); d != "" {
				t.Fatalf("worktree (%s) differs from the cold clone:\n%s", c.name, d)
			}
		})
	}
	t.Run("same-tree-under-two-directory-basenames-no-config", func(t *testing.T) {
		fx := *fx
		fx.name, fx.noInit = "go-noconfig-basenames", true
		w := wtmBuild(t, &fx)
		a, b := w.copyOf(w.head(), "feature-x"), w.copyOf(w.head(), "other-name")
		sa, sb := filepath.Join(w.root, "sa"), filepath.Join(w.root, "sb")
		wtmOK(t, "add", a, "--path", a, "--store", sa)
		wtmOK(t, "add", b, "--path", b, "--store", sb)
		if d := wtmDiffGraph(wtmGraph(t, sa, "feature-x"), wtmGraph(t, sb, "other-name")); d != "" {
			t.Fatalf("the same tree gathered under two directory names differs (the key must not leak into the graph):\n%s", d)
		}
	})
}

// ---- PENDING: fixture x scenario ----

func TestWorktreeMatrixPending(t *testing.T) {
	wtmIsolate(t)
	for _, fx := range wtmFixtures() {
		fx := fx
		t.Run(fx.name, func(t *testing.T) {
			scs := append([]wtmScenario{}, wtmScenarios...)
			if len(fx.modules) > 0 {
				scs = append(scs, wtmB0Scenarios...)
			}
			// The implemented groups share ONE world per fixture (build, cold
			// gather and oracle clone once, not once per scenario): scenarios that
			// edit main restore it (resetMain) as the corpus tier does. Groups still
			// pending build their own, as the PR that lands them needs.
			shared := wtmBuild(t, fx)
			for _, sc := range scs {
				sc := sc
				t.Run(sc.id, func(t *testing.T) {
					if !wtmImplemented[sc.group] {
						pendingADR(t, sc.group)
						sc.run(t, wtmBuild(t, fx))
						return
					}
					shared.t = t
					sc.run(t, shared)
					if sc.dirtiesMain {
						shared.resetMain()
					}
				})
			}
		})
	}
}

// ---- PENDING: edge cases ----

func wtmFixtureByName(name string) *wtmFixture {
	for _, fx := range wtmFixtures() {
		if fx.name == name {
			return fx
		}
	}
	panic("no fixture " + name)
}

// wtmWorktreeAt gathers a worktree created by add() and returns its key.
func wtmWorktreeLeaf(t *testing.T, w *wtmWorld, wt, ref string) {
	t.Helper()
	before := wtmTopDirs(t, w.store)
	w.gather(wt)
	key := w.ownKey(before)
	sha := w.head()
	if ref == "base" {
		sha = w.base()
	}
	w.requireSameGraph("worktree at "+ref, wtmGraph(t, w.store, key), w.oracleFor(sha, nil).graph)
	if code, paths, out := w.freshJSON(wt); code != 0 || len(paths) != 1 || !wtmSamePath(paths[0], wt) {
		t.Fatalf("fresh in %s: exit %d paths %v\n%s", wt, code, paths, out)
	}
}

func TestWorktreeMatrixEdgeCases(t *testing.T) {
	wtmIsolate(t)
	fx := wtmFixtureByName("go-single")

	t.Run("detached-head-worktree", func(t *testing.T) {
		w := wtmBuild(t, fx)
		wt := w.worktree("wt-detached", w.base(), true)
		if head := strings.TrimSpace(wtmGit(t, wt, "rev-parse", "--abbrev-ref", "HEAD")); head != "HEAD" {
			t.Fatalf("fixture error: expected a detached HEAD, got %q", head)
		}
		wtmWorktreeLeaf(t, w, wt, "base")
	})

	t.Run("worktree-path-with-spaces", func(t *testing.T) {
		w := wtmBuild(t, fx)
		wt := w.worktree("wt with  spaces", w.base(), false)
		wtmWorktreeLeaf(t, w, wt, "base")
	})

	t.Run("worktree-nested-inside-the-main-checkout", func(t *testing.T) {
		w := wtmBuild(t, fx)
		mainBefore := wtmGraph(t, w.store, w.mainKey())
		wt := filepath.Join(w.main, ".worktrees", "inner")
		wtmGit(t, w.main, "worktree", "add", "-q", "--detach", wt, w.base())
		wtmWorktreeLeaf(t, w, wtmReal(t, wt), "base")
		if d := wtmDiffGraph(mainBefore, wtmGraph(t, w.store, w.mainKey())); d != "" {
			t.Fatalf("gathering the nested worktree changed main's graph:\n%s", d)
		}
	})

	// Not an ADR decision: observed on today's code. A worktree directory that
	// is NOT dot-named and sits inside main is an untracked directory, and
	// main's gather swallows the whole nested checkout (28 nodes instead of
	// 16 on the go fixture). Selected with the group id GAP.
	t.Run("worktree-nested-in-a-non-dot-directory-is-not-part-of-mains-graph", func(t *testing.T) {
		w := wtmBuild(t, fx)
		before := wtmGraph(t, w.store, w.mainKey())
		wtmGit(t, w.main, "worktree", "add", "-q", "--detach", filepath.Join(w.main, "wtnested", "n2"), w.base())
		wtmOK(t, "add", w.main, "--path", w.main, "--store", w.store, "--force")
		if d := wtmDiffGraph(before, wtmGraph(t, w.store, w.mainKey())); d != "" {
			t.Fatalf("a linked worktree inside main (non-dot dir) was gathered into main's graph:\n%s", d)
		}
	})

	t.Run("two-repos-whose-worktree-directories-share-a-basename", func(t *testing.T) {
		a, b := *wtmFixtureByName("go-single"), *wtmFixtureByName("ts-single")
		a.name, a.noInit, a.dirName = "go-alpha", true, "alpha"
		b.name, b.noInit, b.dirName = "ts-beta", true, "beta"
		wa := wtmBuild(t, &a)
		wb := wtmBuildWith(t, &b, wa.store)
		before := wtmTopDirs(t, wa.store)
		wtA := wa.worktree(filepath.Join("a-side", "feature-x"), wa.base(), false)
		wtB := wb.worktree(filepath.Join("b-side", "feature-x"), wb.base(), false)
		if filepath.Base(wtA) != filepath.Base(wtB) {
			t.Fatalf("fixture error: basenames differ")
		}
		// run without t.Fatal on a non-zero exit: today the second gather fails
		// outright on the shared key ("refusing to shrink"), which is the bug.
		outA, codeA := wtmRun("add", wtA, "--path", wtA, "--store", wa.store)
		afterA := wtmTopDirs(t, wa.store)
		outB, codeB := wtmRun("add", wtB, "--path", wtB, "--store", wa.store)
		afterB := wtmTopDirs(t, wa.store)
		newA, newB := diffStrings(before, afterA), diffStrings(afterA, afterB)
		if len(newA) != 1 || len(newB) != 1 || newA[0] == newB[0] {
			t.Fatalf("two different repos' worktrees named feature-x must get two different store dirs; new after A: %v, new after B: %v (stores: %v)", newA, newB, afterB)
		}
		if codeA != 0 || codeB != 0 {
			t.Fatalf("both worktree gathers must succeed; exit %d / %d\n%s\n%s", codeA, codeB, outA, outB)
		}
		wa.requireSameGraph("repo A's worktree", wtmGraph(t, wa.store, newA[0]), wa.oracleFor(wa.base(), nil).graph)
		wb.requireSameGraph("repo B's worktree", wtmGraph(t, wa.store, newB[0]), wb.oracleFor(wb.base(), nil).graph)
	})
}

func diffStrings(before, after []string) []string {
	seen := map[string]bool{}
	for _, b := range before {
		seen[b] = true
	}
	var out []string
	for _, a := range after {
		if !seen[a] {
			out = append(out, a)
		}
	}
	return out
}
