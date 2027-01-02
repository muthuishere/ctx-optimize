package store

import (
	"errors"
	"os"
	"runtime"
	"syscall"
	"time"
)

// rename is os.Rename that waits out a reader. Windows refuses to replace a
// file another process has open, and readers do not take the store's lock.
func rename(from, to string) error {
	err := os.Rename(from, to)
	for pause := time.Millisecond; err != nil && runtime.GOOS == "windows" && pause < 5*time.Second; pause *= 2 {
		// 32 = ERROR_SHARING_VIOLATION
		if !errors.Is(err, os.ErrPermission) && !errors.Is(err, syscall.Errno(32)) {
			break
		}
		time.Sleep(pause)
		err = os.Rename(from, to)
	}
	return err
}

// writeFile replaces path with data in one step: a reader sees the old file or
// the new one, and a write that fails leaves the old one.
func writeFile(path string, data []byte) error {
	f, err := createTemp(path)
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, 0o644)
	}
	if err == nil {
		err = rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}
