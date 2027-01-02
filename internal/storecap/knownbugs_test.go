package storecap

// Real findings of the models (spike/go-models). The product code is not fixed
// here, so these are off by default; run them with
// CTX_OPTIMIZE_TEST_KNOWN_BUGS=1 and they fail while the bug is there.

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func knownBug(t *testing.T, what string) {
	if os.Getenv("CTX_OPTIMIZE_TEST_KNOWN_BUGS") == "" {
		t.Skip("known bug, set CTX_OPTIMIZE_TEST_KNOWN_BUGS=1 to see it: " + what)
	}
}

// Rule: deletion stops as soon as what is left is under the limit. A worktree
// store seeded from a sibling (store.SeedFrom) shares its graph by hard link.
// The plan counts a shared file as freeing nothing, even when it also deletes
// the other name, so it goes on to delete one store too many. Not on Windows,
// where every file is counted on its own. Found by reading the code: Model 1
// has no third store, so it did not find this.
func TestKnownBugHardLinkedStoresDeleteTooMuch(t *testing.T) {
	knownBug(t, "linked stores make the cleanup delete an extra store")
	if runtime.GOOS == "windows" {
		t.Skip("links are counted per name on Windows")
	}
	b := newBox(t)
	shared := file(t, b.root, "a/graph/nodes.ndjson", 3*day)
	put(t, shared, 100*kb, 3*day)
	file(t, b.root, "a/source.json", 3*day)
	file(t, b.root, "b/source.json", 2*day)
	second := filepath.Join(b.root, "b", "graph", "nodes.ndjson")
	if err := os.MkdirAll(filepath.Dir(second), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(shared, second); err != nil {
		t.Skip("hard links unavailable:", err)
	}
	age(b.root, second, 2*day)
	mkStore(t, b.root, "c", 100*kb, day)
	// about 220 KiB on disk; deleting a and b alone gets under 150 KiB
	p, err := MakePlan(Input{Root: b.root, CapBytes: 150 * kb})
	if err != nil {
		t.Fatal(err)
	}
	if got := names(p); len(got) != 2 {
		t.Fatalf("planned %v, but the two linked stores are enough", got)
	}
}

// Rule: anything touched in the last ten minutes is never deleted. Apply skips
// that re-check for every log item, rotated parts included.
func TestKnownBugRotatedLogPartIsNotRechecked(t *testing.T) {
	knownBug(t, "a rotated log part written after the plan is still deleted")
	if rep := conformCleanup(t, rules{writeToLogPart: true}); rep.Failure != nil {
		t.Fatal(rep.Failure)
	}
}

// Rule: "Lock serialises prunes". Taking over a stale lock is stat, remove,
// create: a second process can remove the first one's fresh lock. Sampled: the
// rounds where it shows depend on the scheduler.
func TestKnownBugStaleLockTakenTwice(t *testing.T) {
	knownBug(t, "two cleaners can take over one stale lock")
	const rounds = 5000
	for i := range rounds {
		root := t.TempDir()
		put(t, filepath.Join(root, LockName), 1, time.Hour)
		var held atomic.Int32
		var wg sync.WaitGroup
		start := make(chan struct{})
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if _, ok := Lock(root); ok {
					held.Add(1)
				}
			}()
		}
		close(start)
		wg.Wait()
		if held.Load() > 1 {
			t.Fatalf("round %d: %d holders of one lock", i, held.Load())
		}
	}
}
