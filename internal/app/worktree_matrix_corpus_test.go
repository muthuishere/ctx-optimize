package app

// Worktree-aware stores: the regression matrix (corpus tier).
//
// The same scenario functions as the hermetic tier, over real repositories.
// Runtime-gated, never a build tag:
//
//	CTX_OPTIMIZE_WORKTREE_CORPORA=<dir>       directory whose subdirectories are
//	                                          git repositories (the arena:
//	                                          ~/ctx-bench-arena/multilang/corpora)
//	CTX_OPTIMIZE_WORKTREE_CORPORA_ONLY=a,b    optional: only these names
//	CTX_OPTIMIZE_WORKTREE_CORPORA_BIG=1       also corpora over 20,000 tracked
//	                                          files (linux, kubernetes, typescript)
//
// NEVER gathers inside an original: every corpus is "git clone --local"d into a
// temp dir first. The originals have ONE (shallow) commit, so this tier makes
// its own: c1 = the clone plus the init scaffold, c2 = c1 plus a probe source
// file in the corpus' language. c1 serves as "the other commit", an uncommitted
// append to the probe file as "the edit".

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const wtmBigCorpusFiles = 20000

// wtmProbe returns the probe file name, its body and the text appended as the
// edit, in the corpus' language (by the arena's name prefix).
func wtmProbe(name string) (file, body, appendix string) {
	switch {
	case strings.HasPrefix(name, "go-"):
		return "zz_ctxopt_probe.go", "package zzprobe\n\nfunc ZzProbe0() {}\n\nfunc ZzProbe1() { ZzProbe0() }\n", "\nfunc ZzProbeEdited() { ZzProbe1() }\n"
	case strings.HasPrefix(name, "py-"):
		return "zz_ctxopt_probe.py", "def zz_probe0():\n    return 0\n\n\ndef zz_probe1():\n    return zz_probe0()\n", "\n\ndef zz_probe_edited():\n    return zz_probe1()\n"
	case strings.HasPrefix(name, "ts-"):
		return "zz_ctxopt_probe.ts", "export function zzProbe0(): number { return 0; }\n\nexport function zzProbe1(): number { return zzProbe0(); }\n", "\nexport function zzProbeEdited(): number { return zzProbe1(); }\n"
	case strings.HasPrefix(name, "java-"):
		return "ZzCtxoptProbe.java", "public class ZzCtxoptProbe {\n    static int zzProbe0() { return 0; }\n    static int zzProbe1() { return zzProbe0(); }\n}\n", "\nclass ZzCtxoptProbeEdited {\n    static int zzProbeEdited() { return ZzCtxoptProbe.zzProbe1(); }\n}\n"
	case strings.HasPrefix(name, "csharp-"):
		return "ZzCtxoptProbe.cs", "public static class ZzCtxoptProbe\n{\n    public static int ZzProbe0() { return 0; }\n    public static int ZzProbe1() { return ZzProbe0(); }\n}\n", "\npublic static class ZzCtxoptProbeEdited\n{\n    public static int ZzProbeEdited() { return ZzCtxoptProbe.ZzProbe1(); }\n}\n"
	default: // c-*
		return "zz_ctxopt_probe.c", "int zz_probe0(void) { return 0; }\n\nint zz_probe1(void) { return zz_probe0(); }\n", "\nint zz_probe_edited(void) { return zz_probe1(); }\n"
	}
}

// wtmBuildCorpus clones src into a temp dir (never touching src), scaffolds,
// commits c1, adds the probe commit c2 and cold-gathers main.
func wtmBuildCorpus(t *testing.T, name, src string) *wtmWorld {
	t.Helper()
	pf, body, app := wtmProbe(name)
	fx := &wtmFixture{name: "corpus-" + name, dirName: name, editFile: pf, editAppend: app, editModule: "."}
	w := &wtmWorld{t: t, fx: fx, root: wtmReal(t, t.TempDir())}
	w.store = filepath.Join(w.root, "store")
	w.main = filepath.Join(w.root, name)
	wtmGit(t, w.root, "clone", "-q", "--local", src, w.main)
	wtmOK(t, "init", "--path", w.main, "--store", w.store)
	os.RemoveAll(w.store)
	w.shas = append(w.shas, wtmCommitAll(t, w.main, "c1: scaffold"))
	wtmWrite(t, w.main, pf, body)
	w.shas = append(w.shas, wtmCommitAll(t, w.main, "c2: probe"))
	w.gather(w.main)
	wtmAssertClean(t, w.main, "up")
	return w
}

