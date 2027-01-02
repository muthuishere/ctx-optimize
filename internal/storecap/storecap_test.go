package storecap

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/testpin"
)

const kb = 1 << 10

func put(t *testing.T, path string, size int, age time.Duration) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-age)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

// mkStore writes a store of the given size whose last use was age ago.
func mkStore(t *testing.T, root, key string, size int, age time.Duration) {
	t.Helper()
	put(t, filepath.Join(root, key, "graph", "nodes.ndjson"), size, age)
	for _, d := range []string{filepath.Join(root, key, "graph"), filepath.Join(root, key)} {
		old := time.Now().Add(-age)
		os.Chtimes(d, old, old)
	}
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

const hour = time.Hour

func tmpRoot(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "root")
	testpin.Inside(t, "root", root)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

func names(p *Plan) []string {
	var n []string
	for _, it := range p.Items {
		n = append(n, string(it.Kind)+":"+it.Rel)
	}
	return n
}

func TestUnderCapIsANoOp(t *testing.T) {
	root := tmpRoot(t)
	mkStore(t, root, "a", 100*kb, 48*hour)
	p, err := MakePlan(Input{Root: root, CapBytes: 10 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if p.Over() || len(p.Items) != 0 {
		t.Fatalf("under the cap must plan nothing: %v", names(p))
	}
}

func TestOrderOutputsThenOrphansThenLRUStopsWhenUnder(t *testing.T) {
	root := tmpRoot(t)
	put(t, filepath.Join(root, "artifacts", "old.txt"), 100*kb, 72*hour)
	put(t, filepath.Join(root, "artifacts", "images", "new.png"), 100*kb, 24*hour)
	mkStore(t, root, "orph--wt-x", 200*kb, 10*hour)
	mkStore(t, root, "recent", 300*kb, 2*hour)
	mkStore(t, root, "stale", 300*kb, 96*hour)
	orph := func() []Orphan { return []Orphan{{Key: "orph--wt-x"}} }

	// total ~1000 KB; cap 900 KB: the oldest saved output alone is enough
	p, _ := MakePlan(Input{Root: root, CapBytes: 900 * kb, Orphans: orph})
	if got := names(p); len(got) != 1 || got[0] != "saved outputs:artifacts/old.txt" {
		t.Fatalf("stop as soon as under: %v", got)
	}
	// cap 650 KB: both outputs (200 KB), then the orphan (200 KB) is needed? 1000-200=800>650 -> orphan -> 600
	p, _ = MakePlan(Input{Root: root, CapBytes: 650 * kb, Orphans: orph})
	want := []string{"saved outputs:artifacts/old.txt", "saved outputs:artifacts/images/new.png", "orphaned worktree stores:orph--wt-x"}
	if strings.Join(names(p), ",") != strings.Join(want, ",") {
		t.Fatalf("order: %v", names(p))
	}
	// cap 350 KB: outputs, orphan, then the LRU store (stale before recent)
	p, _ = MakePlan(Input{Root: root, CapBytes: 350 * kb, Orphans: orph})
	got := names(p)
	if got[len(got)-1] != "least recently used stores:stale" || len(got) != 4 {
		t.Fatalf("LRU tier: %v", got)
	}
}

func TestCurrentRepoAndProtectedFilesNeverDeleted(t *testing.T) {
	root := tmpRoot(t)
	mkStore(t, root, "mine", 400*kb, 99*hour)
	mkStore(t, root, "mine--wt-1", 100*kb, 99*hour) // a worktree of the base repo is not protected by name
	mkStore(t, root, "other", 100*kb, 50*hour)
	put(t, filepath.Join(root, "mine", "sub", "graph", "nodes.ndjson"), 50*kb, 99*hour) // nested module
	for _, f := range []string{"config.json", "config.yaml", "audit.ndjson", "compress.ndjson", "compress.pruned"} {
		put(t, filepath.Join(root, f), 100*kb, 99*hour)
	}
	put(t, filepath.Join(root, "grammars", "x.wasm"), 100*kb, 99*hour)
	put(t, filepath.Join(root, "toolchain", "zig", "zig"), 100*kb, 99*hour)
	put(t, filepath.Join(root, ".team", "packs", "x.tar.gz"), 100*kb, 99*hour)
	put(t, filepath.Join(root, ".team-cache", "live", "h", "o", "r", "v", "graph", "r", "graph", "nodes.ndjson"), 100*kb, 99*hour)
	put(t, filepath.Join(root, "agent-abc", "notes.txt"), 100*kb, 99*hour) // not a store (no graph/)
	p, err := MakePlan(Input{Root: root, CapBytes: 1, Protect: []string{"mine/sub"}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := Apply(p, "store.prune", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Deleted) == 0 {
		t.Fatal("expected deletions at a 1 byte cap")
	}
	for _, keep := range []string{"mine/graph/nodes.ndjson", "mine/sub/graph/nodes.ndjson", "config.json", "config.yaml", "audit.ndjson",
		"compress.ndjson", "compress.pruned", "grammars/x.wasm", "toolchain/zig/zig", "agent-abc/notes.txt",
		".team/packs/x.tar.gz", ".team-cache/live/h/o/r/v/graph/r/graph/nodes.ndjson"} {
		if !exists(filepath.Join(root, keep)) {
			t.Errorf("%s must never be deleted", keep)
		}
	}
	for _, gone := range []string{"other", "mine--wt-1"} {
		if exists(filepath.Join(root, gone)) {
			t.Errorf("%s is an LRU candidate and should be gone", gone)
		}
	}
}

func TestDryRunDeletesNothing(t *testing.T) {
	root := tmpRoot(t)
	put(t, filepath.Join(root, "artifacts", "a.txt"), 100*kb, 99*hour)
	mkStore(t, root, "s", 100*kb, 99*hour)
	before := dirBytes(t, root)
	p, _ := MakePlan(Input{Root: root, CapBytes: 1})
	if len(p.Items) == 0 {
		t.Fatal("expected a plan")
	}
	if after := dirBytes(t, root); after != before {
		t.Fatalf("planning deleted something: %d -> %d", before, after)
	}
}

func dirBytes(t *testing.T, dir string) (n int64) {
	filepath.Walk(dir, func(_ string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			n += fi.Size()
		}
		return nil
	})
	return
}

func TestSymlinksAreNotFollowedOutOfTheRoot(t *testing.T) {
	root := tmpRoot(t)
	outside := t.TempDir()
	mkStore(t, outside, "victim", 200*kb, 99*hour)
	if err := os.Symlink(filepath.Join(outside, "victim"), filepath.Join(root, "linked")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "artifacts")); err != nil {
		t.Skip(err)
	}
	mkStore(t, root, "real", 100*kb, 99*hour)
	p, _ := MakePlan(Input{Root: root, CapBytes: 1})
	if _, err := Apply(p, "store.prune", time.Now()); err != nil {
		t.Fatal(err)
	}
	if !exists(filepath.Join(outside, "victim", "graph", "nodes.ndjson")) {
		t.Fatal("a symlink was followed out of the root")
	}
	if p.Size > 100*kb+8*kb {
		t.Fatalf("symlinked data counted in the size: %d", p.Size)
	}
}

func TestHardLinksCountOnce(t *testing.T) {
	root := tmpRoot(t)
	mkStore(t, root, "a", 300*kb, 99*hour)
	if err := os.MkdirAll(filepath.Join(root, "b", "graph"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(root, "a", "graph", "nodes.ndjson"), filepath.Join(root, "b", "graph", "nodes.ndjson")); err != nil {
		t.Skip("hard links unavailable:", err)
	}
	p, _ := MakePlan(Input{Root: root, CapBytes: 1})
	once := int64(300 * kb)
	if runtime.GOOS == "windows" {
		once *= 2 // every name counts on its own there
	}
	if p.Size != once {
		t.Fatalf("a hard-linked file must count once, got %d", p.Size)
	}
	// both names go, so the file is freed once (Windows counts every name)
	if runtime.GOOS != "windows" && (len(p.Items) != 2 || p.Freed != 300*kb) {
		t.Fatalf("both linked stores must go and free the file once: %v, %d", names(p), p.Freed)
	}
}

func TestRecentlyTouchedIsNeverDeleted(t *testing.T) {
	root := tmpRoot(t)
	mkStore(t, root, "busy", 300*kb, time.Minute)
	put(t, filepath.Join(root, "artifacts", "fresh.txt"), 300*kb, time.Minute)
	p, _ := MakePlan(Input{Root: root, CapBytes: 1})
	if len(p.Items) != 0 {
		t.Fatalf("a path touched a minute ago is in use: %v", names(p))
	}
}

func TestLockIsExclusiveAndALeftoverFileIsNotALock(t *testing.T) {
	root := tmpRoot(t)
	rel, ok := Lock(root)
	if !ok {
		t.Fatal("first lock must succeed")
	}
	if _, ok2 := Lock(root); ok2 {
		t.Fatal("second lock must fail while held")
	}
	rel()
	// the file stays; on its own (a process that died) it locks nothing
	rel2, ok := Lock(root)
	if !ok {
		t.Fatal("a leftover lock file is not a lock")
	}
	rel2()
}

func TestGuardRefusesARootOutsideTheTempDir(t *testing.T) {
	// The real home is outside the temp tree: nothing under it may be deleted by a test.
	if testpin.RealHome == "" {
		t.Skip("no home")
	}
	p := &Plan{Root: testpin.RealHome, Items: []Item{{Kind: Stores, Path: filepath.Join(testpin.RealHome, "nope"), Rel: "nope"}}}
	if _, err := Apply(p, "store.prune", time.Now()); err == nil {
		t.Fatal("Apply must refuse a root outside the temp dir under go test")
	}
	if err := remove(testpin.RealHome, filepath.Join(testpin.RealHome, "nope")); err == nil {
		t.Fatal("remove must refuse a root outside the temp dir under go test")
	}
}

func TestRemoveRefusesAPathOutsideTheRoot(t *testing.T) {
	root := tmpRoot(t)
	other := t.TempDir()
	put(t, filepath.Join(other, "keep.txt"), 10, hour)
	if err := remove(root, other); err == nil {
		t.Fatal("a path outside the root must be refused")
	}
	if err := remove(root, root); err == nil {
		t.Fatal("the root itself must be refused")
	}
	if !exists(filepath.Join(other, "keep.txt")) {
		t.Fatal("outside data was touched")
	}
}

func TestMarkerSkipsWalkWhenRecentAndUnder(t *testing.T) {
	root := tmpRoot(t)
	now := time.Now()
	if !Due(root, 100, now) {
		t.Fatal("no marker: due")
	}
	RecordCheck(root, 50, 100, now)
	if Due(root, 100, now.Add(time.Minute)) {
		t.Fatal("recent and under the cap: not due")
	}
	if !Due(root, 200, now.Add(time.Minute)) {
		t.Fatal("cap changed: due")
	}
	if !Due(root, 100, now.Add(2*hour)) {
		t.Fatal("older than an hour: due")
	}
	RecordCheck(root, 500, 100, now)
	if !Due(root, 100, now.Add(time.Minute)) {
		t.Fatal("last check was over the cap: due")
	}
}

func TestAuditLinesAreWritten(t *testing.T) {
	root := tmpRoot(t)
	mkStore(t, root, "s1", 100*kb, 99*hour)
	put(t, filepath.Join(root, "artifacts", "a.txt"), 100*kb, 99*hour)
	p, _ := MakePlan(Input{Root: root, CapBytes: 1})
	if _, err := Apply(p, "store.prune", time.Now()); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(root, "audit.ndjson"))
	s := string(b)
	if !strings.Contains(s, "store.prune saved outputs") || !strings.Contains(s, "store.prune least recently used stores") {
		t.Fatalf("audit lines missing:\n%s", s)
	}
}
