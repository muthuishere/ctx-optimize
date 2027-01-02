// Package filelock is a lock the operating system holds on a file (flock,
// LockFileEx on Windows). It ends with the process that took it, so there is
// never a stale lock to take over, and two opens of one file exclude each other
// even inside one process.
package filelock

import (
	"errors"
	"os"
	"time"
)

// ErrBusy: someone else held the lock for the whole wait.
var ErrBusy = errors.New("locked by another process")

var errUnsupported = errors.New("this file system has no locks")

// Acquire locks path, creating the file when it is not there (its folder must
// exist), and tries again until wait has passed; 0 tries once. slow is called
// once when the wait passes slowAfter. The file is never removed: removing it
// would let two holders lock two different files of one name.
//
// On a file system without locks it succeeds without one. A file that cannot be
// opened is an ordinary error, and the caller decides what that means.
func Acquire(path string, wait, slowAfter time.Duration, slow func()) (release func(), err error) {
	start := time.Now()
	pause := time.Millisecond
	for {
		f, err := open(path)
		if err != nil {
			return nil, err
		}
		switch err := tryLock(f); {
		case errors.Is(err, errUnsupported):
			f.Close()
			return func() {}, nil
		case err == nil:
			// The folder may have been deleted and made again while we waited:
			// a lock on a file that is no longer at path excludes nobody.
			if samePath(f, path) {
				return func() { f.Close() }, nil // closing releases it
			}
			f.Close()
			continue
		case !errors.Is(err, ErrBusy):
			f.Close()
			return nil, err
		}
		f.Close()
		waited := time.Since(start)
		if waited >= wait {
			return nil, ErrBusy
		}
		if slow != nil && waited >= slowAfter {
			slow()
			slow = nil
		}
		time.Sleep(pause)
		pause = min(pause*2, 50*time.Millisecond)
	}
}

func samePath(f *os.File, path string) bool {
	a, aerr := f.Stat()
	b, berr := os.Stat(path)
	return aerr == nil && berr == nil && os.SameFile(a, b)
}
