//go:build windows

package storecap

import "os"

// ownedByUs: the Windows temp folder is already the user's own.
func ownedByUs(os.FileInfo) bool { return true }
