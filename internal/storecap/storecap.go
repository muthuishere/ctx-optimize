// Package storecap keeps the whole store root (CTX_OPTIMIZE_STORE, default
// ~/ctxoptimize) under a size cap (ADR 2026-11-30-audit-switch-store-cap).
//
// Deletion order, stopping as soon as the root is under the cap:
//
//  1. saved outputs and shrunk image copies under artifacts/, oldest first
//  2. stores of linked worktrees whose checkout is gone (what store gc removes)
//  3. stores of repos and live worktrees, least recently used first
//
// Never deleted: the store of the repo the command runs in, config.json,
// config.yaml, audit.ndjson, compress.ndjson (+ compress.pruned), grammars/,
// toolchain/, this package's own marker and lock, anything that is not
// positively a store (no graph/ under it), symlinks, and anything touched in
// the last ten minutes. Every delete goes through one primitive (remove) that
// refuses a path outside the root and, under go test, a root outside the
// temp dir.
package storecap

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/audit"
)

// DefaultMaxMB is the cap when none is configured (5 GB).
const DefaultMaxMB = 5120

const (
	// MarkerName records the last size check so the automatic path costs one
	// stat when it ran recently and was under the cap.
	MarkerName = "store-cap.checked"
	// LockName serialises prunes; a lock older than lockStale is taken over.
	LockName = "store-cap.lock"
	// RecheckEvery bounds how often the automatic path walks the root.
	RecheckEvery = time.Hour
	lockStale    = 15 * time.Minute
	// Recent is how long a path must be untouched before it may be deleted: a
	// gather or a hook in another process is probably writing it.
	Recent = 10 * time.Minute
)

// Kind is the deletion tier.
type Kind string

const (
	Outputs Kind = "saved outputs"
	Orphans Kind = "orphaned worktree stores"
	Stores  Kind = "least recently used stores"
)

// protectedTop are top-level names that are never candidates.
var protectedTop = map[string]bool{
	"config.json": true, "config.yaml": true, "audit.ndjson": true,
	"compress.ndjson": true, "compress.pruned": true,
	"grammars": true, "toolchain": true, "artifacts": true, // artifacts is tier 1 (files), never as a whole
	MarkerName: true, LockName: true,
	".tokens": true, ".team": true, ".team-cache": true, // a team server's repos (ADR 2026-12-26-query-server)
}

// Item is one thing the plan deletes.
type Item struct {
	Kind     Kind
	Path     string    // absolute
	Rel      string    // relative to the root, slash form
	Bytes    int64     // bytes deleting it really frees (hard links shared elsewhere count 0)
	LastUsed time.Time // newest of the timestamps the store records
	Files    int       // outputs: how many files this item stands for
}

// Orphan is a tier-2 candidate handed in by the caller (it owns the git logic).
type Orphan struct {
	Key   string // top-level store directory name
	Freed int64
}

// Input drives a plan.
type Input struct {
	Root     string
	CapBytes int64
	Protect  []string        // top-level names never deleted (the running repo's key, its base repo)
	Orphans  func() []Orphan // only called when the root is over the cap
	Now      time.Time       // zero = time.Now()
}

// Plan is the result of measuring and ordering.
type Plan struct {
	Root      string
	CapBytes  int64
	Size      int64 // bytes in use (hard links counted once)
	Items     []Item
	Freed     int64 // estimated bytes the items free
	After     int64
	StillOver bool             // everything deletable is in the plan and the root is still over the cap
	Protected map[string]int64 // protected top-level entries and their bytes (toolchain, grammars...)
	WalkTime  time.Duration
	Entries   int
}

// Over reports whether the root is above the cap.
func (p *Plan) Over() bool { return p.Size > p.CapBytes }

type topInfo struct {
	name     string
	bytes    int64
	freed    int64
	lastUsed time.Time
	newest   time.Time
	isStore  bool
}

