//go:build windows

package app

import "os"

// ownedByMe: Windows has no uid; the per-user %TEMP% is the boundary there.
var ownedByMe = func(os.FileInfo) bool { return true }
