// Package gitwt recognises git LINKED WORKTREES without running git.
//
// A linked worktree (git worktree add) has a .git FILE, not a directory:
//
//	gitdir: <common>/worktrees/<id>
//
// and that gitdir holds a "commondir" file pointing back at the shared .git.
// A submodule also has a .git file, but its gitdir lives under .git/modules/
// and has NO commondir, so it is not a worktree. One Lstat plus two small
// reads on a path the scope walk already visits; no process is spawned.
// Design: openspec/changes/2026-11-29-worktree-aware-store (decision A1).
package gitwt

import (
	"os"
	"path/filepath"
	"strings"
)

// Info describes the checkout that owns a directory.
type Info struct {
	Linked    bool   // a linked worktree (never true for a main checkout or a submodule)
	ID        string // git's worktree id: the directory name under <common>/worktrees/
	Top       string // the checkout top: the directory holding the .git file
	CommonDir string // the shared git dir
	MainRoot  string // the main checkout's directory; "" for a bare repository
	RootName  string // main checkout basename, or the bare repo's name minus ".git"
}

// Find returns the worktree info for dir, looking upward for the nearest
// .git entry the way git does. Anything that is not a well-formed linked
// worktree (a main checkout, a submodule, a non-git directory, a .git file
// whose gitdir is missing or unreadable) yields the zero Info: callers then
// behave exactly as they did before worktrees were recognised, and a broken
// pointer never makes a verb fail.
func Find(dir string) Info {
	d, err := filepath.Abs(dir)
	if err != nil {
		return Info{}
	}
	for {
		fi, err := os.Lstat(filepath.Join(d, ".git"))
		if err == nil {
			if fi.IsDir() {
				return Info{} // a main checkout (or a clone): the key stays what it was
			}
			return parse(d)
		}
		parent := filepath.Dir(d)
		if parent == d {
			return Info{}
		}
		d = parent
	}
}

// IsLinkedTop reports whether dir itself is the top of a linked worktree.
func IsLinkedTop(dir string) bool {
	fi, err := os.Lstat(filepath.Join(dir, ".git"))
	if err != nil || fi.IsDir() {
		return false
	}
	return parse(dir).Linked
}

// IsNestedCheckout reports whether dir contains its own .git (file or
// directory): another checkout, a linked worktree or a submodule. Walks skip
// such a directory (never the walk root) as git itself does.
func IsNestedCheckout(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

func parse(top string) Info {
	b, err := os.ReadFile(filepath.Join(top, ".git"))
	if err != nil {
		return Info{}
	}
	line := strings.TrimSpace(string(b))
	const pfx = "gitdir:"
	if !strings.HasPrefix(line, pfx) {
		return Info{}
	}
	gitdir := strings.TrimSpace(strings.TrimPrefix(line, pfx))
	if !filepath.IsAbs(gitdir) {
		gitdir = filepath.Join(top, gitdir)
	}
	gitdir = filepath.Clean(gitdir)
	if fi, err := os.Stat(gitdir); err != nil || !fi.IsDir() {
		return Info{} // dangling pointer (moved or pruned repo): not a worktree we can name
	}
	cb, err := os.ReadFile(filepath.Join(gitdir, "commondir"))
	if err != nil {
		return Info{} // submodule gitdirs (.git/modules/<name>) have no commondir
	}
	common := strings.TrimSpace(string(cb))
	if common == "" {
		return Info{}
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(gitdir, common)
	}
	common = filepath.Clean(common)
	in := Info{Linked: true, ID: filepath.Base(gitdir), Top: top, CommonDir: common}
	if filepath.Base(common) == ".git" {
		in.MainRoot = filepath.Dir(common)
		in.RootName = filepath.Base(in.MainRoot)
		return in
	}
	// Bare repository: no main checkout. Name it after the bare dir, without
	// ".git"; a conventional hidden container (".bare") borrows its parent's name.
	n := strings.TrimSuffix(filepath.Base(common), ".git")
	if n == "" || strings.HasPrefix(n, ".") {
		n = filepath.Base(filepath.Dir(common))
	}
	in.RootName = n
	return in
}