type outFile struct {
	path  string
	rel   string
	bytes int64
	mod   time.Time
}

var usedNames = map[string]bool{"usage.ndjson": true, "nodes.ndjson": true, "edges.ndjson": true,
	"manifest.json": true, "source.json": true, "modules.json": true}

// scan walks the root once: total size (inodes counted once), per top-level
// entry bytes / freed / last used, and the artifact files.
func scan(root string) (total int64, tops map[string]*topInfo, outs []outFile, entries int, err error) {
	tops = map[string]*topInfo{}
	seen := map[[2]uint64]bool{}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil // unreadable entry: skip, never fail the verb
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil || rel == "." {
			return nil
		}
		top := rel
		if i := strings.IndexRune(rel, filepath.Separator); i >= 0 {
			top = rel[:i]
		}
		fi, ierr := d.Info() // Lstat semantics: a symlink is itself, never followed
		if ierr != nil {
			return nil
		}
		t := tops[top]
		if t == nil {
			t = &topInfo{name: top}
			tops[top] = t
			entries++
		}
		if d.IsDir() {
			return nil // directory mtimes say nothing about use (a copy or restore resets them)
		}
		size := fi.Size()
		id, nlink, ok := fileID(fi)
		count := true
		if ok && nlink > 1 {
			if seen[id] {
				count = false
			} else {
				seen[id] = true
			}
		}
		if count {
			total += size
			t.bytes += size
		}
		if nlink <= 1 {
			t.freed += size
		}
		if fi.ModTime().After(t.newest) {
			t.newest = fi.ModTime()
		}
		if usedNames[d.Name()] && fi.ModTime().After(t.lastUsed) {
			t.lastUsed = fi.ModTime()
		}
		if d.Name() == "nodes.ndjson" && filepath.Base(filepath.Dir(p)) == "graph" {
			t.isStore = true
		}
		if top == "artifacts" && d.Type().IsRegular() {
			outs = append(outs, outFile{path: p, rel: filepath.ToSlash(rel), bytes: size, mod: fi.ModTime()})
		}
		return nil
	})
	return
}

// Measure returns the bytes in use under root (hard links counted once).
func Measure(root string) (int64, time.Duration, error) {
	t0 := time.Now()
	total, _, _, _, err := scan(root)
	return total, time.Since(t0), err
}

