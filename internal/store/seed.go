package store

// Seeding: a linked worktree's store may start from another checkout's store
// of the same repository when the module's content is provably the same
// (openspec/changes/2026-11-29-worktree-aware-store, decision B0). The ONLY
// files that cross are the graph, its lookup index and the source-run stamps.
// Everything else in a store (usage, feedback, metrics, reflections, cards,
// audit files, wiki pages, the manifest and the source record) belongs to one
// checkout and is written fresh by the checkout that owns it.
//
// A file is hardlinked only when the caller says the HEADs are equal. Every
// store writer replaces by rename (writeNDJSON, writeIndex, the stamp, the
// wiki page writer), so a later gather in either checkout swaps in a new inode
// and never writes through the link; a test pins that. A link that fails
// (another volume, a filesystem without links) degrades to a copy.

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
)

var seedSeq atomic.Uint64

// SeedFrom places src's graph artifacts into s: graph/nodes.ndjson,
// graph/edges.ndjson, every file directly under graph/index/ and
// sources.json. link requests hardlinks. The returned mode is "linked" when
// every placed file shares an inode with its source, else "copied". s must
// have no graph yet; on error everything this call placed is removed again so
// the caller falls back to a normal gather over an empty store.
func (s *Store) SeedFrom(src *Store, link bool) (mode string, err error) {
	if _, serr := os.Stat(src.nodesPath()); serr != nil {
		return "", fmt.Errorf("seed: source store has no graph: %w", serr)
	}
	type item struct{ from, to string }
	items := []item{{src.nodesPath(), s.nodesPath()}}
	if _, serr := os.Stat(src.edgesPath()); serr == nil {
		items = append(items, item{src.edgesPath(), s.edgesPath()})
	}
	if ents, rerr := os.ReadDir(src.indexDir()); rerr == nil {
		var names []string
		for _, e := range ents {
			if e.Type().IsRegular() && !strings.Contains(e.Name(), ".tmp-") {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, n := range names {
			items = append(items, item{filepath.Join(src.indexDir(), n), filepath.Join(s.indexDir(), n)})
		}
	}
	if _, serr := os.Stat(filepath.Join(src.Dir, "sources.json")); serr == nil {
		items = append(items, item{filepath.Join(src.Dir, "sources.json"), filepath.Join(s.Dir, "sources.json")})
	}
	var placed []string
	mode = "linked"
	if !link {
		mode = "copied"
	}
	for _, it := range items {
		// sources.json is rewritten in place by its owner: always a copy.
		linkIt := link && filepath.Base(it.to) != "sources.json"
		linked, perr := placeFile(it.from, it.to, linkIt)
		if perr != nil {
			for _, p := range placed {
				os.Remove(p)
			}
			return "", perr
		}
		placed = append(placed, it.to)
		if link && !linked && filepath.Base(it.to) != "sources.json" {
			mode = "copied"
		}
	}
	return mode, nil
}

// placeFile puts from at to by temp name plus rename. It hardlinks when asked
// and able, else copies (keeping the mtime, which the lookup index's content
// stamp is checked against).
func placeFile(from, to string, link bool) (linked bool, err error) {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return false, err
	}
	if link {
		tmp := fmt.Sprintf("%s.tmp-seed-%d-%d", to, os.Getpid(), seedSeq.Add(1))
		if lerr := os.Link(from, tmp); lerr == nil {
			if rerr := os.Rename(tmp, to); rerr != nil {
				os.Remove(tmp)
				return false, rerr
			}
			return true, nil
		}
		// EXDEV or any other link failure: fall through to a copy.
	}
	return false, copyFileAtomic(from, to)
}

func copyFileAtomic(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	f, err := createTemp(to)
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := io.Copy(f, in); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		os.Remove(tmp)
		return err
	}
	_ = os.Chtimes(tmp, fi.ModTime(), fi.ModTime())
	if err := os.Rename(tmp, to); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// HasGraph reports whether s holds a non-empty graph.
func (s *Store) HasGraph() bool {
	fi, err := os.Stat(s.nodesPath())
	return err == nil && fi.Size() > 0
}

// BreakLinks replaces every hardlinked regular file under dir (nested module
// stores included) by a private copy, so a writer the store does not control
// (a user's remote pull script using cp or rsync --inplace) can never write
// through into another checkout's store. Returns how many files it unlinked.
func BreakLinks(dir string) (int, error) {
	n := 0
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() {
			return err
		}
		fi, ierr := d.Info()
		if ierr != nil || linkCount(fi) <= 1 {
			return nil
		}
		if cerr := copyFileAtomic(p, p); cerr != nil {
			return cerr
		}
		n++
		return nil
	})
	return n, err
}

// DirUsage walks dir and returns the apparent bytes of every file and the
// part of it that deleting dir would really free: a file with another hard
// link elsewhere (a store seeded from a sibling) frees nothing.
func DirUsage(dir string) (total, freed int64) {
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		fi, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		total += fi.Size()
		if linkCount(fi) <= 1 {
			freed += fi.Size()
		}
		return nil
	})
	return total, freed
}
