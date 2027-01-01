//go:build windows

package app

import (
	"path/filepath"
	"syscall"
	"unsafe"
)

var getDiskFreeSpaceEx = syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")

// diskBytes is the total size of the disk holding dir (the nearest folder that
// exists), 0 when it cannot be read.
func diskBytes(dir string) int64 {
	for d := dir; ; d = filepath.Dir(d) {
		if p, err := syscall.UTF16PtrFromString(d); err == nil {
			var total uint64
			if r, _, _ := getDiskFreeSpaceEx.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&total)), 0); r != 0 {
				return int64(total)
			}
		}
		if filepath.Dir(d) == d {
			return 0
		}
	}
}
