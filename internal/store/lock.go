package store

// One update at a time per store (ADR 2027-01-02-one-writer-per-store): every
// writer holds the store's lock from its first read of the graph to the last
// file it writes. Lookups never take it.
//
// Why no two processes can wait for each other: a process only ever WAITS for a
// lock while it holds no other. A gather of many modules takes each module's
// lock by itself and the root's by itself; `merge` reads each source under the
// source's lock, lets go, and only then takes the target's. The one place that
// holds two, seeding a worktree store from a sibling, only TRIES the second
// (TryLocked) and does without when it is taken.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/filelock"
)

// LockFileName is the lock file, under graph/index/: machine-local, outside the
// manifest, never copied into another store.
const LockFileName = "write.lock"

// lockWait is how long a writer waits for another before it gives up.
var lockWait = 5 * time.Minute

const lockSlow = 2 * time.Second

// Locked runs fn while this process is the store's only writer. fn gets a store
// value that holds the lock: use that one inside, and every write method on it
// goes straight through. The Store the caller has stays unlocked, so goroutines
// that share it still exclude each other.
//
// A store whose lock file cannot be made (read-only, say) or sits on a file
// system without locks is written without one, as before.
func (s *Store) Locked(fn func(*Store) error) error {
	held, release, err := s.Hold()
	if err != nil {
		return err
	}
	defer release()
	return fn(held)
}

// Hold is Locked for a caller that keeps the lock to the end of its own
// function: use held, and defer release.
func (s *Store) Hold() (held *Store, release func(), err error) {
	if s.held {
		return s, func() {}, nil
	}
	release, err = s.lock(lockWait)
	if errors.Is(err, filelock.ErrBusy) {
		return nil, nil, fmt.Errorf("store %s is being updated by another ctx-optimize (lock %s): gave up after %s", s.Dir, s.IndexFile(LockFileName), lockWait)
	}
	if err != nil {
		release = func() {} // no lock to be had: write as before
	}
	c := *s
	c.held = true
	return &c, release, nil
}

// TryLocked is Locked without the wait: ran=false when another writer has it.
func (s *Store) TryLocked(fn func(*Store) error) (ran bool, err error) {
	if s.held {
		return true, fn(s)
	}
	release, lerr := s.lock(0)
	if errors.Is(lerr, filelock.ErrBusy) {
		return false, nil
	}
	if lerr == nil {
		defer release()
	}
	held := *s
	held.held = true
	return true, fn(&held)
}

func (s *Store) lock(wait time.Duration) (func(), error) {
	path := s.IndexFile(LockFileName)
	slow := func() {
		fmt.Fprintf(os.Stderr, "ctx-optimize: waiting for another update of %s (lock %s)\n", s.Dir, path)
	}
	for try := 0; ; try++ {
		var release func()
		err := os.MkdirAll(filepath.Dir(path), 0o755)
		if err == nil {
			release, err = filelock.Acquire(path, wait, lockSlow, slow)
		}
		// A store being deleted fails here in passing (macOS even says "invalid
		// argument"), and giving up would mean writing without a lock: try again.
		if err == nil || errors.Is(err, filelock.ErrBusy) || try == 20 {
			return release, err
		}
		time.Sleep(time.Millisecond)
	}
}
