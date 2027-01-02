//go:build nativets && cgo

package nativets

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// residentMB is the process's working set; 0 when it cannot be read.
func residentMB() int {
	// PROCESS_MEMORY_COUNTERS
	c := struct {
		size, faults                                   uint32
		peakWorkingSet, workingSet                     uintptr
		peakPaged, paged, peakNonPaged, nonPaged, a, b uintptr
	}{}
	c.size = uint32(unsafe.Sizeof(c))
	ok, _, _ := windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo").
		Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&c)), uintptr(c.size))
	if ok == 0 {
		return 0
	}
	return int(c.workingSet >> 20)
}
