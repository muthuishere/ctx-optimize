//go:build !windows

package app

import (
	"os"
	"syscall"
)

// ownedByMe reports whether fi belongs to the current user. Devin's overflow
// file lives in a shared temp directory, so a file another user planted there
// is never read.
var ownedByMe = func(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}
