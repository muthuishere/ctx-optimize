// Package storecap keeps everything ctx-optimize writes under one size limit
// (ADR 2027-01-01-one-disk-limit). places.go lists where we write, what may be
// cleaned and in which order; deletion stops as soon as what is left is under
// the limit.
//
// Never deleted: the store of the repo the command runs in, settings, sign-ins,
// profiles, audit.ndjson, user-made grammar packs, a team server's data,
// anything we did not create, symlink targets, and anything touched in the last
// ten minutes. Every delete goes through one primitive (remove) that refuses a
// path outside its known folder and, under go test, a folder outside the temp
// dir.
package storecap

import (
	"bufio"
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
	"github.com/muthuishere/ctx-optimize/internal/compressstats"
	"github.com/muthuishere/ctx-optimize/internal/filelock"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// DefaultMaxMB is the most the default limit ever is (3 GB).
const DefaultMaxMB = 3072

const (
	// MarkerName records the last size check so the automatic path costs one
	// stat when it ran recently and was under the cap.
	MarkerName = "store-cap.checked"
	// LockName serialises prunes: the operating system holds it, so it ends with
	// the process and there is nothing stale to take over.
	LockName = "store-cap.flock"
	// oldLockName is what earlier versions made; still never a candidate.
	oldLockName = "store-cap.lock"
	// RecheckEvery bounds how often the automatic path walks the root.
	RecheckEvery = time.Hour
	// NoticeName holds a message not yet shown; NoticedName says it was shown
	// (its mtime is when). See the default-limit pause in internal/app.
	NoticeName  = "store-cap.notice"
	NoticedName = "store-cap.noticed"
	// Recent is how long a path must be untouched before it may be deleted: a
	// gather or a hook in another process is probably writing it.
	Recent = 10 * time.Minute
)

// Item is one thing the plan deletes.
type Item struct {
	Kind     Kind
	Base     string    // the known folder Path is in; "" = the store root
	Path     string    // absolute
	Rel      string    // relative to Base, slash form
	Bytes    int64     // bytes deleting it really frees (hard links shared elsewhere count 0)
	LastUsed time.Time // newest of the timestamps the store records
	Files    int       // outputs: how many files this item stands for

	own   int64          // Bytes without what is shared with other items
	links map[*inode]int // names of shared files in the item
}

// Orphan is a tier candidate handed in by the caller (it owns the git logic).
type Orphan struct {
	Key   string // top-level store directory name
	Freed int64
}

// Folders are the known places outside the store root that we write to. An
// empty field is not looked at. Each must be the exact folder its writer uses;
// known() drops one that does not look like it.
type Folders struct {
	Toolchain string // ~/ctxoptimize/toolchain
	Cache     string // <user cache>/ctx-optimize/wazero
	Temp      string // os.TempDir()
	Copilot   string // <temp>/ctx-optimize-copilot-<uid>/artifacts
}

// Input drives a plan.
type Input struct {
	Root     string
	CapBytes int64
	Protect  []string        // top-level names never deleted (the running repo's key, its base repo)
	Orphans  func() []Orphan // only called when the root is over the cap
	Now      time.Time       // zero = time.Now()
	Folders  Folders
	KeepDays int // log lines older than this may go; 0 = 7
}

// Use is what one kind takes on disk.
type Use struct {
	Kind  Kind
	Bytes int64
	Count int
}

// Plan is the result of measuring and ordering.
type Plan struct {
	Root      string
	CapBytes  int64
	Size      int64 // bytes counted against the limit (hard links counted once)
	InUse     int64 // caches, tools and temp files touched just now: not counted
	Uses      []Use // Size + InUse by kind, in deletion order, Other last
	Items     []Item
	Freed     int64 // estimated bytes the items free
	After     int64
	StillOver bool // everything deletable is in the plan and the root is still over the cap
	KeepDays  int
	WalkTime  time.Duration
	Entries   int // files and directories the plan grouped what it saw into
}

// Over reports whether what we wrote is above the cap.
func (p *Plan) Over() bool { return p.Size > p.CapBytes }

// inode is a file with more than one name: names of them in all, size bytes
// freed only when the last one goes.
type inode struct {
	names int
	size  int64
}

// freeing takes the names of one more deleted item into gone, and returns the
// bytes of the shared files that now have no name left.
func freeing(gone, links map[*inode]int) (n int64) {
	for f, k := range links {
		before := gone[f]
		gone[f] = before + k
		if before < f.names && before+k >= f.names {
			n += f.size
		}
	}
	return n
}

type unit struct {
	links map[*inode]int // names of shared files in this unit

	place        *place // nil: a top-level entry of the root
	base, rel    string
	top          string // first path segment
	bytes, freed int64
	lastUsed     time.Time
	newest       time.Time
	count        int
	bad          bool // something in it could not be read: never deleted
	isStore      bool
	team         bool
}

var usedNames = map[string]bool{"usage.ndjson": true, "nodes.ndjson": true, "edges.ndjson": true,
	"manifest.json": true, "source.json": true, "modules.json": true}

type scanner struct {
	seen  map[[2]uint64]*inode
	units map[string]*unit
}

// known returns the folders to look at: the root, then each extra one only when
// it is the exact kind of folder we write, is a real directory (never a
// symlink) and is not already inside the root.
func known(root string, f Folders) map[folder]string {
	out := map[folder]string{inRoot: root}
	add := func(id folder, dir string, ok func(string) bool) {
		if dir == "" || !filepath.IsAbs(dir) {
			return
		}
		dir = filepath.Clean(dir)
		if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() || within(root, dir) || !ok(dir) {
			return
		}
		out[id] = dir
	}
	name := func(p string) string { return filepath.Base(p) }
	add(inToolchain, f.Toolchain, func(d string) bool { return name(d) == "toolchain" && name(filepath.Dir(d)) == "ctxoptimize" })
	add(inCache, f.Cache, func(d string) bool { return name(d) == "wazero" })
	add(inTemp, f.Temp, func(d string) bool { return d == filepath.Clean(os.TempDir()) })
	add(inCopilot, f.Copilot, func(d string) bool {
		up := filepath.Dir(d)
		return name(d) == "artifacts" && strings.HasPrefix(name(up), "ctx-optimize-copilot") && filepath.Dir(up) == filepath.Clean(os.TempDir())
	})
	return out
}

// within reports p strictly inside dir (lexically).
func within(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func claim(id folder, rel string) (*place, string) {
	for i := range places {
		if places[i].in == id {
			if u := places[i].unit(rel); u != "" {
				return &places[i], u
			}
		}
	}
	return nil, ""
}

// walk adds every file under start (inside base) to its unit.
func (s *scanner) walk(id folder, base, start string) {
	filepath.WalkDir(start, func(p string, d fs.DirEntry, werr error) error {
		rel, rerr := filepath.Rel(base, p)
		if rerr != nil || rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		top := rel
		if i := strings.IndexByte(rel, '/'); i >= 0 {
			top = rel[:i]
		}
		if werr != nil { // unreadable: skip, and never delete what holds it
			for _, u := range s.units {
				if u.base == base && (u.rel == rel || strings.HasPrefix(rel, u.rel+"/")) {
					u.bad = true
				}
			}
			if id == inRoot {
				s.unit(nil, base, top, top).bad = true
			}
			return nil
		}
		if d.IsDir() || isWriteLock(p) {
			return nil // directory mtimes say nothing about use (a copy or restore resets them)
		}
		fi, ierr := d.Info() // Lstat semantics: a symlink is itself, never followed
		if ierr != nil {
			return nil
		}
		pl, urel := claim(id, rel)
		var u *unit
		switch {
		case pl != nil:
			key := urel
			u = s.unit(pl, base, key, top)
		case id == inRoot:
			u = s.unit(nil, base, top, top)
		default:
			return nil // not ours
		}
		size := fi.Size()
		fid, nlink, ok := fileID(fi)
		if !ok || nlink <= 1 {
			u.bytes += size
			u.freed += size
		} else {
			if s.seen[fid] == nil {
				s.seen[fid] = &inode{names: int(nlink), size: size}
				u.bytes += size
			}
			if u.links == nil {
				u.links = map[*inode]int{}
			}
			u.links[s.seen[fid]]++
		}
		u.count++
		if fi.ModTime().After(u.newest) {
			u.newest = fi.ModTime()
		}
		if pl == nil && id == inRoot {
			if usedNames[d.Name()] && fi.ModTime().After(u.lastUsed) {
				u.lastUsed = fi.ModTime()
			}
			if d.Name() == "nodes.ndjson" && filepath.Base(filepath.Dir(p)) == "graph" {
				u.isStore = true
			}
			if teamFiles[d.Name()] {
				u.team = true
			}
		}
		return nil
	})
}

func (s *scanner) unit(pl *place, base, rel, top string) *unit {
	key := base + "\x00" + rel
	if pl == nil {
		key = base + "\x00top\x00" + rel
	}
	u := s.units[key]
	if u == nil {
		u = &unit{place: pl, base: base, rel: rel, top: top}
		s.units[key] = u
	}
	return u
}

func scan(root string, f Folders) (map[string]*unit, error) {
	if _, err := os.ReadDir(root); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	s := &scanner{seen: map[[2]uint64]*inode{}, units: map[string]*unit{}}
	dirs := known(root, f)
	s.walk(inRoot, root, root)
	for _, id := range []folder{inToolchain, inCache, inCopilot, inTemp} {
		base, ok := dirs[id]
		if !ok {
			continue
		}
		if id != inTemp {
			s.walk(id, base, base)
			continue
		}
		// the temp folder holds everyone's files: look only at names we claim
		ents, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, e := range ents {
			n := e.Name()
			if e.IsDir() {
				n += "/" // a directory entry claims only as a directory
			}
			if pl, _ := claim(inTemp, strings.TrimSuffix(n, "/")); pl == nil || pl.dir != e.IsDir() {
				continue
			}
			if fi, err := e.Info(); err != nil || !ownedByUs(fi) {
				continue
			}
			s.walk(inTemp, base, filepath.Join(base, e.Name()))
		}
	}
	return s.units, nil
}

// Measure returns the bytes in use under root (hard links counted once).
func Measure(root string) (total int64, took time.Duration, err error) {
	t0 := time.Now()
	units, err := scan(root, Folders{})
	for _, u := range units {
		total += u.bytes
	}
	return total, time.Since(t0), err
}

// MakePlan measures everything we wrote and orders the deletions needed to get
// under the cap. It deletes nothing.
func MakePlan(in Input) (*Plan, error) {
	if in.Root == "" || in.CapBytes <= 0 {
		return nil, errors.New("storecap: root and a positive cap are required")
	}
	in.Root = filepath.Clean(in.Root)
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	keep := in.KeepDays
	if keep <= 0 {
		keep = 7
	}
	t0 := time.Now()
	units, err := scan(in.Root, in.Folders)
	if err != nil {
		return nil, err
	}
	stores := map[string]bool{}
	for _, u := range units {
		if u.place == nil && u.isStore && !u.team {
			stores[u.top] = true
		}
	}
	p := &Plan{Root: in.Root, CapBytes: in.CapBytes, KeepDays: keep, WalkTime: time.Since(t0), Entries: len(units)}
	protect := map[string]bool{}
	for _, n := range in.Protect {
		if n = topSegment(n); n != "" {
			protect[n] = true
		}
	}
	use := map[Kind]*Use{}
	cands := map[Kind][]Item{}
	var storeUnits []*unit
	for _, u := range units {
		kind := Other
		pl := u.place
		if pl != nil && pl.store && !stores[u.top] {
			pl = nil // a temp-looking name outside a store is not ours
		}
		if pl != nil && pl.dir { // the directory's own mtime is its use stamp
			if fi, err := os.Lstat(filepath.Join(u.base, filepath.FromSlash(u.rel))); err == nil && fi.ModTime().After(u.newest) {
				u.newest = fi.ModTime()
			}
		}
		isStore := u.place == nil && stores[u.top] && !protectedTop[u.top] && !strings.HasPrefix(u.top, ".")
		switch {
		case pl != nil:
			kind = pl.kind
		case isStore:
			kind = Stores
			storeUnits = append(storeUnits, u)
		}
		if use[kind] == nil {
			use[kind] = &Use{Kind: kind}
		}
		use[kind].Bytes += u.bytes
		use[kind].Count += u.count
		if pl != nil && pl.comesBack && now.Sub(u.newest) < Recent {
			p.InUse += u.bytes
		} else {
			p.Size += u.bytes
		}
		if pl == nil || u.bad {
			continue
		}
		it := Item{Kind: pl.kind, Base: u.base, Path: filepath.Join(u.base, filepath.FromSlash(u.rel)), Rel: u.rel, Bytes: u.freed, LastUsed: u.newest, Files: u.count, links: u.links}
		fi, lerr := os.Lstat(it.Path)
		if lerr != nil || fi.Mode()&os.ModeSymlink != 0 || fi.IsDir() != pl.dir {
			continue // a link is not something we made here
		}
		age := pl.age
		if pl.kind == Log && u.rel != logFile {
			age = time.Duration(keep) * 24 * time.Hour
		}
		if u.rel == logFile && u.base == in.Root {
			it.Bytes = expiredBytes(it.Path, now.Add(-time.Duration(keep)*24*time.Hour))
		} else if age < Recent {
			age = Recent
		}
		if now.Sub(it.LastUsed) < age {
			continue
		}
		cands[pl.kind] = append(cands[pl.kind], it)
	}
	// Other last in the report
	for _, k := range append(append([]Kind{}, Kinds...), Other) {
		if k == Orphans {
			continue
		}
		if u := use[k]; u != nil {
			p.Uses = append(p.Uses, *u)
		}
	}
	p.After = p.Size
	if !p.Over() {
		return p, nil
	}
	isOrphan := map[string]bool{}
	for _, o := range orphansOf(in) {
		isOrphan[o.Key] = true
	}
	for _, u := range storeUnits {
		if protect[u.top] || u.bad || now.Sub(u.newest) < Recent {
			continue
		}
		dir := filepath.Join(in.Root, u.top)
		if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
			continue
		}
		kind := Stores
		if isOrphan[u.top] {
			kind = Orphans
		}
		cands[kind] = append(cands[kind], Item{Kind: kind, Base: in.Root, Path: dir, Rel: u.top, Bytes: u.freed, LastUsed: usedAt(u), links: u.links})
	}
	// A shared file is freed only when every one of its names goes, so count the
	// names that could go at all.
	could := map[*inode]int{}
	for _, c := range cands {
		for _, it := range c {
			for f, k := range it.links {
				could[f] += k
			}
		}
	}
	completable := func(it Item) bool {
		for f := range it.links {
			if could[f] >= f.names {
				return true
			}
		}
		return false
	}
	gone := map[*inode]int{}
	projected := p.Size
plan:
	for _, k := range Kinds {
		c := cands[k]
		sort.Slice(c, func(i, j int) bool {
			if !c[i].LastUsed.Equal(c[j].LastUsed) {
				return c[i].LastUsed.Before(c[j].LastUsed)
			}
			return c[i].Rel < c[j].Rel
		})
		for _, it := range c {
			if it.Bytes <= 0 && !completable(it) {
				continue
			}
			it.own = it.Bytes
			it.Bytes += freeing(gone, it.links)
			p.Items = append(p.Items, it)
			p.Freed += it.Bytes
			if projected -= it.Bytes; projected <= in.CapBytes {
				break plan
			}
		}
	}
	// Drop what turned out to free nothing: the other names of its files were
	// never reached.
	kept := p.Items[:0]
	for _, it := range p.Items {
		useful := it.own > 0
		for f := range it.links {
			useful = useful || gone[f] >= f.names
		}
		if useful {
			kept = append(kept, it)
		}
	}
	p.Items = kept
	p.After = projected
	p.StillOver = projected > in.CapBytes
	return p, nil
}

func orphansOf(in Input) []Orphan {
	if in.Orphans == nil {
		return nil
	}
	return in.Orphans()
}

// usedAt is the freshest timestamp the store records: the last query
// (metrics/usage.ndjson), the last gather (graph/*.ndjson, manifest.json,
// source.json, modules.json). A store with none falls back to its newest mtime.
func usedAt(u *unit) time.Time {
	if !u.lastUsed.IsZero() {
		return u.lastUsed
	}
	return u.newest
}

// expiredBytes is how much of the log is older than cutoff (lines with no
// readable time count, as compressstats.Prune drops them too).
func expiredBytes(path string, cutoff time.Time) (n int64) {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var e struct {
			TS time.Time `json:"ts"`
		}
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.TS.Before(cutoff) {
			n += int64(len(sc.Bytes())) + 1
		}
	}
	if sc.Err() != nil {
		return 0
	}
	return n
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

// remove is THE delete primitive: base is the store root or one of the known
// folders, and the path must be strictly inside it, also after following any
// symlinked directory on the way.
func remove(base, path string) error {
	if err := guardRoot(base); err != nil {
		return err
	}
	if !filepath.IsAbs(base) || !within(base, path) {
		return fmt.Errorf("storecap: %s is outside %s", path, base)
	}
	rb, err := filepath.EvalSymlinks(base)
	if err != nil {
		return err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return err
	}
	if parent != rb && !within(rb, parent) {
		return fmt.Errorf("storecap: %s leads outside %s", path, base)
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
// store or tool, one per batch of small files.
func Apply(p *Plan, action string, now time.Time) (*Result, error) {
	if err := guardRoot(p.Root); err != nil {
		return nil, err
	}
	if now.IsZero() {
		now = time.Now()
	}
	res := &Result{}
	files, sizes := map[Kind]int{}, map[Kind]int64{}
	gone := map[*inode]int{} // what really went: a skipped item frees nothing
	for _, it := range p.Items {
		base := it.Base
		if base == "" {
			base = p.Root
		}
		if it.Kind == Log && it.Rel == logFile && base == p.Root {
			compressstats.Prune(base, p.KeepDays) // a rewrite without the old lines
		} else {
			// re-check right before deleting: a gather or a hook may have come in
			if m, err := latestMod(it.Path); err == nil && now.Sub(m) < Recent {
				res.Skipped = append(res.Skipped, it.Rel+": touched in the last 10 minutes")
				continue
			}
			if err := remove(base, it.Path); err != nil {
				if !errors.Is(err, fs.ErrNotExist) {
					res.Skipped = append(res.Skipped, it.Rel+": "+err.Error())
				}
				continue // gone already: another cleaner has it in its own log
			}
		}
		it.Bytes = it.own + freeing(gone, it.links)
		res.Deleted = append(res.Deleted, it)
		res.Freed += it.Bytes
		switch it.Kind {
		case Stores, Orphans, Tools:
			if it.Kind == Tools && base != p.Root && it.Files == 1 {
				files[it.Kind]++ // one cache file of many
				sizes[it.Kind] += it.Bytes
				continue
			}
			_ = audit.Append(p.Root, audit.Line{Actor: "cli", Action: action + " " + string(it.Kind), Target: it.Rel})
		default:
			files[it.Kind]++
			sizes[it.Kind] += it.Bytes
		}
	}
	for _, k := range Kinds {
		if files[k] == 0 {
			continue
		}
		target := fmt.Sprintf("%d files, %d bytes", files[k], sizes[k])
		if k == Outputs {
			target = "artifacts (" + target + ")"
		}
		_ = audit.Append(p.Root, audit.Line{Actor: "cli", Action: action + " " + string(k), Target: target})
	}
	return res, nil
}

// isWriteLock: p is a store's write lock, which says nothing about use.
func isWriteLock(p string) bool {
	return filepath.Base(p) == store.LockFileName && filepath.Base(filepath.Dir(p)) == "index"
}

// lockDir: a folder whose time changes when the write lock is first made.
func lockDir(p string) bool {
	name, up := filepath.Base(p), filepath.Base(filepath.Dir(p))
	return name == "graph" || name == "index" && up == "graph"
}

// latestMod is the newest mtime anywhere under dir (best effort).
func latestMod(dir string) (time.Time, error) {
	var m time.Time
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() && lockDir(p) || isWriteLock(p) {
			return nil // their files are still walked
		}
		if fi, e := d.Info(); e == nil && fi.ModTime().After(m) {
			m = fi.ModTime()
		}
		return nil
	})
	return m, err
}

// ---- lock + marker (the automatic path) ----

// Lock takes the cleaner's lock in root. ok=false means another prune is
// running, or the lock file cannot be made.
func Lock(root string) (release func(), ok bool) {
	release, err := filelock.Acquire(filepath.Join(root, LockName), 0, 0, nil)
	return release, err == nil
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
