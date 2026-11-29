package app

// Worktree-aware stores: the regression matrix (scenarios).
//
// ADR section 8 scenarios 2 to 9 as functions over a wtmWorld. The hermetic
// table (worktree_matrix_test.go) and the corpus tier
// (worktree_matrix_corpus_test.go) run the SAME functions, so "across
// codebases" means the same assertions on 6 synthetic shapes and on real
// repositories.
//
// Every scenario here is PENDING: its leaf calls pendingADR(t, group) first.
// Scenario 1 (main checkout unchanged) is the pin group and lives in
// worktree_matrix_pins_test.go.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

type wtmScenario struct {
	id          string // leaf name
	group       string // ADR decision: A1 A2 B0 C1
	dirtiesMain bool   // corpus runner restores main after it
	needsMulti  bool   // only meaningful on a multi-module fixture
	run         func(t *testing.T, w *wtmWorld)
}

// wtmScenarios is the ordered list (ADR section 8 numbering in the comments).
var wtmScenarios = []wtmScenario{
	{id: "s2-same-commit", group: "A1", run: wtmS2SameCommit},
	{id: "s3-other-commit", group: "A1", run: wtmS3OtherCommit},
	{id: "s4a-main-untouched-by-worktree-add", group: "A1", run: wtmS4aMainUntouchedByAdd},
	{id: "s4b-main-untouched-by-worktree-up-and-queries", group: "A1", run: wtmS4bMainUntouchedByUpAndQueries},
	{id: "s5-edit-in-worktree", group: "A1", run: wtmS5EditInWorktree},
	{id: "s6-main-edited-after-seed", group: "A1", dirtiesMain: true, run: wtmS6MainEditedAfterSeed},
	{id: "s7-queries-match-cold", group: "A1", run: wtmS7QueriesMatchCold},
	{id: "s8a-dirty-module-in-main", group: "B0", dirtiesMain: true, run: wtmS8aDirtyModuleInMain},
	{id: "s8c-uncommitted-edit-in-worktree", group: "B0", run: wtmS8cUncommittedEditInWorktree},
	{id: "s8b-root-gitignore-change", group: "B0", run: wtmS8bRootGitignoreChange},
	{id: "s9-gc-lists-removed-worktree", group: "C1", run: wtmS9GC},
	{id: "a2-copy-is-not-fresh", group: "A2", dirtiesMain: true, run: wtmA2CopyIsNotFresh},
	{id: "b0-non-graph-files-never-linked", group: "B0", run: wtmB0NonGraphNeverLinked},
}

// wtmB0Scenarios need a multi-module fixture.
var wtmB0Scenarios = []wtmScenario{
	{id: "b0-same-commit-links-graph-files", group: "B0", needsMulti: true, run: wtmB0SameCommitLinks},
	{id: "b0-other-commit-never-links-changed-modules", group: "B0", needsMulti: true, run: wtmB0OtherCommitLinks},
	{id: "b0-history-rider-keeps-cochange-honest", group: "B0", needsMulti: true, run: wtmB0HistoryRider},
}

// ---- shared steps ----

// gatherWT adds a worktree at ref, gathers it with the fixture's verb and
// returns (worktree dir, its own store key). Fails with the ADR A1 message
// when the gather did not land in a store dir of its own.
func (w *wtmWorld) gatherWT(name, ref string) (wt, key, out string) {
	w.t.Helper()
	before := wtmTopDirs(w.t, w.store)
	wt = w.worktree(name, ref, false)
	out = w.gather(wt)
	key = w.ownKey(before)
	return wt, key, out
}

func (w *wtmWorld) requireSameGraph(what string, a, b map[string]string) {
	w.t.Helper()
	if d := wtmDiffGraph(a, b); d != "" {
		w.t.Fatalf("%s: graph is not byte-identical to the cold gather:\n%s", what, d)
	}
}

func (w *wtmWorld) requireMainUntouched(snap map[string]string, what string) {
	w.t.Helper()
	if d := wtmDiffSnap(snap, wtmSnap(w.t, w.mainDir())); d != "" {
		w.t.Fatalf("%s changed main's store %q (it must stay byte-unchanged):\n%s", what, w.mainKey(), d)
	}
}

