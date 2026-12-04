//go:build !windows

package imgshrink

import (
	"syscall"
	"time"
)

// cpuNow is this process's user+system CPU time. The 4K ceiling is judged on
// CPU time, not the wall clock: a wall-clock ceiling fails on a loaded machine
// (task ci with cross-builds running beside it measured 465 ms to 1.6 s for a
// 130 ms job) without anything being slower.
func cpuNow() time.Duration {
	var ru syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) != nil {
		return time.Duration(time.Now().UnixNano())
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}
