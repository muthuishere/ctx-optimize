package app

// Worktree-aware stores: the regression matrix (helpers).
//
// Acceptance suite for openspec/changes/2026-11-29-worktree-aware-store
// (proposal.md section 8). The feature is NOT built. This file set pins what
// must not move (green today) and carries the behaviour the ADR asks for as
// PENDING tests, skipped through pendingADR until the implementing PR deletes
// the call (or CTX_OPTIMIZE_WORKTREE_PENDING selects them).
//
// Rules this file follows (each exists because the obvious alternative fails):
//
//  1. Everything is driven through Run(args, stdout, stderr). Nothing here
//     calls resolveScope / gatherInto / store internals for behaviour: the
//     build rewrites them. Store FILES on disk are read, that is all.
//  2. The oracle is differential. A store made by any path must hold
//     graph/nodes.ndjson and graph/edges.ndjson byte-identical to a cold
//     gather of the same tree in a PLAIN git clone made with the same verb.
//     Scaffold rule, measured: "init" writes .ctxoptimize/ (config.json,
//     instructions.md, adapters samples, .gitignore) plus CLAUDE.md and
//     AGENTS.md into the tree; "add" scaffolds NOTHING; "up" scaffolds only
//     what is MISSING (EnsureSamples / EnsureInstructions) and, with no
//     config at all, runs init. Those files are themselves gathered. So every
//     fixture runs init ONCE, BEFORE its first commit, and commits the lot:
//     clone, worktree and original then carry the same file set and the
//     verbs never write into a tree afterwards (asserted by wtmAssertClean).
//     A fixture with no config at all (noInit) is only ever gathered with
//     "add".
//  3. The oracle side is a git clone checked out at the same commit, never a
//     file copy: the git-history lane emits co-change edges a copy cannot.
//     Dates are pinned per commit so shas are reproducible.
//  4. Pending tests never assert a store-key FORMAT, only "the worktree's
//     store dir differs from main's and main's dir is the one it always was".
//  5. No timing assertions. Which modules re-gathered is read from the "== X"
//     blocks of the command output (progress lines above them are unordered).

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// wtmPendingEnv selects pending tests: "1"/"all" runs every group, otherwise a
// comma list of group ids ("A1,A2"). Unset = skip.
const wtmPendingEnv = "CTX_OPTIMIZE_WORKTREE_PENDING"

const wtmADR = "openspec/changes/2026-11-29-worktree-aware-store/proposal.md"

// pendingADR is THE one skip helper for behaviour the ADR asks for and the
// code does not have yet. id is the ADR decision: A1 own key per linked
// worktree, A2 freshness includes the current checkout, B0 module reuse by
// hardlink, C1 store gc. The implementing PR deletes the call.
func pendingADR(t *testing.T, id string) {
	t.Helper()
	v := strings.TrimSpace(os.Getenv(wtmPendingEnv))
	// "1"/"all" select the ADR groups; GAP (a gap observed on today's code, not
	// an ADR decision) is only ever selected by name.
	if (v == "1" || strings.EqualFold(v, "all")) && id != "GAP" {
		return
	}
	for _, g := range strings.Split(v, ",") {
		if g = strings.TrimSpace(g); g != "" && strings.EqualFold(g, id) {
			return
		}
	}
	t.Skipf("pending ADR decision %s (%s); set %s=1 (or %s) to run", id, wtmADR, wtmPendingEnv, id)
}

// ---- environment ----

