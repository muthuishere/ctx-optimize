//go:build !windows

package store

import (
	"os"
	"syscall"
)

// linkCount is the hard-link count of fi (1 when unknown).
func linkCount(fi os.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink)
	}
	return 1
}
