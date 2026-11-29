//go:build windows

package app

import "os"

// wtmNlink is unknown on Windows; tests that need it skip on -1.
func wtmNlink(fi os.FileInfo) int { return -1 }
