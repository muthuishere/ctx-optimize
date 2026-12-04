//go:build windows

package imgshrink

import "time"

var cpuBase = time.Now()

// cpuNow has no cheap process CPU clock here, so Windows judges the ceiling on
// the wall clock (best-of-N), as before.
func cpuNow() time.Duration { return time.Since(cpuBase) }
