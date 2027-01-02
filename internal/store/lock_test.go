package store

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/freshness"
)

// holder is another process that holds the store's lock until it is killed.
func holder(t *testing.T, dir string) (kill func()) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperHoldsTheLock$")
	cmd.Env = append(os.Environ(), "CTXO_HOLD="+dir)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	kill = func() { once.Do(func() { cmd.Process.Kill(); cmd.Wait() }) }
	t.Cleanup(kill)
	sc := bufio.NewScanner(out)
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) == "holding" {
			return kill
		}
	}
	t.Fatal("the helper never got the lock")
	return nil
}

func TestHelperHoldsTheLock(t *testing.T) {
	dir := os.Getenv("CTXO_HOLD")
	if dir == "" {
		t.Skip("helper process")
	}
	err := (&Store{Dir: dir}).Locked(func(*Store) error {
		os.Stdout.WriteString("holding\n")
		time.Sleep(time.Minute)
		return nil
	})
	t.Fatal("not killed", err)
}

func shortWait(t *testing.T, d time.Duration) {
	old := lockWait
	lockWait = d
	t.Cleanup(func() { lockWait = old })
}

// A process killed while it holds the lock leaves nothing to clean up: the next
// update goes straight on.
func TestAKilledHolderDoesNotBlock(t *testing.T) {
	s, err := Open(t.TempDir(), "k")
	if err != nil {
		t.Fatal(err)
	}
	kill := holder(t, s.Dir)
	shortWait(t, 200*time.Millisecond)
	_, _, err = s.Replace(oneNode("a"), true)
	if err == nil || !strings.Contains(err.Error(), s.Dir) || !strings.Contains(err.Error(), LockFileName) {
		t.Fatalf("while it is held, a writer gives up and names the store and the lock: %v", err)
	}
	if ran, _ := s.TryLocked(func(*Store) error { return nil }); ran {
		t.Fatal("TryLocked ran under another's lock")
	}
	kill()
	lockWait = 10 * time.Second
	start := time.Now()
	if _, _, err := s.Replace(oneNode("a"), true); err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(start); waited > 5*time.Second {
		t.Fatalf("waited %s on a dead holder", waited)
	}
}

// Two goroutines sharing one *Store still exclude each other, and a call made
// with the held value does not wait for itself.
func TestLockedExcludesGoroutinesAndNests(t *testing.T) {
	s, err := Open(t.TempDir(), "k")
	if err != nil {
		t.Fatal(err)
	}
	shortWait(t, 10*time.Second)
	n := 0
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Locked(func(h *Store) error {
				was := n
				time.Sleep(2 * time.Millisecond)
				n = was + 1
				_, _, err := h.Replace(oneNode("a"), true)
				return err
			}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n != 8 {
		t.Fatalf("%d of 8 ran alone", n)
	}
}

func TestDeleteWaitsForAWriter(t *testing.T) {
	root := t.TempDir()
	s, err := Open(root, "k")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Replace(oneNode("a"), true); err != nil {
		t.Fatal(err)
	}
	kill := holder(t, s.Dir)
	shortWait(t, 10*time.Second)
	done := make(chan error, 1)
	go func() { _, _, err := Delete(root, "k", false); done <- err }()
	select {
	case err := <-done:
		t.Fatalf("deleted under a writer: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if !s.HasGraph() {
		t.Fatal("files went while a writer held the store")
	}
	kill()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.Dir); !os.IsNotExist(err) {
		t.Fatalf("store left behind: %v", err)
	}
}

func TestDeleteKeepsNestedStores(t *testing.T) {
	root := t.TempDir()
	for _, key := range []string{"k", "k/sub/mod"} {
		s, err := Open(root, key)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Replace(oneNode("a"), true); err != nil {
			t.Fatal(err)
		}
	}
	_, kept, err := Delete(root, "k", false)
	if err != nil || len(kept) != 1 || kept[0] != "k/sub/mod" {
		t.Fatalf("%v %v", kept, err)
	}
	if !Handle(root, "k/sub/mod").HasGraph() {
		t.Fatal("the nested store is gone")
	}
	if _, err := os.Stat(filepath.Join(root, "k", "graph")); !os.IsNotExist(err) {
		t.Fatalf("the deleted store still looks like one: %v", err)
	}
}

// An update that gets in while a delete is finishing keeps everything it wrote:
// it must never end with a source record beside a missing graph, which would
// read as "unchanged" for ever.
func TestAWriterDuringDeleteKeepsItsFiles(t *testing.T) {
	root := t.TempDir()
	shortWait(t, 10*time.Second)
	for round := range 400 {
		s, err := Open(root, "k")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Replace(oneNode("a"), true); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		var werr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, _, err := Delete(root, "k", false); err != nil {
				t.Error(err)
			}
		}()
		go func() {
			defer wg.Done()
			time.Sleep(time.Duration(round%40) * 25 * time.Microsecond)
			werr = s.Locked(func(s *Store) error {
				if _, _, err := s.Replace(oneNode("b"), true); err != nil {
					return err
				}
				return s.RecordSource(freshness.Source{Path: "/repo", TreeSig: "x"})
			})
		}()
		wg.Wait()
		if _, err := os.Stat(s.sourcePath()); werr == nil && err == nil && !s.HasGraph() {
			t.Fatalf("round %d: a source record beside a deleted graph, and no error", round)
		}
		if werr != nil {
			t.Logf("round %d: the writer said: %v", round, werr)
		}
		os.RemoveAll(s.Dir)
		if t.Failed() {
			return
		}
	}
}

// Deleting a store never lets two writers in at once: the lock file must not be
// removed from under a writer that took it just as the delete let it go.
func TestDeleteNeverLetsTwoWritersIn(t *testing.T) {
	root := t.TempDir()
	shortWait(t, 10*time.Second)
	for round := range 300 {
		s, err := Open(root, "k")
		if err != nil {
			t.Fatal(err)
		}
		var inside, most atomic.Int32
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			Delete(root, "k", false)
		}()
		for i := range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				time.Sleep(time.Duration((round+i*7)%60) * 20 * time.Microsecond)
				s.Locked(func(*Store) error {
					n := inside.Add(1)
					for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
					}
					time.Sleep(300 * time.Microsecond)
					inside.Add(-1)
					return nil
				})
			}()
		}
		wg.Wait()
		if most.Load() > 1 {
			t.Fatalf("round %d: %d writers held the lock at once", round, most.Load())
		}
		os.RemoveAll(s.Dir)
	}
}

// A store that cannot be written can still be locked around a read, and a
// lookup takes no lock at all.
func TestReadOnlyStore(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("permissions do not stop this user")
	}
	s, err := Open(t.TempDir(), "k")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Replace(oneNode("a"), true); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(s.indexDir()); err != nil {
		t.Fatal(err)
	}
	graph := filepath.Join(s.Dir, "graph")
	if err := os.Chmod(graph, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(graph, 0o755)
	if n, err := s.NodeByID("a"); err != nil || n == nil {
		t.Fatalf("lookup: %v", err)
	}
	ran := false
	if err := s.Locked(func(*Store) error { ran = true; return nil }); err != nil || !ran {
		t.Fatalf("%v", err)
	}
	if _, _, err := s.Replace(oneNode("b"), true); err == nil || !strings.Contains(err.Error(), "old graph") {
		t.Fatalf("a write to a read-only store must fail with its own error: %v", err)
	}
}