func wtmReal(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// wtmIsolate pins everything git and the CLI would otherwise read from the
// machine: HOME, global git config, committer identity, the machine-global
// store root and grammar dir. Skips (does not fail) when git is missing.
func wtmIsolate(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	home := wtmReal(t, t.TempDir())
	empty := filepath.Join(home, "gitconfig-empty")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"HOME":                         home,
		"XDG_CONFIG_HOME":              filepath.Join(home, ".config"),
		"GIT_CONFIG_GLOBAL":            empty,
		"GIT_CONFIG_NOSYSTEM":          "1",
		"GIT_AUTHOR_NAME":              "wtm",
		"GIT_AUTHOR_EMAIL":             "wtm@example.com",
		"GIT_COMMITTER_NAME":           "wtm",
		"GIT_COMMITTER_EMAIL":          "wtm@example.com",
		"GIT_TERMINAL_PROMPT":          "0",
		"CTX_OPTIMIZE_NO_AUTO_INSTALL": "1",
		"CTX_OPTIMIZE_AUTOSYNC":        "off",
		"CTX_OPTIMIZE_GRAMMARS":        filepath.Join(home, "grammars"),
		"CTX_OPTIMIZE_CACHE_DIR":       filepath.Join(home, "wasm-cache"),
		// A sentinel: any verb that forgets --store lands here, never in ~/ctxoptimize.
		"CTX_OPTIMIZE_STORE": filepath.Join(home, "sentinel-store"),
	} {
		t.Setenv(k, v)
	}
}

// ---- git ----

func wtmGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := wtmGitErr(dir, nil, args...)
	if err != nil {
		t.Fatalf("git %v (in %s): %v\n%s", args, dir, err, out)
	}
	return out
}

