//go:build nativets && cgo

package code

import "golang.org/x/sys/unix"

// totalMemory is the machine's memory; 0 when it cannot be read.
func totalMemory() uint64 {
	n, _ := unix.SysctlUint64("hw.memsize")
	return n
}