// freshJSON runs fresh --json and returns its exit code and recorded paths.
func (w *wtmWorld) freshJSON(dir string) (int, []string, string) {
	w.t.Helper()
	out, code := wtmRun("fresh", "--path", dir, "--store", w.store, "--json")
	var fj struct {
		Fresh     string `json:"fresh"`
		Freshness []struct {
			Path string `json:"path"`
		} `json:"freshness"`
	}
	i := strings.Index(out, "{")
	if i >= 0 {
		_ = json.Unmarshal([]byte(out[i:]), &fj)
	}
	var paths []string
	for _, f := range fj.Freshness {
		paths = append(paths, f.Path)
	}
	return code, paths, out
}

func wtmSamePath(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	if err1 != nil || err2 != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}

// ---- scenario 2: worktree at the same commit ----

func wtmS2SameCommit(t *testing.T, w *wtmWorld) {
	snap := wtmSnap(t, w.mainDir())
	wt, key, _ := w.gatherWT("wt-same", w.head())
	w.requireSameGraph("worktree at main's commit vs main", wtmGraph(t, w.store, key), wtmGraph(t, w.store, w.mainKey()))
	w.requireMainUntouched(snap, "gathering a worktree at the same commit")

	// up and fresh must report on THIS checkout, not on main's record.
	code, paths, out := w.freshJSON(wt)
	if code != 0 {
		t.Fatalf("fresh in the just-gathered worktree: exit %d, want 0\n%s", code, out)
	}
	found := false
	for _, p := range paths {
		if wtmSamePath(p, wt) {
			found = true
		}
		if wtmSamePath(p, w.main) {
			t.Fatalf("fresh in the worktree reported main's checkout %s as its source:\n%s", w.main, out)
		}
	}
	if !found {
		t.Fatalf("fresh in the worktree must report the worktree %s as a recorded source; got %v\n%s", wt, paths, out)
	}
	// status names the worktree's own store dir.
	st, _ := wtmRun("status", "--path", wt, "--store", w.store)
	if !strings.Contains(st, filepath.Join(w.store, key)) {
		t.Fatalf("status in the worktree must name its own store %s:\n%s", filepath.Join(w.store, key), st)
	}
}

// ---- scenario 3: worktree at another commit ----

func wtmS3OtherCommit(t *testing.T, w *wtmWorld) {
	snap := wtmSnap(t, w.mainDir())
	before := wtmTopDirs(t, w.store)
	wt := w.worktree("wt-older", w.base(), false)

	// Before anything is gathered for this checkout: main's record is fresh,
	// the worktree is 2 commits behind it. The verdict must not be Fresh.
	out, code := w.fresh(wt)
	if code == 0 || strings.Contains(out, "up to date") {
		t.Fatalf("fresh in a worktree at an OLDER commit says %q (exit %d): the verdict came from main's record, not this checkout", strings.TrimSpace(out), code)
	}
	upOut := w.gather(wt)
	if strings.Contains(upOut, "up to date") {
		t.Fatalf("%s in a worktree at an older commit printed 'up to date' without gathering:\n%s", w.fx.verb(), upOut)
	}
	key := w.ownKey(before)
	cold := w.oracleFor(w.base(), nil)
	got := wtmGraph(t, w.store, key)
	w.requireSameGraph("worktree at c1", got, cold.graph)
	if wtmDiffGraph(got, wtmGraph(t, w.store, w.mainKey())) == "" {
		t.Fatalf("fixture error: the older commit and head have the same graph, scenario cannot tell them apart")
	}
	w.requireMainUntouched(snap, "gathering a worktree at another commit")
}

// ---- scenario 4: main's store byte-unchanged ----

// s4a is the form that bites today: 'add' in a worktree at another commit
// writes into main's key and replaces its graph.
func wtmS4aMainUntouchedByAdd(t *testing.T, w *wtmWorld) {
	snap := wtmSnap(t, w.mainDir())
	before := wtmTopDirs(t, w.store)
	wt := w.worktree("wt-add", w.base(), false)
	w.add(wt)
	w.requireMainUntouched(snap, "'add' in a worktree at another commit")
	key := w.ownKey(before)
	w.requireSameGraph("worktree gathered with add", wtmGraph(t, w.store, key), w.oracleFor(w.base(), nil).graph)
}