func wtmGitErr(dir string, extraEnv []string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-c", "protocol.file.allow=always"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), extraEnv...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// wtmCommitAll stages everything and commits with a date derived from the
// commit count, so every clone of the same history agrees on every sha.
func wtmCommitAll(t *testing.T, dir, msg string) string {
	t.Helper()
	n := 0
	if out, err := wtmGitErr(dir, nil, "rev-list", "--count", "HEAD"); err == nil {
		fmt.Sscanf(strings.TrimSpace(out), "%d", &n)
	}
	d := fmt.Sprintf("2026-01-02T03:%02d:00+00:00", n%60)
	wtmGit(t, dir, "add", "-A")
	if out, err := wtmGitErr(dir, []string{"GIT_AUTHOR_DATE=" + d, "GIT_COMMITTER_DATE=" + d}, "commit", "-q", "-m", msg); err != nil {
		t.Fatalf("git commit: %v\n%s", err, out)
	}
	return strings.TrimSpace(wtmGit(t, dir, "rev-parse", "HEAD"))
}

func wtmWrite(t *testing.T, dir, rel, body string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func wtmApply(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		if body == "" {
			os.Remove(filepath.Join(dir, filepath.FromSlash(rel)))
			continue
		}
		wtmWrite(t, dir, rel, body)
	}
}

// ---- CLI ----

func wtmRun(args ...string) (string, int) {
	var out, errb bytes.Buffer
	code := Run(args, &out, &errb)
	return out.String() + errb.String(), code
}

func wtmOK(t *testing.T, args ...string) string {
	t.Helper()
	out, code := wtmRun(args...)
	if code != 0 {
		t.Fatalf("%v: exit %d\n%s", args, code, out)
	}
	return out
}

// ---- fixtures ----

// wtmFixture is one codebase shape. Commits: c1 = files + scaffold, then one
// commit per entry of later (path -> content, "" deletes). Head = last.
type wtmFixture struct {
	name    string
	dirName string            // main checkout directory basename
	files   map[string]string // c1 tree (before scaffold)
	later   []map[string]string
	scan    bool     // init --scan --yes: multi-module config
	noInit  bool     // never scaffold: no config anywhere (basename key; gathered with add)
	pinned  string   // config "name" override written after init
	modules []string // module dirs of a multi-module fixture (sorted), else nil
	touched []string // module labels whose content differs between c1 and head ("." = single module)

	editFile, editAppend string // uncommitted edit (appended text) inside editModule
	editModule           string // module label the edit belongs to ("." single)
	ignoredFile          string // untracked, gitignored by c1's .gitignore; created before main's first gather
	ignoredBody          string
	ignoreRule           string // the .gitignore line that hides ignoredFile
}

// key is the store key today's code gives the main checkout: the config name
// (init writes the directory basename, or the pin) sanitized the way the store
// does it (anything outside [A-Za-z0-9._-] becomes '-', ends trimmed of '-.').
func (fx *wtmFixture) key() string {
	n := fx.dirName
	if fx.pinned != "" {
		n = fx.pinned
	}
	return strings.Trim(regexp.MustCompile("[^A-Za-z0-9._-]").ReplaceAllString(n, "-"), "-.")
}

func (fx *wtmFixture) verb() string {
	if fx.noInit {
		return "add"
	}
	return "up"
}

// wtmEdit is one working-tree file write, applied identically to the
// checkout under test and to its oracle clone.
type wtmEdit struct{ path, body string }

func wtmEditsKey(es []wtmEdit) string {
	h := sha256.New()
	for _, e := range es {
		fmt.Fprintf(h, "%s\x00%s\x00", e.path, e.body)
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// ---- world ----

type wtmWorld struct {
	t     *testing.T
	fx    *wtmFixture
	root  string // real path of the scenario temp dir
	main  string // the main checkout
	store string // the shared store root (explicit --store everywhere)
	shas  []string
	seq   int
}

// wtmBuild creates the repo (git init, scaffold, commits), cold-gathers main
// into w.store and checks the verbs left the tree clean.
func wtmBuild(t *testing.T, fx *wtmFixture) *wtmWorld {
	t.Helper()
	return wtmBuildWith(t, fx, "")
}

// wtmBuildWith builds into an existing shared store root when store != ""
// (only for noInit fixtures: the scaffold step wipes a store it created).
func wtmBuildWith(t *testing.T, fx *wtmFixture, store string) *wtmWorld {
	t.Helper()
	w := &wtmWorld{t: t, fx: fx, root: wtmReal(t, t.TempDir())}
	w.store = filepath.Join(w.root, "store")
	if store != "" {
		w.store = store
	}
	w.main = filepath.Join(w.root, fx.dirName)
	if err := os.MkdirAll(w.main, 0o755); err != nil {
		t.Fatal(err)
	}
	wtmGit(t, w.main, "init", "-q", "-b", "main")
	wtmApply(t, w.main, fx.files)
	wtmWrite(t, w.main, ".gitignore", fx.ignoreRule+"\n")
	if !fx.noInit {
		args := []string{"init", "--path", w.main, "--store", w.store}
		if fx.scan {
			args = append(args, "--scan", "--yes")
		}
		wtmOK(t, args...)
		if fx.pinned != "" {
			cfgPath := filepath.Join(w.main, ".ctxoptimize", "config.json")
			var cfg map[string]any
			b, err := os.ReadFile(cfgPath)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(b, &cfg); err != nil {
				t.Fatal(err)
			}
			cfg["name"] = fx.pinned
			nb, _ := json.MarshalIndent(cfg, "", "  ")
			if err := os.WriteFile(cfgPath, append(nb, '\n'), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	w.shas = append(w.shas, wtmCommitAll(t, w.main, "c1"))
	for i, files := range fx.later {
		wtmApply(t, w.main, files)
		w.shas = append(w.shas, wtmCommitAll(t, w.main, fmt.Sprintf("c%d", i+2)))
	}
	// init's own store dir (an empty manifest, under the key init saw BEFORE the
	// pin was written) is not a gather: drop the whole root so every store dir
	// that exists later was written by a real gather.
	if store == "" {
		os.RemoveAll(w.store)
	}
	if fx.ignoredFile != "" {
		wtmWrite(t, w.main, fx.ignoredFile, fx.ignoredBody)
	}
	w.gather(w.main)
	wtmAssertClean(t, w.main, fx.verb())
	return w
}

func (w *wtmWorld) head() string { return w.shas[len(w.shas)-1] }
func (w *wtmWorld) base() string { return w.shas[0] }

// gather runs the fixture's verb on dir against the shared store.
func (w *wtmWorld) gather(dir string) string {
	w.t.Helper()
	if w.fx.noInit {
		return wtmOK(w.t, "add", dir, "--path", dir, "--store", w.store)
	}
	return wtmOK(w.t, "up", "--path", dir, "--store", w.store)
}

func (w *wtmWorld) add(dir string) string {
	w.t.Helper()
	return wtmOK(w.t, "add", dir, "--path", dir, "--store", w.store)
}

func (w *wtmWorld) fresh(dir string) (string, int) {
	return wtmRun("fresh", "--path", dir, "--store", w.store)
}

// wtmEmulateEnv switches worktree() to a SELF-CHECK mode: instead of a linked
// worktree it makes a plain clone whose uncommitted config.json carries a
// distinct store name, which is what A1 would give a worktree. With it set,
// the pending scenarios that need only A1 can be run to prove the TESTS can
// go green (it says nothing about the product). B0 / C1 / A2 stay red.
const wtmEmulateEnv = "CTX_OPTIMIZE_WORKTREE_EMULATE_A1"

// worktree creates a linked worktree directory root/<name> at ref.
func (w *wtmWorld) worktree(name, ref string, detach bool) string {
	w.t.Helper()
	w.seq++
	p := filepath.Join(w.root, name)
	if os.Getenv(wtmEmulateEnv) == "1" && !w.fx.noInit {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			w.t.Fatal(err)
		}
		wtmGit(w.t, w.root, "clone", "-q", "--local", w.main, p)
		wtmGit(w.t, p, "checkout", "-q", "--detach", ref)
		cfgPath := filepath.Join(p, ".ctxoptimize", "config.json")
		var cfg map[string]any
		b, err := os.ReadFile(cfgPath)
		if err != nil {
			w.t.Fatal(err)
		}
		if err := json.Unmarshal(b, &cfg); err != nil {
			w.t.Fatal(err)
		}
		cfg["name"] = fmt.Sprintf("%s--wt-emu%d", w.fx.key(), w.seq)
		nb, _ := json.MarshalIndent(cfg, "", "  ")
		if err := os.WriteFile(cfgPath, append(nb, '\n'), 0o644); err != nil {
			w.t.Fatal(err)
		}
		return wtmReal(w.t, p)
	}
	if detach {
		wtmGit(w.t, w.main, "worktree", "add", "-q", "--detach", p, ref)
	} else {
		wtmGit(w.t, w.main, "worktree", "add", "-q", "-b", fmt.Sprintf("wtm-branch-%d", w.seq), p, ref)
	}
	return wtmReal(w.t, p)
}

func (w *wtmWorld) mainKey() string { return w.fx.key() }

func (w *wtmWorld) mainDir() string { return filepath.Join(w.store, w.mainKey()) }

// edits builds the fixture's standard uncommitted edit against dir's content.
func (w *wtmWorld) edits(dir string) []wtmEdit {
	w.t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(w.fx.editFile)))
	if err != nil && !os.IsNotExist(err) {
		w.t.Fatal(err)
	}
	return []wtmEdit{{w.fx.editFile, string(b) + w.fx.editAppend}}
}

func wtmApplyEdits(t *testing.T, dir string, es []wtmEdit) {
	t.Helper()
	for _, e := range es {
		wtmWrite(t, dir, e.path, e.body)
	}
}

// wtmAssertClean: the verb must not write into the tree it gathers (rule 2).
func wtmAssertClean(t *testing.T, dir, verb string) {
	t.Helper()
	if st := strings.TrimSpace(wtmGit(t, dir, "status", "--porcelain")); st != "" {
		t.Fatalf("%q left the tree dirty (the same-file-set rule is broken):\n%s", verb, st)
	}
}

// ---- store reading ----

// wtmTopDirs lists the store root's repo directories (files like audit.ndjson skipped).
func wtmTopDirs(t *testing.T, store string) []string {
	t.Helper()
	ents, err := os.ReadDir(store)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// wtmGraph returns every module's graph/nodes.ndjson and graph/edges.ndjson
// under storeRoot/key, keyed by path relative to the key dir.
func wtmGraph(t *testing.T, store, key string) map[string]string {
	t.Helper()
	base := filepath.Join(store, filepath.FromSlash(key))
	out := map[string]string{}
	err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "index" || d.Name() == "wiki" {
				return filepath.SkipDir
			}
			return nil
		}
		if (d.Name() == "nodes.ndjson" || d.Name() == "edges.ndjson") && filepath.Base(filepath.Dir(p)) == "graph" {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(base, p)
			out[filepath.ToSlash(rel)] = string(b)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("reading graph under %s: %v", base, err)
	}
	return out
}

// wtmDiffGraph returns "" when a and b are byte-identical, else a description.
func wtmDiffGraph(a, b map[string]string) string {
	var problems []string
	keys := map[string]bool{}
	for k := range a {
		keys[k] = true
	}
	for k := range b {
		keys[k] = true
	}
	var ks []string
	for k := range keys {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	for _, k := range ks {
		av, aok := a[k]
		bv, bok := b[k]
		switch {
		case !aok:
			problems = append(problems, k+": only in the right-hand store")
		case !bok:
			problems = append(problems, k+": only in the left-hand store")
		case av != bv:
			problems = append(problems, k+": "+wtmFirstDiff(av, bv))
		}
	}
	return strings.Join(problems, "\n")
}

func wtmFirstDiff(a, b string) string {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := 0; i < len(al) && i < len(bl); i++ {
		if al[i] != bl[i] {
			return fmt.Sprintf("line %d differs:\n  left : %.200s\n  right: %.200s", i+1, al[i], bl[i])
		}
	}
	return fmt.Sprintf("length differs (%d vs %d lines)", len(al), len(bl))
}

// wtmSnap hashes every file under dir (rel path -> sha256), the strictest
// statement of "this store did not move".
func wtmSnap(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		s := sha256.Sum256(b)
		out[filepath.ToSlash(rel)] = hex.EncodeToString(s[:6])
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return out
}

func wtmDiffSnap(a, b map[string]string) string {
	var ds []string
	for k, v := range a {
		if bv, ok := b[k]; !ok {
			ds = append(ds, "removed: "+k)
		} else if bv != v {
			ds = append(ds, "changed: "+k)
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			ds = append(ds, "added: "+k)
		}
	}
	sort.Strings(ds)
	return strings.Join(ds, "\n")
}

// ownKey returns the ONE store dir a worktree operation created beside the
// ones in before. It never inspects the key's spelling (ADR leaves the format
// to the build).
func (w *wtmWorld) ownKey(before []string) string {
	w.t.Helper()
	seen := map[string]bool{}
	for _, b := range before {
		seen[b] = true
	}
	var fresh []string
	for _, a := range wtmTopDirs(w.t, w.store) {
		if !seen[a] {
			fresh = append(fresh, a)
		}
	}
	if len(fresh) != 1 {
		w.t.Fatalf("ADR A1: a linked worktree must gather into its OWN store dir beside main's %q. new top-level store dirs: %v (before: %v) — today the worktree shares main's key", w.mainKey(), fresh, before)
	}
	if fresh[0] == w.mainKey() {
		w.t.Fatalf("ADR A1: worktree store key equals main's key %q", fresh[0])
	}
	return fresh[0]
}

// ---- modules re-gathered ----

// wtmUnchangedMarker is the line add prints for a module it skipped. (The bare
// word "unchanged" also appears in "git-history: unchanged (HEAD same)" lines
// of modules that DID re-gather.)
const wtmUnchangedMarker = "source tree matches last gather"

// wtmRegathered parses the "== label" blocks of a multi-module add and returns
// the labels that really gathered (no "unchanged" line). The root residual "."
// and "navigator" are left out on purpose: the residual is forced today and
// ADR 6.3 item 1 leaves that undecided.
func wtmRegathered(out string) []string {
	var got []string
	label, body := "", []string{}
	flush := func() {
		if label == "" || label == "." || label == "navigator" {
			return
		}
		if !strings.Contains(strings.Join(body, "\n"), wtmUnchangedMarker) {
			got = append(got, label)
		}
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "== ") {
			flush()
			label, body = strings.TrimSpace(strings.TrimPrefix(l, "== ")), nil
			continue
		}
		body = append(body, l)
	}
	flush()
	sort.Strings(got)
	return got
}

// ---- query battery ----

type wtmOracle struct {
	graph   map[string]string
	battery string
	label   string
}

var wtmOracles = map[string]*wtmOracle{}

// wtmPickLabel picks, deterministically, the label of the declaration with
// the smallest node id among functions, methods and classes, so every checkout
// of the same graph runs the same queries.
func wtmPickLabel(g map[string]string) string {
	bestID, bestLabel := "", ""
	for p, body := range g {
		if !strings.HasSuffix(p, "nodes.ndjson") {
			continue
		}
		for _, l := range strings.Split(body, "\n") {
			if l == "" {
				continue
			}
			var m map[string]any
			if json.Unmarshal([]byte(l), &m) != nil {
				continue
			}
			id, _ := m["id"].(string)
			kind, _ := m["kind"].(string)
			label, _ := m["label"].(string)
			if (kind == "function" || kind == "method" || kind == "class") && label != "" && (bestID == "" || id < bestID) {
				bestID, bestLabel = id, label
			}
		}
	}
	if bestLabel != "" {
		return bestLabel
	}
	// prose/manifest-only repos have no function: any non-file node will do.
	for p, body := range g {
		if !strings.HasSuffix(p, "nodes.ndjson") {
			continue
		}
		for _, l := range strings.Split(body, "\n") {
			var m map[string]any
			if l == "" || json.Unmarshal([]byte(l), &m) != nil {
				continue
			}
			id, _ := m["id"].(string)
			kind, _ := m["kind"].(string)
			label, _ := m["label"].(string)
			if kind != "file" && label != "" && (bestID == "" || id < bestID) {
				bestID, bestLabel = id, label
			}
		}
	}
	return bestLabel
}

// wtmBattery runs a fixed set of read verbs against (repo, store) and returns
// the normalized output: the repo and store paths are replaced so two
// checkouts of the same graph produce the same text.
func wtmBattery(t *testing.T, repo, store, label string) string {
	t.Helper()
	var b strings.Builder
	verbs := [][]string{
		{"query", label},
		{"card", label},
		{"nodes", "--kind", "file"},
		{"hubs"},
	}
	for _, v := range verbs {
		args := append(append([]string{}, v...), "--path", repo, "--store", store)
		out, code := wtmRun(args...)
		fmt.Fprintf(&b, "$ %s (exit %d)\n%s\n", strings.Join(v, " "), code, out)
	}
	s := b.String()
	s = strings.ReplaceAll(s, store, "<STORE>")
	s = strings.ReplaceAll(s, repo, "<REPO>")
	return s
}

// wtmOracleFor returns the cold gather of sha (plus working-tree edits) in a
// PLAIN clone, made with the fixture's verb. Cached per fixture+sha+edits.
func (w *wtmWorld) oracleFor(sha string, edits []wtmEdit) *wtmOracle {
	w.t.Helper()
	ck := w.fx.name + "|" + sha + "|" + wtmEditsKey(edits)
	if o, ok := wtmOracles[ck]; ok {
		return o
	}
	w.seq++
	dir := filepath.Join(w.root, fmt.Sprintf("oracle-%d", w.seq))
	clone := filepath.Join(dir, w.fx.dirName)
	store := filepath.Join(dir, "store")
	wtmGit(w.t, w.root, "clone", "-q", "--local", w.main, clone)
	wtmGit(w.t, clone, "checkout", "-q", "--detach", sha)
	wtmApplyEdits(w.t, clone, edits)
	if w.fx.noInit {
		wtmOK(w.t, "add", clone, "--path", clone, "--store", store)
	} else {
		wtmOK(w.t, "up", "--path", clone, "--store", store)
	}
	if len(edits) == 0 {
		wtmAssertClean(w.t, clone, "the oracle gather")
	}
	g := wtmGraph(w.t, store, w.fx.key())
	label := wtmPickLabel(g)
	o := &wtmOracle{graph: g, label: label, battery: wtmBattery(w.t, clone, store, label)}
	wtmOracles[ck] = o
	return o
}
