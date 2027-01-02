//go:build !windows

package bench

import (
	"runtime"
	"syscall"
)

func peakRSSMB() float64 {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0
	}
	rss := float64(ru.Maxrss)
	if runtime.GOOS == "darwin" {
		return rss / (1024 * 1024) // bytes on darwin
	}
	return rss / 1024 // KB on linux
}