// s4b: the contract after 'up', and after read verbs ran against the worktree
// (they append usage files; those must land in the worktree's store).
func wtmS4bMainUntouchedByUpAndQueries(t *testing.T, w *wtmWorld) {
	snap := wtmSnap(t, w.mainDir())
	before := wtmTopDirs(t, w.store)
	wt := w.worktree("wt-queries", w.base(), false)
	w.gather(wt)
	label := w.oracleFor(w.base(), nil).label
	wtmBattery(t, wt, w.store, label)
	w.fresh(wt)
	wtmRun("status", "--path", wt, "--store", w.store)
	w.requireMainUntouched(snap, "up + queries in a worktree")
	w.ownKey(before)
}

// ---- scenario 5: one file edited in the worktree ----

func wtmS5EditInWorktree(t *testing.T, w *wtmWorld) {
	snap := wtmSnap(t, w.mainDir())
	wt, key, _ := w.gatherWT("wt-edit", w.head())
	edits := w.edits(wt)
	wtmApplyEdits(t, wt, edits)
	out := w.add(wt)
	w.requireSameGraph("worktree after one edited file", wtmGraph(t, w.store, key), w.oracleFor(w.head(), edits).graph)
	wtmExpectRegathered(t, w, out)
	w.requireMainUntouched(snap, "editing and re-gathering in a worktree")
}

// wtmExpectRegathered: a multi-module fixture re-gathers exactly the edited
// module (the residual "." and the navigator are not asserted: ADR 6.3 item 1);
// a single-module one must not short-circuit.
func wtmExpectRegathered(t *testing.T, w *wtmWorld, out string) {
	t.Helper()
	if len(w.fx.modules) > 0 {
		got := wtmRegathered(out)
		want := append([]string{w.fx.editModule}, w.fx.regatherExtra...)
		sort.Strings(want)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("re-gathered modules = %v, want exactly %v\n%s", got, want, out)
		}
		return
	}
	if strings.Contains(out, wtmUnchangedMarker) {
		t.Fatalf("an edited tree must re-gather, not short-circuit:\n%s", out)
	}
}

// ---- scenario 6: the reverse ----

func wtmS6MainEditedAfterSeed(t *testing.T, w *wtmWorld) {
	wt, key, _ := w.gatherWT("wt-seeded", w.head())
	wtSnap := wtmSnap(t, filepath.Join(w.store, key))
	edits := w.edits(w.main)
	wtmApplyEdits(t, w.main, edits)
	out := w.add(w.main)
	w.requireSameGraph("main after its own edit", wtmGraph(t, w.store, w.mainKey()), w.oracleFor(w.head(), edits).graph)
	wtmExpectRegathered(t, w, out)
	if d := wtmDiffSnap(wtSnap, wtmSnap(t, filepath.Join(w.store, key))); d != "" {
		t.Fatalf("re-gathering MAIN changed the worktree's store %q (must be byte-unchanged):\n%s", key, d)
	}
	_ = wt
}

// ---- scenario 7: queries ----

func wtmS7QueriesMatchCold(t *testing.T, w *wtmWorld) {
	wt, _, _ := w.gatherWT("wt-queries-cold", w.base())
	cold := w.oracleFor(w.base(), nil)
	got := wtmBattery(t, wt, w.store, cold.label)
	if got != cold.battery {
		t.Fatalf("query/card/nodes/hubs output from the worktree's store differs from the cold store:\n%s", wtmFirstDiff(got, cold.battery))
	}
}

// ---- scenario 8: uncommitted change and root .gitignore ----

// s8a: main's store was written from a DIRTY module; a worktree must not reuse it.
func wtmS8aDirtyModuleInMain(t *testing.T, w *wtmWorld) {
	edits := w.edits(w.main)
	wtmApplyEdits(t, w.main, edits)
	w.add(w.main)
	snap := wtmSnap(t, w.mainDir())
	wt, key, _ := w.gatherWT("wt-clean", w.head())
	_ = wt
	clean := w.oracleFor(w.head(), nil)
	w.requireSameGraph("worktree gathered while main held an uncommitted edit", wtmGraph(t, w.store, key), clean.graph)
	w.requireMainUntouched(snap, "gathering a worktree")
	if len(w.fx.modules) > 0 {
		rel := filepath.Join(filepath.FromSlash(w.fx.editModule), "graph", "nodes.ndjson")
		if wtmSameFile(t, filepath.Join(w.store, key, rel), filepath.Join(w.mainDir(), rel)) {
			t.Fatalf("module %s was written from an uncommitted edit in main and must not be hardlinked into the worktree", w.fx.editModule)
		}
	}
}

