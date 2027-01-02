//go:build nativets && cgo && !linux && !darwin && !windows

package code

func totalMemory() uint64 { return 0 }
