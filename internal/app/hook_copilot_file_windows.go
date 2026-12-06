//go:build windows

package app

import "os"

// copilotLinkCount: not read on Windows (the per-user %TEMP% is the boundary there and
// the exact-preview check still binds the content), so the answer is always "one link".
func copilotLinkCount(os.FileInfo) (uint64, bool) { return 1, true }

// copilotOpenNoBlock: Windows has no FIFOs in the temp directory; a plain open.
func copilotOpenNoBlock(p string) (*os.File, error) { return os.Open(p) }