// resetMain puts main's tree and store back to the head commit after a
// scenario that edited it, so the next scenario starts from the same state.
func (w *wtmWorld) resetMain() {
	w.t.Helper()
	wtmGit(w.t, w.main, "checkout", "-q", "--", ".")
	w.add(w.main)
}

func wtmCorpusFiles(t *testing.T, src string) int {
	out, err := wtmGitErr(src, nil, "ls-files")
	if err != nil {
		t.Fatalf("git ls-files in %s: %v", src, err)
	}
	return strings.Count(out, "\n")
}

// wtmCorpusScenarios: the hermetic table minus the shapes a single-module
// corpus cannot express (modules, B0 links, the .gitignore probe) and the
// scenarios that only restate another one.
var wtmCorpusScenarios = []string{
	"s2-same-commit", "s3-other-commit", "s4a-main-untouched-by-worktree-add",
	"s5-edit-in-worktree", "s6-main-edited-after-seed", "s7-queries-match-cold",
	"s8a-dirty-module-in-main", "s9-gc-lists-removed-worktree",
}

func TestWorktreeMatrixCorpora(t *testing.T) {
	dir := os.Getenv("CTX_OPTIMIZE_WORKTREE_CORPORA")
	if dir == "" {
		t.Skip("set CTX_OPTIMIZE_WORKTREE_CORPORA=<dir of git repos> to run the corpus tier")
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("CTX_OPTIMIZE_WORKTREE_CORPORA: %v", err)
	}
	only := map[string]bool{}
	for _, n := range strings.Split(os.Getenv("CTX_OPTIMIZE_WORKTREE_CORPORA_ONLY"), ",") {
		if n = strings.TrimSpace(n); n != "" {
			only[n] = true
		}
	}
	byID := map[string]wtmScenario{}
	for _, sc := range wtmScenarios {
		byID[sc.id] = sc
	}
	var names []string
	for _, e := range ents {
		if _, err := os.Stat(filepath.Join(dir, e.Name(), ".git")); err == nil && (len(only) == 0 || only[e.Name()]) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		t.Skipf("no git repositories under %s matching the filter", dir)
	}
	wtmIsolate(t)
	for _, name := range names {
		name := name
		src := filepath.Join(dir, name)
		t.Run(name, func(t *testing.T) {
			if n := wtmCorpusFiles(t, src); n > wtmBigCorpusFiles && os.Getenv("CTX_OPTIMIZE_WORKTREE_CORPORA_BIG") != "1" {
				t.Skipf("%d tracked files (> %d): set CTX_OPTIMIZE_WORKTREE_CORPORA_BIG=1", n, wtmBigCorpusFiles)
			}
			w := wtmBuildCorpus(t, name, src)
			// pins: scenario 1 on a real codebase
			// The world is shared by the leaves below; its helpers must report on
			// the leaf that is running, never fail the parent from a subtest.
			t.Run("s1-key-shape", func(t *testing.T) {
				w.t = t
				if dirs := wtmTopDirs(t, w.store); len(dirs) != 1 || dirs[0] != w.fx.key() {
					t.Fatalf("store dirs = %v, want [%s]", dirs, w.fx.key())
				}
			})
			t.Run("s1-graph-equals-cold-clone", func(t *testing.T) {
				w.t = t
				cold := w.oracleFor(w.head(), nil)
				if d := wtmDiffGraph(wtmGraph(t, w.store, w.mainKey()), cold.graph); d != "" {
					t.Fatalf("main's graph differs from a cold gather of the same commit in a plain clone:\n%s", d)
				}
			})
			t.Run("s1-queries-stable", func(t *testing.T) {
				w.t = t
				cold := w.oracleFor(w.head(), nil)
				if got := wtmBattery(t, w.main, w.store, cold.label); got != cold.battery {
					t.Fatalf("read verbs on main differ from the cold clone's:\n%s", wtmFirstDiff(got, cold.battery))
				}
			})
			for _, id := range wtmCorpusScenarios {
				sc, ok := byID[id]
				if !ok {
					t.Fatalf("corpus scenario %q is not in wtmScenarios", id)
				}
				t.Run(id, func(t *testing.T) {
					if !wtmImplemented[sc.group] {
						pendingADR(t, sc.group)
					}
					w.t = t
					sc.run(t, w)
					if sc.dirtiesMain {
						w.resetMain()
					}
				})
			}
		})
	}
	_ = fmt.Sprint
}
