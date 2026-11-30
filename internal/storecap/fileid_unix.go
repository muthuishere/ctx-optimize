//go:build !windows

package storecap

import (
	"os"
	"syscall"
)

// fileID identifies the inode of fi so hard-linked copies (a store seeded from
// a sibling) are counted once. ok is false when the platform cannot say.
func fileID(fi os.FileInfo) (id [2]uint64, nlink uint64, ok bool) {
	st, k := fi.Sys().(*syscall.Stat_t)
	if !k {
		return id, 1, false
	}
	return [2]uint64{uint64(st.Dev), uint64(st.Ino)}, uint64(st.Nlink), true
}
