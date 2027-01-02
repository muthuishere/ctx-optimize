//go:build nativets && cgo && !windows

package nativets

import (
	"os"
	"strconv"
	"strings"
)

// residentMB is the process's resident memory; 0 where it cannot be read.
func residentMB() int {
	b, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0
	}
	pages, _ := strconv.Atoi(strings.Fields(string(b))[1])
	return pages * os.Getpagesize() >> 20
}
