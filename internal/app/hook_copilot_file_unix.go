//go:build !windows

package app

import (
	"os"
	"syscall"
)

// copilotLinkCount is the number of hard links to the file fi describes.
func copilotLinkCount(fi os.FileInfo) (uint64, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Nlink), true
}

// copilotOpenNoBlock opens p for reading without ever blocking: a FIFO swapped in
// after the vetting stat would otherwise hang the open until a writer shows up
// (the handle's mode is checked before anything is read, and a FIFO is refused).
func copilotOpenNoBlock(p string) (*os.File, error) {
	return os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
