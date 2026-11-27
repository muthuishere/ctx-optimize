package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/selfupdate"
)

// ensureShortAlias creates the `ctxo` alias beside the running binary
// (ADR 2026-11-27-ctxo-alias). npm installs get theirs from the package's
// bin entry; anything not named ctx-optimize (test binaries, renamed
// copies) is left alone. Best effort: never fails install.
func ensureShortAlias(stdout io.Writer) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	if !aliasEligible(exe) {
		return
	}
	p, created, err := selfupdate.EnsureAlias(exe)
	switch {
	case err != nil:
		fmt.Fprintln(stdout, selfupdate.AliasHint(exe, err))
	case created:
		fmt.Fprintf(stdout, "alias: %s → %s (short form of ctx-optimize)\n", p, filepath.Base(exe))
		if !dirOnPath(filepath.Dir(p), os.Getenv("PATH")) {
			fmt.Fprintf(stdout, "alias: %s is not on PATH — link %s into a PATH dir to use it\n", filepath.Dir(p), p)
		}
	}
}

// dirOnPath reports whether dir is one of the PATH entries, comparing
// symlink-resolved paths.
func dirOnPath(dir, path string) bool {
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		dir = r
	}
	for _, d := range filepath.SplitList(path) {
		if d == "" {
			continue
		}
		if r, err := filepath.EvalSymlinks(d); err == nil {
			d = r
		}
		if filepath.Clean(d) == filepath.Clean(dir) {
			return true
		}
	}
	return false
}

func aliasEligible(exe string) bool {
	if selfupdate.Channel(exe) == "npm" {
		return false
	}
	b := strings.TrimSuffix(strings.ToLower(filepath.Base(exe)), ".exe")
	return b == "ctx-optimize"
}
