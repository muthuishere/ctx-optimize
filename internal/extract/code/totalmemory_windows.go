//go:build nativets && cgo

package code

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// totalMemory is the machine's memory; 0 when it cannot be read.
func totalMemory() uint64 {
	// MEMORYSTATUSEX
	status := struct {
		length, load                                                                  uint32
		total, avail, pageTotal, pageAvail, virtualTotal, virtualAvail, extendedAvail uint64
	}{}
	status.length = uint32(unsafe.Sizeof(status))
	ok, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx").Call(uintptr(unsafe.Pointer(&status)))
	if ok == 0 {
		return 0
	}
	return status.total
}
