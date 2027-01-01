package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/compress"
	"github.com/muthuishere/ctx-optimize/internal/compressstats"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// compactEvery is how often a hook may start the background gzip pass.
const compactEvery = time.Hour

// startCompact is a variable so tests can see the call without a process.
var startCompact = startCompactChild

// maybeCompact starts `ctx-optimize __compact` at most once an hour (ADR
// 2027-01-01-smaller-files). In a hook it costs one stat. A store seen for the
// first time only gets the marker: nothing in a new one is old.
func maybeCompact(storeFlag string) {
	root, err := store.Root(storeFlag)
	if err != nil {
		return
	}
	dir := compress.Dir(root)
	marker := filepath.Join(dir, ".compacted")
	st, err := os.Stat(marker)
	if err == nil && time.Since(st.ModTime()) < compactEvery {
		return
	}
	if _, derr := os.Stat(dir); derr != nil {
		return // no saved outputs yet: never create folders from a hook
	}
	if os.WriteFile(marker, nil, 0o600) != nil || err != nil {
		return
	}
	startCompact(root)
}

func startCompactChild(root string) {
	exe, err := os.Executable()
	if err != nil || filepath.Ext(exe) == ".test" { // a test binary would run its tests again
		return
	}
	cmd := exec.Command(exe, "__compact", "--store", root)
	cmd.SysProcAttr = detachedSysProcAttr()
	if cmd.Start() == nil {
		_ = cmd.Process.Release()
	}
}

// cmdCompact is the hidden `__compact` verb the detached child runs.
func cmdCompact(args []string) error {
	root, err := store.Root(parseFlags(args).strs["store"])
	if err != nil {
		return err
	}
	compress.Compact(root)
	compressstats.Compact(root)
	return nil
}