// s8c: the literal case: an uncommitted edit to a TRACKED file in the
// worktree, present before the worktree's first gather. Main's store is clean
// and matches HEAD, so the edited module must still not be taken from it.
func wtmS8cUncommittedEditInWorktree(t *testing.T, w *wtmWorld) {
	before := wtmTopDirs(t, w.store)
	wt := w.worktree("wt-dirty", w.head(), false)
	edits := w.edits(wt)
	wtmApplyEdits(t, wt, edits)
	w.gather(wt)
	key := w.ownKey(before)
	w.requireSameGraph("worktree gathered with an uncommitted edit", wtmGraph(t, w.store, key), w.oracleFor(w.head(), edits).graph)
	if len(w.fx.modules) > 0 {
		rel := filepath.Join(filepath.FromSlash(w.fx.editModule), "graph", "nodes.ndjson")
		if wtmSameFile(t, filepath.Join(w.store, key, rel), filepath.Join(w.mainDir(), rel)) {
			t.Fatalf("module %s has an uncommitted edit in the worktree and must not be hardlinked from main", w.fx.editModule)
		}
	}
}

// s8b: the root .gitignore stops hiding an untracked file in the worktree.
// (The direction tested: main's gather hid the file via .gitignore, the
// worktree's checkout no longer does. ignore.New hides UNTRACKED files only, so
// this is the only direction a .gitignore change can matter.) The
// tree under git is identical to main's, so a git-diff reuse test says
// "unchanged"; the graph must still gain the file.
func wtmS8bRootGitignoreChange(t *testing.T, w *wtmWorld) {
	if w.fx.ignoredFile == "" {
		t.Skip("fixture has no ignored file")
	}
	before := wtmTopDirs(t, w.store)
	wt := w.worktree("wt-ignore", w.head(), false)
	edits := []wtmEdit{{".gitignore", "# rule removed in this checkout\n"}, {w.fx.ignoredFile, w.fx.ignoredBody}}
	wtmApplyEdits(t, wt, edits)
	w.gather(wt)
	key := w.ownKey(before)
	want := w.oracleFor(w.head(), edits)
	joined := strings.Join(mapValues(want.graph), "\n")
	// (module graphs spell paths relative to the module, so match the tail)
	if !strings.Contains(joined, "tmpgen/"+filepath.Base(w.fx.ignoredFile)) {
		t.Fatalf("fixture error: the oracle does not contain %s even with the ignore rule removed", w.fx.ignoredFile)
	}
	w.requireSameGraph("worktree whose root .gitignore changed", wtmGraph(t, w.store, key), want.graph)
}

