//go:build windows

package store

import "os"

// linkCount: links are not counted on Windows; a file is treated as unshared.
func linkCount(fi os.FileInfo) uint64 { return 1 }

// fileID: Windows cannot say cheaply (and linkCount reports every file alone).
func fileID(os.FileInfo) ([2]uint64, bool) { return [2]uint64{}, false }
