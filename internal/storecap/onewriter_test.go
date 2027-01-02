package storecap

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

// linked writes two stores sharing one 100 KiB graph by hard link.
func linked(t *testing.T, root string) {
	t.Helper()
	mkStore(t, root, "a", 100*kb, 3*day)
	first := filepath.Join(root, "a", "graph", "nodes.ndjson")
	second := filepath.Join(root, "b", "graph", "nodes.ndjson")
	if err := os.MkdirAll(filepath.Dir(second), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(first, second); err != nil {
		t.Skip("hard links unavailable:", err)
	}
	old := time.Now().Add(-3 * day)
	os.Chtimes(filepath.Dir(second), old, old)
}

// Deletion stops as soon as what is left is under the limit: a file two stores
// share is freed when the plan removes both, so no third store goes.
func TestLinkedStoresDeleteNoMoreThanNeeded(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links are counted per name on Windows")
	}
	root := tmpRoot(t)
	linked(t, root)
	mkStore(t, root, "c", 100*kb, day)
	p, err := MakePlan(Input{Root: root, CapBytes: 150 * kb})
	if err != nil {
		t.Fatal(err)
	}
	if got := names(p); len(got) != 2 || p.Freed != 100*kb || p.StillOver {
		t.Fatalf("planned %v freeing %d, but the two linked stores are enough", got, p.Freed)
	}
	// a store that is skipped frees nothing, and neither does what it shares
	now := time.Now()
	os.Chtimes(filepath.Join(root, "b", "graph"), now, now)
	os.WriteFile(filepath.Join(root, "b", "just-written"), []byte("x"), 0o644)
	res, err := Apply(p, "store.prune", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Deleted) != 1 || len(res.Skipped) != 1 || res.Freed != 0 {
		t.Fatalf("deleted %d, skipped %v, freed %d: one of two links frees nothing", len(res.Deleted), res.Skipped, res.Freed)
	}
}

// A store that shares everything with a store that stays frees nothing, so
// deleting it would be a loss for no gain.
func TestAStoreThatFreesNothingIsLeft(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links are counted per name on Windows")
	}
	root := tmpRoot(t)
	linked(t, root)
	p, err := MakePlan(Input{Root: root, CapBytes: 1, Protect: []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 0 || p.Freed != 0 {
		t.Fatalf("planned %v freeing %d", names(p), p.Freed)
	}
}

// Anything touched in the last ten minutes is never deleted, rotated log parts
// written after the plan included.
func TestRotatedLogPartIsCheckedAgain(t *testing.T) {
	root := tmpRoot(t)
	part := filepath.Join(root, "compress-2026-01-01.ndjson")
	put(t, part, 100*kb, 30*day)
	p, err := MakePlan(Input{Root: root, CapBytes: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 1 {
		t.Fatalf("planned %v", names(p))
	}
	now := time.Now()
	os.Chtimes(part, now, now)
	if _, err := Apply(p, "store.prune", now); err != nil {
		t.Fatal(err)
	}
	if !exists(part) {
		t.Fatal("a log part written after the plan was deleted")
	}
}

// A lock file left by a dead process is not a lock, and it is never taken over
// twice.
func TestOneCleanerEvenAfterADeadOne(t *testing.T) {
	for i := range 300 {
		root := tmpRoot(t)
		put(t, filepath.Join(root, LockName), 1, time.Hour)
		var mu sync.Mutex
		var releases []func()
		var wg sync.WaitGroup
		start := make(chan struct{})
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if release, ok := Lock(root); ok {
					mu.Lock()
					releases = append(releases, release)
					mu.Unlock()
				}
			}()
		}
		close(start)
		wg.Wait()
		for _, release := range releases {
			release()
		}
		if len(releases) != 1 {
			t.Fatalf("round %d: %d holders of one lock", i, len(releases))
		}
	}
}

// Taking a store's write lock leaves a file and a folder behind; neither says
// the store was used.
func TestTheWriteLockDoesNotMakeAStoreLookUsed(t *testing.T) {
	root := tmpRoot(t)
	mkStore(t, root, "old", 100*kb, 99*hour)
	lock := filepath.Join(root, "old", "graph", "index", "write.lock")
	if err := os.MkdirAll(filepath.Dir(lock), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := MakePlan(Input{Root: root, CapBytes: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 1 || time.Since(p.Items[0].LastUsed) < 90*hour {
		t.Fatalf("planned %v", names(p))
	}
	res, err := Apply(p, "store.prune", time.Now())
	if err != nil || len(res.Deleted) != 1 || exists(filepath.Join(root, "old")) {
		t.Fatalf("not deleted: %v %+v", err, res)
	}
}
