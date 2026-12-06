// Package projroot is the ONE walk that finds a repo's .ctxoptimize/config.json.
// Everything that reads or writes project-scoped settings goes through it —
// the switch resolver the hooks call, the compress tuning reader, the scope
// resolver and `config --project` writes — so the file a write goes to is the
// file a hook later reads (ADR 2026-12-06-config-scope, decision 7).
//
// It is on the hook hot path: Lstat/Stat only, no process, no store scan.
package projroot

import (
	"os"
	"path/filepath"

	"github.com/muthuishere/ctx-optimize/internal/gitwt"
)

// RelConfig is the project config's path under a project root.
const RelConfig = ".ctxoptimize/config.json"

// Find walks up from start to the nearest directory holding
// .ctxoptimize/config.json, the way git finds .git. The top of a linked
// worktree is a hard boundary: it is searched, never crossed, so a worktree
// nested inside its main checkout never inherits the main checkout's config.
// ok is false when none is found (start itself is unusable included).
func Find(start string) (dir string, ok bool) {
	if start == "" {
		return "", false
	}
	d, err := filepath.Abs(start)
	if err != nil {
		return "", false
	}
	for {
		if st, err := os.Stat(filepath.Join(d, filepath.FromSlash(RelConfig))); err == nil && st.Mode().IsRegular() {
			return d, true
		}
		if gitwt.IsLinkedTop(d) {
			return "", false
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", false
		}
		d = parent
	}
}

// WriteRoot is where a project-scoped WRITE goes: the dir of the existing
// project config (Find), else the top of the git checkout start is in (the
// nearest ancestor with a .git file or directory), else start itself. A write
// from a nested subdirectory therefore never invents a .ctxoptimize/ below the
// repo root.
func WriteRoot(start string) string {
	d, err := filepath.Abs(start)
	if err != nil {
		return start
	}
	if dir, ok := Find(d); ok {
		return dir
	}
	for cur := d; ; {
		if _, err := os.Lstat(filepath.Join(cur, ".git")); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return d
		}
		cur = parent
	}
}