// MakePlan measures root and orders the deletions needed to get under the cap.
// It deletes nothing.
func MakePlan(in Input) (*Plan, error) {
	if in.Root == "" || in.CapBytes <= 0 {
		return nil, errors.New("storecap: root and a positive cap are required")
	}
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	t0 := time.Now()
	total, tops, outs, entries, err := scan(in.Root)
	if err != nil {
		return nil, err
	}
	p := &Plan{Root: in.Root, CapBytes: in.CapBytes, Size: total, After: total,
		Protected: map[string]int64{}, WalkTime: time.Since(t0), Entries: entries}
	for _, n := range []string{"toolchain", "grammars"} {
		if t := tops[n]; t != nil {
			p.Protected[n] = t.bytes
		}
	}
	if !p.Over() {
		return p, nil
	}
	protect := map[string]bool{}
	for _, n := range in.Protect {
		if n = topSegment(n); n != "" {
			protect[n] = true
		}
	}
	projected := total
	take := func(it Item) bool {
		if it.Bytes <= 0 {
			return false
		}
		p.Items = append(p.Items, it)
		p.Freed += it.Bytes
		projected -= it.Bytes
		return projected <= in.CapBytes
	}
	done := false
	// 1. saved outputs and shrunk images, oldest first
	sort.Slice(outs, func(i, j int) bool { return outs[i].mod.Before(outs[j].mod) })
	for _, o := range outs {
		if now.Sub(o.mod) < Recent {
			continue
		}
		if take(Item{Kind: Outputs, Path: o.path, Rel: o.rel, Bytes: o.bytes, LastUsed: o.mod, Files: 1}) {
			done = true
			break
		}
	}
	// 2. orphaned worktree stores, least recently used first
	if !done {
		var orph []Item
		for _, o := range orphansOf(in) {
			t := tops[o.Key]
			if t == nil || protect[o.Key] || protectedTop[o.Key] || now.Sub(newestOf(t)) < Recent {
				continue
			}
			orph = append(orph, Item{Kind: Orphans, Path: filepath.Join(in.Root, o.Key), Rel: o.Key, Bytes: t.freed, LastUsed: usedAt(t)})
		}
		sort.Slice(orph, func(i, j int) bool { return orph[i].LastUsed.Before(orph[j].LastUsed) })
		for _, it := range orph {
			if take(it) {
				done = true
				break
			}
		}
	}
	// 3. every other positively identified store, least recently used first
	if !done {
		isOrphan := map[string]bool{}
		for _, o := range orphansOf(in) {
			isOrphan[o.Key] = true
		}
		var cand []Item
		for name, t := range tops {
			if !t.isStore || protect[name] || protectedTop[name] || isOrphan[name] || strings.HasPrefix(name, ".") || now.Sub(newestOf(t)) < Recent {
				continue
			}
			if fi, err := os.Lstat(filepath.Join(in.Root, name)); err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
				continue
			}
			cand = append(cand, Item{Kind: Stores, Path: filepath.Join(in.Root, name), Rel: name, Bytes: t.freed, LastUsed: usedAt(t)})
		}
		sort.Slice(cand, func(i, j int) bool {
			if !cand[i].LastUsed.Equal(cand[j].LastUsed) {
				return cand[i].LastUsed.Before(cand[j].LastUsed)
			}
			return cand[i].Rel < cand[j].Rel
		})
		for _, it := range cand {
			if take(it) {
				done = true
				break
			}
		}
	}
	p.After = projected
	p.StillOver = !done && projected > in.CapBytes
	return p, nil
}

func orphansOf(in Input) []Orphan {
	if in.Orphans == nil {
		return nil
	}
	return in.Orphans()
}

func newestOf(t *topInfo) time.Time { return t.newest }

// usedAt is the freshest timestamp the store records: the last query
// (metrics/usage.ndjson), the last gather (graph/*.ndjson, manifest.json,
// source.json, modules.json). A store with none falls back to its newest mtime.
func usedAt(t *topInfo) time.Time {
	if !t.lastUsed.IsZero() {
		return t.lastUsed
	}
	return t.newest
}

func topSegment(key string) string {
	key = filepath.ToSlash(strings.TrimSpace(key))
	key = strings.TrimPrefix(key, "/")
	if i := strings.IndexByte(key, '/'); i >= 0 {
		key = key[:i]
	}
	return key
}

// guardRoot is the safety net for tests: a test binary may only delete inside
// the temp dir. The real store (a developer's ~/ctxoptimize) is never reachable.
func guardRoot(root string) error {
	if flag.Lookup("test.v") == nil {
		return nil
	}
	r, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return err
	}
	if r != tmp && !strings.HasPrefix(r, tmp+string(filepath.Separator)) {
		return fmt.Errorf("storecap: refusing to delete in a test outside %s: %s", tmp, r)
	}
	return nil
}

// remove is THE delete primitive: the path must be strictly inside root.
func remove(root, path string) error {
	if err := guardRoot(root); err != nil {
		return err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("storecap: %s is outside %s", path, root)
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return os.Remove(path) // a file or a link: only that entry, never its target
	}
	return os.RemoveAll(path)
}

// Result is what Apply did.
type Result struct {
	Deleted []Item
	Freed   int64 // estimated bytes freed
	Skipped []string
}

