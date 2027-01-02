package app

// store gc: list, and with --yes delete, the stores of linked worktrees whose
// checkout is gone (ADR 2026-11-29-worktree-aware-store, decisions C1 and C2).
//
// Read-only unless --yes. It scans the store ROOT, never a scope resolved from
// the working directory, and it only ever considers top-level directories named
// <repo>--wt-<id>: a main checkout's store has no such suffix and is never
// touched. A worktree store is orphaned when no checkout path recorded in it
// still exists and git no longer lists the worktree as live (registered with
// its .git file present, or locked).

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/audit"
	"github.com/muthuishere/ctx-optimize/internal/freshness"
	"github.com/muthuishere/ctx-optimize/internal/gitwt"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

type orphanStore struct {
	key   string
	dir   string
	paths []string // checkouts the store recorded
	total int64
	freed int64 // bytes deleting it alone really frees (a hardlink shared with another store frees nothing)
	scan  store.DirScan
}

// recordedPaths reads every source.json under a store dir (the root store and
// its nested module stores) and returns the checkout paths they name.
func recordedPaths(dir string) []string {
	var out []string
	seen := map[string]bool{}
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case "graph", "wiki", "cards", "hooks", "reflections", "metrics":
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() != "source.json" {
			return nil
		}
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			return nil
		}
		var srcs []freshness.Source
		if json.Unmarshal(b, &srcs) != nil {
			return nil
		}
		for _, s := range srcs {
			if s.Path != "" && !seen[s.Path] {
				seen[s.Path] = true
				out = append(out, s.Path)
			}
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// worktreeStoreNames lists the top-level worktree store keys under root.
func worktreeStoreNames(root string) []string {
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		n := e.Name()
		if i := strings.LastIndex(n, wtSeparator); e.IsDir() && i > 0 && i+len(wtSeparator) < len(n) {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// commonDirsFor finds the shared git dirs of the repo a worktree store belongs
// to: from the checkouts its siblings recorded (the main store and any other
// worktree store of the same repo).
func commonDirsFor(root, baseKey string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(c string) {
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	names := []string{baseKey}
	for _, n := range worktreeStoreNames(root) {
		if strings.HasPrefix(n, baseKey+wtSeparator) {
			names = append(names, n)
		}
	}
	for _, n := range names {
		for _, p := range recordedPaths(filepath.Join(root, n)) {
			for d := p; ; d = filepath.Dir(d) {
				if fi, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
					if fi.IsDir() {
						add(filepath.Join(d, ".git"))
					} else if in := gitwt.Find(d); in.Linked {
						add(in.CommonDir)
					}
					break
				}
				if filepath.Dir(d) == d {
					break
				}
			}
		}
	}
	return out
}

// worktreeLive reports whether git still lists a worktree with this id as a
// live one: registered under a common dir, its .git file present (or locked).
func worktreeLive(commons []string, id string) bool {
	for _, c := range commons {
		ents, err := os.ReadDir(filepath.Join(c, "worktrees"))
		if err != nil {
			continue
		}
		for _, e := range ents {
			if !e.IsDir() || store.SanitizeKey(e.Name()) != id {
				continue
			}
			wd := filepath.Join(c, "worktrees", e.Name())
			if _, err := os.Stat(filepath.Join(wd, "locked")); err == nil {
				return true
			}
			if b, err := os.ReadFile(filepath.Join(wd, "gitdir")); err == nil {
				if _, err := os.Stat(strings.TrimSpace(string(b))); err == nil {
					return true
				}
			}
		}
	}
	return false
}

// orphanedWorktreeStores returns the worktree stores under root whose checkout
// is gone. repoBase restricts to one repo's stores ("" = all).
func orphanedWorktreeStores(root, repoBase string) []orphanStore {
	var out []orphanStore
	for _, name := range worktreeStoreNames(root) {
		i := strings.LastIndex(name, wtSeparator)
		base, id := name[:i], name[i+len(wtSeparator):]
		if repoBase != "" && base != repoBase {
			continue
		}
		dir := filepath.Join(root, name)
		paths := recordedPaths(dir)
		if len(paths) == 0 {
			continue // nothing says where it came from: not ours to judge
		}
		alive := false
		for _, p := range paths {
			if _, err := os.Stat(p); err == nil {
				alive = true
				break
			}
		}
		if alive || worktreeLive(commonDirsFor(root, base), id) {
			continue
		}
		scan := store.ScanDir(dir)
		out = append(out, orphanStore{key: name, dir: dir, paths: paths, total: scan.Total, freed: store.Freed(scan), scan: scan})
	}
	return out
}

func humanBytes(n int64) string {
	const u = 1024
	if n < u {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(u), 0
	for m := n / u; m >= u; m /= u {
		div *= u
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func cmdStoreGC(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	if len(f.args) > 0 {
		return fmt.Errorf("store gc takes no argument — it scans the whole store root (use --store DIR to point elsewhere)")
	}
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	orphans := orphanedWorktreeStores(root, "")
	if len(orphans) == 0 {
		fmt.Fprintln(stdout, "no orphaned worktree stores")
		return nil
	}
	var total int64
	var scans []store.DirScan
	for _, o := range orphans {
		total += o.total
		scans = append(scans, o.scan)
	}
	freed := store.Freed(scans...)
	verb := "would delete"
	if f.bools["yes"] {
		verb = "deleting"
	}
	fmt.Fprintf(stdout, "%s %d orphaned worktree store(s), %s (%s freed; the rest is shared by hardlink with live stores):\n",
		verb, len(orphans), humanBytes(total), humanBytes(freed))
	for _, o := range orphans {
		fmt.Fprintf(stdout, "  %s  %s  checkout gone: %s\n", o.key, humanBytes(o.total), o.paths[0])
	}
	if !f.bools["yes"] {
		fmt.Fprintln(stdout, "dry run — nothing deleted. pass --yes to delete them")
		return nil
	}
	n := 0
	var gone []store.DirScan // a skipped store frees nothing, and neither does what it shares
	for _, o := range orphans {
		if _, _, derr := store.Delete(root, o.key, true); derr != nil {
			fmt.Fprintf(stdout, "  skipped %s: %v\n", o.key, derr)
			continue
		}
		n++
		gone = append(gone, o.scan)
		if aerr := audit.Append(root, audit.Line{Actor: "cli", Action: "store.gc", Target: o.key}); aerr != nil {
			fmt.Fprintf(stdout, "warning: %s deleted but audit log not written: %v\n", o.key, aerr)
		}
	}
	fmt.Fprintf(stdout, "deleted %d of %d store(s), %s freed\n", n, len(orphans), humanBytes(store.Freed(gone...)))
	return nil
}

// orphanHint is the one line up prints when THIS repo has orphaned worktree
// stores ("" when it has none). It never deletes.
func orphanHint(root, rootKey, dir string, storeFlag string) string {
	base := rootKey
	if in := gitwt.Find(dir); in.Linked {
		base = strings.TrimSuffix(strings.SplitN(rootKey, "/", 2)[0], wtSuffix(in))
	}
	orphans := orphanedWorktreeStores(root, base)
	if len(orphans) == 0 {
		return ""
	}
	var total int64
	for _, o := range orphans {
		total += o.total
	}
	cmd := "ctx-optimize store gc"
	if storeFlag != "" {
		cmd += " --store " + storeFlag
	}
	return fmt.Sprintf("note: %d orphaned worktree store(s) of this repo (%s) — their checkout is gone; list them with `%s`, delete with `%s --yes`\n",
		len(orphans), humanBytes(total), cmd, cmd)
}