func mapValues(m map[string]string) []string {
	var out []string
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// ---- scenario 9: gc ----

// wtmStoreGC runs the C1 verb. MARKED GUESS: ADR section 4 names
// "ctx-optimize store gc", dry run by default, --yes deletes; the flag spelling
// and output format are not specified. This helper is the only place that
// knows them.
func wtmStoreGC(w *wtmWorld, yes bool) (string, int) {
	args := []string{"store", "gc", "--store", w.store}
	if yes {
		args = append(args, "--yes")
	}
	out, code := wtmRun(args...)
	return strings.ReplaceAll(out, w.store, "<STORE>"), code
}

func wtmMentions(out, key string) bool {
	re := regexp.MustCompile("(^|[^A-Za-z0-9._-])" + regexp.QuoteMeta(key) + "([^A-Za-z0-9._-]|$)")
	return re.MatchString(out)
}

func wtmS9GC(t *testing.T, w *wtmWorld) {
	wtGone, keyGone, _ := w.gatherWT("wt-gc-gone", w.head())
	_, keyLive, _ := w.gatherWT("wt-gc-live", w.head())
	mainSnap := wtmSnap(t, w.mainDir())
	liveSnap := wtmSnap(t, filepath.Join(w.store, keyLive))

	// Both worktrees exist: nothing is orphaned.
	out, code := wtmStoreGC(w, false)
	if code != 0 || wtmMentions(out, keyGone) || wtmMentions(out, keyLive) {
		t.Fatalf("gc (dry run) while both worktrees exist: exit %d, must list neither %q nor %q:\n%s", code, keyGone, keyLive, out)
	}
	wtmGit(t, w.main, "worktree", "remove", "--force", wtGone)

	out, code = wtmStoreGC(w, false)
	if code != 0 {
		t.Fatalf("store gc exit %d:\n%s", code, out)
	}
	if !wtmMentions(out, keyGone) {
		t.Fatalf("store gc must list the removed worktree's store %q:\n%s", keyGone, out)
	}
	if wtmMentions(out, keyLive) || wtmMentions(out, w.mainKey()) {
		t.Fatalf("store gc must list ONLY the removed worktree's store; it also names the live worktree %q or main %q:\n%s", keyLive, w.mainKey(), out)
	}
	if _, err := os.Stat(filepath.Join(w.store, keyGone)); err != nil {
		t.Fatalf("a dry run (no --yes) deleted %q: %v", keyGone, err)
	}
	if out, code = wtmStoreGC(w, true); code != 0 {
		t.Fatalf("store gc --yes exit %d:\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(w.store, keyGone)); !os.IsNotExist(err) {
		t.Fatalf("store gc --yes left %q behind (err=%v)", keyGone, err)
	}
	w.requireMainUntouched(mainSnap, "store gc --yes")
	if d := wtmDiffSnap(liveSnap, wtmSnap(t, filepath.Join(w.store, keyLive))); d != "" {
		t.Fatalf("store gc --yes changed the LIVE worktree's store %q:\n%s", keyLive, d)
	}
}

// ---- A2: a checkout that is not a worktree ----

// wtmCopyTree makes a non-git copy of dir at root/<name> (no .git).
func (w *wtmWorld) copyOf(sha, name string) string {
	w.t.Helper()
	dst := filepath.Join(w.root, name)
	wtmGit(w.t, w.root, "clone", "-q", "--local", w.main, dst)
	wtmGit(w.t, dst, "checkout", "-q", "--detach", sha)
	if err := os.RemoveAll(filepath.Join(dst, ".git")); err != nil {
		w.t.Fatal(err)
	}
	return wtmReal(w.t, dst)
}

// A1 cannot see a copy: its config carries main's key. Freshness must still
// not take main's record as this checkout's.
func wtmA2CopyIsNotFresh(t *testing.T, w *wtmWorld) {
	if w.fx.noInit {
		t.Skip("a copy without a config gets its own basename key; nothing to collide")
	}
	same := w.copyOf(w.head(), "copy-same")
	if out, code := w.fresh(same); code == 0 {
		t.Fatalf("fresh in a non-git COPY of the repo (same key through the committed config) exits 0 (%q): main's record was taken for this checkout", strings.TrimSpace(out))
	}
	older := w.copyOf(w.base(), "copy-older")
	if out, code := w.fresh(older); code == 0 {
		t.Fatalf("fresh in a copy of an OLDER tree exits 0: %s", strings.TrimSpace(out))
	}
	if out := w.gather(older); strings.Contains(out, "up to date") {
		t.Fatalf("%s in a copy of an older tree says 'up to date' and gathers nothing:\n%s", w.fx.verb(), out)
	}
}

// ---- B0: reuse by hardlink ----

func wtmSameFile(t *testing.T, a, b string) bool {
	t.Helper()
	fa, err := os.Stat(a)
	if err != nil {
		t.Fatalf("stat %s: %v", a, err)
	}
	fb, err := os.Stat(b)
	if err != nil {
		t.Fatalf("stat %s: %v", b, err)
	}
	return os.SameFile(fa, fb)
}

func wtmModuleGraphFiles(mod string) []string {
	return []string{
		filepath.Join(filepath.FromSlash(mod), "graph", "nodes.ndjson"),
		filepath.Join(filepath.FromSlash(mod), "graph", "edges.ndjson"),
	}
}

func wtmB0SameCommitLinks(t *testing.T, w *wtmWorld) {
	snap := wtmSnap(t, w.mainDir())
	_, key, _ := w.gatherWT("wt-b0-same", w.head())
	w.requireSameGraph("seeded worktree", wtmGraph(t, w.store, key), wtmGraph(t, w.store, w.mainKey()))
	w.requireMainUntouched(snap, "seeding a worktree")
	for _, m := range w.fx.modules {
		for _, rel := range wtmModuleGraphFiles(m) {
			if !wtmSameFile(t, filepath.Join(w.store, key, rel), filepath.Join(w.mainDir(), rel)) {
				t.Errorf("unchanged module %s: %s must be a hardlink of main's (os.SameFile)", m, rel)
			}
		}
		for _, rel := range []string{"manifest.json", "source.json"} {
			p := filepath.Join(filepath.FromSlash(m), rel)
			if wtmSameFile(t, filepath.Join(w.store, key, p), filepath.Join(w.mainDir(), p)) {
				t.Errorf("module %s: %s is written in place and must be a COPY, not a link", m, rel)
			}
		}
	}
}

// wtmB0OtherCommitLinks: at another commit the modules whose TREE changed must
// be re-gathered, never linked. Whether an unchanged-tree module stays linked
// is deliberately NOT asserted here: with different HEADs its co-change edges
// may differ (see the history rider below, where py's tree is equal at c1 and
// head but its graph is not), so "linked" and "equal to a cold gather" cannot
// both hold for it.
func wtmB0OtherCommitLinks(t *testing.T, w *wtmWorld) {
	snap := wtmSnap(t, w.mainDir())
	_, key, _ := w.gatherWT("wt-b0-older", w.base())
	w.requireSameGraph("worktree at c1", wtmGraph(t, w.store, key), w.oracleFor(w.base(), nil).graph)
	w.requireMainUntouched(snap, "seeding a worktree at another commit")
	for _, m := range w.fx.touched {
		for _, rel := range wtmModuleGraphFiles(m) {
			if wtmSameFile(t, filepath.Join(w.store, key, rel), filepath.Join(w.mainDir(), rel)) {
				t.Errorf("module %s differs between the commits and must be re-gathered, not linked (%s)", m, rel)
			}
		}
	}
}

// wtmB0HistoryRider: the py module's TREE is identical at c1 and head, its
// HISTORY is not (fixture: changed in c2, restored in c3, so head sees 3
// shared commits and a co_changed_with edge, c1 sees 1 and none). A reused
// module may keep co-change edges only when the HEADs are equal.
func wtmB0HistoryRider(t *testing.T, w *wtmWorld) {
	const mod = "py"
	hasMod := false
	for _, m := range w.fx.modules {
		hasMod = hasMod || m == mod
	}
	if !hasMod {
		t.Skip("fixture has no py module whose tree is restored between commits")
	}
	mainEdges := wtmGraph(t, w.store, w.mainKey())[mod+"/graph/edges.ndjson"]
	if !strings.Contains(mainEdges, "co_changed_with") {
		t.Fatalf("fixture error: main's %s store has no co_changed_with edge at head", mod)
	}
	cold := w.oracleFor(w.base(), nil)
	if strings.Contains(cold.graph[mod+"/graph/edges.ndjson"], "co_changed_with") {
		t.Fatalf("fixture error: the cold gather at c1 already has a co-change edge in %s", mod)
	}
	_, key, _ := w.gatherWT("wt-b0-history", w.base())
	got := wtmGraph(t, w.store, key)
	if strings.Contains(got[mod+"/graph/edges.ndjson"], "co_changed_with") {
		t.Fatalf("module %s was reused from main with main's co-change edges although the worktree HEAD differs; the history lane must re-run", mod)
	}
	w.requireSameGraph("worktree at c1", got, cold.graph)
}

// b0-non-graph-files-never-linked: only the allowlist (graph ndjson, index,
// wiki) may share an inode. manifest.json and source.json are written in
// place; usage, feedback and metrics files are appended to. Read verbs run
// against both checkouts first, so those files exist.
func wtmB0NonGraphNeverLinked(t *testing.T, w *wtmWorld) {
	wt, key, _ := w.gatherWT("wt-nlink", w.head())
	label := w.oracleFor(w.head(), nil).label
	wtmBattery(t, w.main, w.store, label)
	wtmBattery(t, wt, w.store, label)
	for _, dir := range []string{w.mainDir(), filepath.Join(w.store, key)} {
		err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(dir, p)
			rel = filepath.ToSlash(rel)
			if strings.HasSuffix(rel, "graph/nodes.ndjson") || strings.HasSuffix(rel, "graph/edges.ndjson") ||
				strings.Contains(rel, "graph/index/") || strings.HasPrefix(rel, "wiki/") || strings.Contains(rel, "/wiki/") {
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			if n := wtmNlink(fi); n > 1 {
				t.Errorf("%s/%s has %d links: only graph ndjson, index and wiki files may be linked", filepath.Base(dir), rel, n)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
