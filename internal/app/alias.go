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
	}
}

func aliasEligible(exe string) bool {
	if selfupdate.Channel(exe) == "npm" {
		return false
	}
	b := strings.TrimSuffix(strings.ToLower(filepath.Base(exe)), ".exe")
	return b == "ctx-optimize"
}
