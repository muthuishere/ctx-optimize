//go:build windows

package storecap

import "os"

// fileID: Windows cannot say cheaply, so every file counts (an over-estimate).
func fileID(fi os.FileInfo) (id [2]uint64, nlink uint64, ok bool) { return id, 1, false }
