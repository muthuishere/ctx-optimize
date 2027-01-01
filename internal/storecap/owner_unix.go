//go:build !windows

package storecap

import (
	"os"
	"syscall"
)

// ownedByUs keeps another user's files in a shared temp folder out of the list.
func ownedByUs(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}