// Apply deletes the plan's items. Each is re-checked right before removal
// (still there, not touched in the last Recent). A failure is reported in
// Skipped, never fatal. Audit lines go to <root>/audit.ndjson: one per deleted
// store, one per outputs batch.
func Apply(p *Plan, action string, now time.Time) (*Result, error) {
	if err := guardRoot(p.Root); err != nil {
		return nil, err
	}
	if now.IsZero() {
		now = time.Now()
	}
	res := &Result{}
	outFiles, outBytes := 0, int64(0)
	for _, it := range p.Items {
		if it.Kind == Stores || it.Kind == Orphans { // re-check right before deleting
			if m, err := latestMod(it.Path); err == nil && now.Sub(m) < Recent {
				res.Skipped = append(res.Skipped, it.Rel+": touched in the last 10 minutes")
				continue
			}
		}
		if err := remove(p.Root, it.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			res.Skipped = append(res.Skipped, it.Rel+": "+err.Error())
			continue
		}
		res.Deleted = append(res.Deleted, it)
		res.Freed += it.Bytes
		switch it.Kind {
		case Outputs:
			outFiles++
			outBytes += it.Bytes
		default:
			_ = audit.Append(p.Root, audit.Line{Actor: "cli", Action: action + " " + string(it.Kind), Target: it.Rel})
		}
	}
	if outFiles > 0 {
		_ = audit.Append(p.Root, audit.Line{Actor: "cli", Action: action + " " + string(Outputs), Target: fmt.Sprintf("artifacts (%d files, %d bytes)", outFiles, outBytes)})
	}
	return res, nil
}

// latestMod is the newest mtime anywhere under dir (best effort).
func latestMod(dir string) (time.Time, error) {
	var m time.Time
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if fi, e := d.Info(); e == nil && fi.ModTime().After(m) {
			m = fi.ModTime()
		}
		return nil
	})
	return m, err
}

// ---- lock + marker (the automatic path) ----

// Lock takes <root>/store-cap.lock (O_EXCL, portable). A lock older than 15
// minutes is a dead process and is taken over. ok=false means another prune
// is running.
func Lock(root string) (release func(), ok bool) {
	path := filepath.Join(root, LockName)
	for try := 0; try < 2; try++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			fmt.Fprintf(f, "%d\n", os.Getpid())
			f.Close()
			return func() { os.Remove(path) }, true
		}
		if fi, serr := os.Stat(path); serr == nil && time.Since(fi.ModTime()) > lockStale {
			os.Remove(path)
			continue
		}
		return nil, false
	}
	return nil, false
}

// marker is the persisted last check.
// The time of the check is the FILE's mtime, not content, so the file is
// byte-identical across runs over the same store (the determinism tests diff
// every store file).
type marker struct {
	Over bool  `json:"over"`
	Cap  int64 `json:"cap"`
}

func readMarker(root string) (m marker, at time.Time, ok bool) {
	p := filepath.Join(root, MarkerName)
	b, err := os.ReadFile(p)
	if err != nil || json.Unmarshal(b, &m) != nil {
		return m, at, false
	}
	fi, err := os.Stat(p)
	if err != nil {
		return m, at, false
	}
	return m, fi.ModTime(), true
}

func writeMarker(root string, m marker) {
	b, _ := json.Marshal(m)
	tmp := filepath.Join(root, MarkerName+".tmp")
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, filepath.Join(root, MarkerName))
	}
}

// Due reports whether the automatic check should walk the root now: no marker,
// the cap changed, the last check was over the cap, or it is older than RecheckEvery.
// When it is not due the cost is one small file read.
func Due(root string, capBytes int64, now time.Time) bool {
	m, at, ok := readMarker(root)
	if !ok || m.Cap != capBytes || m.Over {
		return true
	}
	return now.Sub(at) >= RecheckEvery
}

// RecordCheck stores the size seen by a check (after any deletion).
func RecordCheck(root string, bytes, capBytes int64, now time.Time) {
	writeMarker(root, marker{Over: bytes > capBytes, Cap: capBytes})
	os.Chtimes(filepath.Join(root, MarkerName), now, now)
}
