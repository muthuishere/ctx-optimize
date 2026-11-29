//go:build !windows

package app

import (
	"os"
	"syscall"
)

// wtmNlink returns the hard-link count of fi, or -1 when unknown.
func wtmNlink(fi os.FileInfo) int {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int(st.Nlink)
	}
	return -1
}
