//go:build !windows

package filelock

import (
	"errors"
	"os"
	"syscall"
)

// open prefers to write (NFS wants that for an exclusive lock) and settles for
// reading a lock file it may not write.
func open(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		if r, rerr := os.Open(path); rerr == nil {
			return r, nil
		}
	}
	return f, err
}

func tryLock(f *os.File) error {
	for {
		switch err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); {
		case err == nil:
			return nil
		case errors.Is(err, syscall.EINTR):
		case errors.Is(err, syscall.EWOULDBLOCK):
			return ErrBusy
		case errors.Is(err, errors.ErrUnsupported), errors.Is(err, syscall.ENOLCK):
			return errUnsupported // ENOTSUP, EOPNOTSUPP, ENOSYS: errors.ErrUnsupported
		default:
			return err
		}
	}
}
