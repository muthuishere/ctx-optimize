//go:build windows

package store

import "os"

// linkCount: links are not counted on Windows; a file is treated as unshared.
func linkCount(fi os.FileInfo) uint64 { return 1 }
