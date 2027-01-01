//go:build !darwin && !linux && !windows

package app

// diskBytes is unknown here: the default limit is then the flat 3 GB.
func diskBytes(string) int64 { return 0 }
