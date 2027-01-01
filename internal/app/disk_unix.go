//go:build darwin || linux

package app

import (
	"path/filepath"
	"syscall"
)

// diskBytes is the total size of the filesystem holding dir (the nearest folder
// that exists), 0 when it cannot be read.
func diskBytes(dir string) int64 {
	for d := dir; ; d = filepath.Dir(d) {
		var st syscall.Statfs_t
		if syscall.Statfs(d, &st) == nil {
			return int64(st.Blocks) * int64(st.Bsize)
		}
		if filepath.Dir(d) == d {
			return 0
		}
	}
}
