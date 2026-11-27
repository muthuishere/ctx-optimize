package selfupdate

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// AliasName is the short alias for ctx-optimize (ADR 2026-11-27-ctxo-alias).
const AliasName = "ctxo"

// EnsureAlias makes `ctxo` run the binary at exe (symlinks already resolved):
// a relative symlink on unix, a ctxo.cmd shim on Windows. An existing ctxo
// that is not ours is left alone. It returns the alias path and whether it
// was created now (false = already present and ours).
func EnsureAlias(exe string) (string, bool, error) {
	return ensureAlias(runtime.GOOS, exe)
}

// windowsShim is the ctxo.cmd body: run the sibling ctx-optimize.exe with
// every argument; cmd propagates its exit code.
func windowsShim(base string) string {
	return "@\"%~dp0" + base + "\" %*\r\n"
}

func ensureAlias(goos, exe string) (string, bool, error) {
	dir, base := filepath.Dir(exe), filepath.Base(exe)
	if goos == "windows" {
		p := filepath.Join(dir, AliasName+".cmd")
		want := windowsShim(base)
		if b, err := os.ReadFile(p); err == nil {
			if string(b) == want {
				return p, false, nil
			}
			return p, false, fmt.Errorf("%s exists and is not ours — left alone", p)
		}
		if err := os.WriteFile(p, []byte(want), 0o755); err != nil {
			return p, false, err
		}
		return p, true, nil
	}
	p := filepath.Join(dir, AliasName)
	if fi, err := os.Lstat(p); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			if t, err := os.Readlink(p); err == nil && (t == base || t == exe) {
				return p, false, nil
			}
		}
		return p, false, fmt.Errorf("%s exists and is not ours — left alone", p)
	}
	if err := os.Symlink(base, p); err != nil {
		return p, false, err
	}
	return p, true, nil
}

// AliasHint is what to print when the alias cannot be created.
func AliasHint(exe string, err error) string {
	if strings.Contains(err.Error(), "not ours") {
		return fmt.Sprintf("alias: %v", err)
	}
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("alias: could not create %s.cmd beside %s (%v) — create it yourself with this one line: %s", AliasName, exe, err, strings.TrimSpace(windowsShim(filepath.Base(exe))))
	}
	return fmt.Sprintf("alias: could not create %s beside %s (%v) — create it yourself: ln -s %s %s", AliasName, exe, err, filepath.Base(exe), filepath.Join(filepath.Dir(exe), AliasName))
}
