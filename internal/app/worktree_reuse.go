package app

// B0: a linked worktree's store starts from a SOURCE store of the same
// repository instead of a cold gather (openspec/changes/2026-11-29-worktree-
// aware-store, decision B0). Everything git can prove is decided here; the
// byte moving lives in store.SeedFrom.
//
// A module (or the root residual) is reusable from a source when ALL hold:
//   - the source record is complete, was written from a clean checkout of
//     those paths (Clean), by this binary version (Tool), under the same
//     boundary rules (RulesSig), the same ignore rules and repo/machine packs
//     (InputsSig) and the same gathered dirs and excludes (ScopeSig);
//   - git diff <source HEAD> HEAD over the module's paths is empty;
//   - the worktree's paths have no uncommitted or untracked change now.
// Equal HEADs hardlink; otherwise the files are copied and only the
// git-history lane re-runs (co-change edges depend on history, not the tree).
// Candidates: the main checkout's store, then every other worktree store of
// the same repo whose recorded checkout still exists, most recent first.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/extract/manifests"
	"github.com/muthuishere/ctx-optimize/internal/freshness"
	"github.com/muthuishere/ctx-optimize/internal/gitwt"
	"github.com/muthuishere/ctx-optimize/internal/store"
	"github.com/muthuishere/ctx-optimize/internal/version"
)

// gatherCtx is what gatherInto needs to know about the task it runs, beyond
// the paths. nil means "no reuse, not a residual" (a plain gather).
type gatherCtx struct {
	storeRoot string
	storeKey  string
	residual  bool // root-minus-modules task: bypasses the shrink guard ONLY
	view      *checkoutView
}

func toolSig() string { return version.Version + " " + version.Commit }

// scopeSignature hashes the gathered dirs and the excluded dirs relative to
// base, so it is the same in every checkout of a tree.
func scopeSignature(base string, dirs, excludes []string) string {
	rel := func(in []string) []string {
		var out []string
		for _, d := range in {
			r, err := filepath.Rel(base, d)
			if err != nil {
				r = d
			}
			out = append(out, filepath.ToSlash(r))
		}
		sort.Strings(out)
		return out
	}
	h := sha256.New()
	fmt.Fprintf(h, "dirs\x00%s\x00excludes\x00%s", strings.Join(rel(dirs), "\x00"), strings.Join(rel(excludes), "\x00"))
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// ---- one checkout, asked about git once per run ----

type diffResult struct {
	once  sync.Once
	paths []string
	err   error
}

// checkoutView caches what git says about ONE checkout for the length of a
// verb: its top and common dir, the status of the whole tree, the global
// ignore inputs, and one diff per distinct source HEAD. The prototype shelled
// out per module (5.6 s on kubernetes); this is one status and one diff.
type checkoutView struct {
	dir string

	infoOnce  sync.Once
	top       string
	common    string
	infoErr   error
	statOnce  sync.Once
	dirty     []string
	dirtyErr  error
	sparseOnc sync.Once
	sparse    bool
	machOnce  sync.Once
	machSig   string
	ignOnce   sync.Once
	ignSig    string

	mu    sync.Mutex
	diffs map[string]*diffResult
}

func newCheckoutView(dir string) *checkoutView {
	return &checkoutView{dir: dir, diffs: map[string]*diffResult{}}
}

func runGit(dir string, args ...string) ([]byte, error) {
	return exec.Command("git", append([]string{"-C", dir, "--no-optional-locks"}, args...)...).Output()
}

func (v *checkoutView) info() (top, common string, err error) {
	v.infoOnce.Do(func() {
		out, e := runGit(v.dir, "rev-parse", "--show-toplevel", "--git-common-dir")
		if e != nil {
			v.infoErr = e
			return
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if len(lines) < 2 {
			v.infoErr = fmt.Errorf("git rev-parse: unexpected output")
			return
		}
		v.top = realPath(strings.TrimSpace(lines[0]))
		c := strings.TrimSpace(lines[1])
		if !filepath.IsAbs(c) {
			c = filepath.Join(v.dir, c)
		}
		v.common = realPath(c)
	})
	return v.top, v.common, v.infoErr
}

// statusPaths lists the paths git reports as changed or untracked, relative
// to the top, slash form; an untracked directory ends in "/".
func (v *checkoutView) statusPaths() ([]string, error) {
	v.statOnce.Do(func() {
		if _, _, err := v.info(); err != nil {
			v.dirtyErr = err
			return
		}
		// Only the part of the tree this verb gathers: a module-scope gather in a
		// huge repo must not pay for a status of all of it (linux: ~1 s of CPU).
		// Porcelain paths are root-relative whatever directory it runs from.
		out, err := runGit(v.dir, "status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=normal", "--", ".")
		if err != nil {
			v.dirtyErr = err
			return
		}
		for _, e := range strings.Split(string(out), "\x00") {
			if len(e) > 3 {
				v.dirty = append(v.dirty, filepath.ToSlash(e[3:]))
			}
		}
	})
	return v.dirty, v.dirtyErr
}

func (v *checkoutView) isSparse() bool {
	v.sparseOnc.Do(func() {
		top, _, err := v.info()
		if err != nil {
			v.sparse = true
			return
		}
		out, _ := runGit(top, "config", "--type=bool", "--get", "core.sparseCheckout")
		v.sparse = strings.TrimSpace(string(out)) == "true"
	})
	return v.sparse
}

// taskScope is a task's paths relative to the checkout top.
type taskScope struct{ dirs, excl []string }

func (v *checkoutView) scopeOf(dirs, excludes []string) (taskScope, error) {
	top, _, err := v.info()
	if err != nil {
		return taskScope{}, err
	}
	rel := func(in []string) []string {
		var out []string
		for _, d := range in {
			r, e := filepath.Rel(top, realPath(d))
			if e != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
				r = "."
			}
			out = append(out, filepath.ToSlash(r))
		}
		return out
	}
	return taskScope{dirs: rel(dirs), excl: rel(excludes)}, nil
}

func within(p, d string) bool { return d == "." || p == d || strings.HasPrefix(p, d+"/") }

// touches reports whether any path (slash form, "/"-suffixed when an
// untracked directory) falls inside the task's dirs and outside its excludes.
func (sc taskScope) touches(paths []string) bool {
	for _, p := range paths {
		isDir := strings.HasSuffix(p, "/")
		pp := strings.TrimSuffix(p, "/")
		in := false
		for _, d := range sc.dirs {
			if within(pp, d) || (isDir && within(d, pp)) {
				in = true
				break
			}
		}
		if !in {
			continue
		}
		excluded := false
		for _, e := range sc.excl {
			if within(pp, e) {
				excluded = true
				break
			}
		}
		if !excluded {
			return true
		}
	}
	return false
}

// clean reports whether the task's paths have no uncommitted or untracked
// change. Any doubt (not a repo, git failed, sparse checkout) is "not clean".
func (v *checkoutView) clean(sc taskScope) bool {
	if v.isSparse() {
		return false
	}
	paths, err := v.statusPaths()
	if err != nil {
		return false
	}
	return !sc.touches(paths)
}

// changedSince lists the paths that differ between head and HEAD.
func (v *checkoutView) changedSince(head string) ([]string, error) {
	v.mu.Lock()
	d := v.diffs[head]
	if d == nil {
		d = &diffResult{}
		v.diffs[head] = d
	}
	v.mu.Unlock()
	d.once.Do(func() {
		top, _, err := v.info()
		if err != nil {
			d.err = err
			return
		}
		out, err := runGit(top, "diff", "--name-only", "--no-renames", "-z", head, "HEAD", "--")
		if err != nil {
			d.err = err
			return
		}
		for _, e := range strings.Split(string(out), "\x00") {
			if e != "" {
				d.paths = append(d.paths, filepath.ToSlash(e))
			}
		}
	})
	return d.paths, d.err
}

// ---- what the extraction reads from outside the gathered paths ----

func hashFileInto(h io.Writer, label, path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(h, "%s\x00absent\x00", label)
		return
	}
	fmt.Fprintf(h, "%s\x00%d\x00", label, len(b))
	h.Write(b)
}

// repoPackFile reports whether a file under .ctxoptimize/ can change what the
// extraction emits. config.json, the usage card, the verify baseline and the
// inert samples cannot.
func repoPackFile(rel string) bool {
	switch rel {
	case "config.json", "instructions.md", "boundaries-baseline.json", "remote.example.md":
		return false
	}
	return !strings.HasSuffix(rel, ".sample")
}

func hashRepoPacks(h io.Writer, dir string) {
	root := filepath.Join(dir, ".ctxoptimize")
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == "node_modules" {
				return fs.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if repoPackFile(rel) {
			hashFileInto(h, ".ctxoptimize/"+rel, p)
		}
		return nil
	})
}

func statTree(h io.Writer, dir string) {
	fmt.Fprintf(h, "dir\x00%s\x00", filepath.Base(dir))
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if fi, e := d.Info(); e == nil {
			rel, _ := filepath.Rel(dir, p)
			fmt.Fprintf(h, "%s\x00%d\x00%d\x00", filepath.ToSlash(rel), fi.Size(), fi.ModTime().UnixNano())
		}
		return nil
	})
}

// machineSig fingerprints the machine-wide rule, service, route, manifest and
// grammar packs by name, size and mtime.
func (v *checkoutView) machineSig() string {
	v.machOnce.Do(func() {
		h := sha256.New()
		var dirs []string
		if root, err := store.Root(""); err == nil {
			dirs = append(dirs, filepath.Join(root, "routes"))
		}
		if d, err := manifests.MachineManifestsDir(); err == nil {
			dirs = append(dirs, d)
		}
		if d, err := store.GrammarsDir(); err == nil {
			dirs = append(dirs, d)
		}
		home, _ := os.UserHomeDir()
		for _, e := range []struct{ env, def string }{{"CTX_OPTIMIZE_BOUNDARIES", "boundaries"}, {"CTX_OPTIMIZE_SERVICES", "services"}} {
			if d := os.Getenv(e.env); d != "" {
				dirs = append(dirs, d)
			} else if home != "" {
				dirs = append(dirs, filepath.Join(home, "ctxoptimize", e.def))
			}
		}
		sort.Strings(dirs)
		for _, d := range dirs {
			statTree(h, d)
		}
		v.machSig = hex.EncodeToString(h.Sum(nil))[:16]
	})
	return v.machSig
}

func (v *checkoutView) ignoreSig() string {
	v.ignOnce.Do(func() {
		top, common, err := v.info()
		if err != nil {
			return
		}
		h := sha256.New()
		hashFileInto(h, "root.gitignore", filepath.Join(top, ".gitignore"))
		hashFileInto(h, "info.exclude", filepath.Join(common, "info", "exclude"))
		global := ""
		if out, e := runGit(top, "config", "--path", "core.excludesFile"); e == nil {
			global = strings.TrimSpace(string(out))
		}
		if global == "" {
			if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
				global = filepath.Join(x, "git", "ignore")
			} else if home, e := os.UserHomeDir(); e == nil {
				global = filepath.Join(home, ".config", "git", "ignore")
			}
		}
		hashFileInto(h, "global.excludes", global)
		v.ignSig = hex.EncodeToString(h.Sum(nil))[:16]
	})
	return v.ignSig
}

// inputsSig is Source.InputsSig for a task at base.
func (v *checkoutView) inputsSig(base string) string {
	ig := v.ignoreSig()
	if ig == "" {
		return ""
	}
	h := sha256.New()
	fmt.Fprintf(h, "ignore\x00%s\x00machine\x00%s\x00", ig, v.machineSig())
	seen := map[string]bool{}
	top, _, _ := v.info()
	for _, d := range []string{base, v.dir, top} {
		if d == "" || seen[realPath(d)] {
			continue
		}
		seen[realPath(d)] = true
		hashRepoPacks(h, d)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// ---- candidates and the decision ----

type reuseCand struct {
	st  *store.Store
	key string
	src freshness.Source
}

// sameRepoCheckout reports whether dir is a checkout (main or linked) of the
// repository whose shared git dir is common, and not top itself.
func sameRepoCheckout(dir, common, top string) bool {
	if dir == "" || samePathOrWithin(dir, top) && samePathOrWithin(top, dir) {
		return false
	}
	fi, err := os.Lstat(filepath.Join(dir, ".git"))
	if err != nil {
		return false
	}
	if fi.IsDir() {
		return realPath(filepath.Join(dir, ".git")) == common
	}
	in := gitwt.Find(dir)
	return in.Linked && realPath(in.CommonDir) == common
}

// reuseKeys splits a worktree store key into the repo's root key and the
// module part: "mono--wt-feat/svc/api" with suffix "--wt-feat" gives
// ("mono", "/svc/api"). ok is false when the key is not this worktree's.
func reuseKeys(key string, in gitwt.Info) (baseKey, rest string, ok bool) {
	seg0, rest := key, ""
	if i := strings.Index(key, "/"); i >= 0 {
		seg0, rest = key[:i], key[i:]
	}
	sfx := wtSuffix(in)
	if !strings.HasSuffix(seg0, sfx) {
		return "", "", false
	}
	return strings.TrimSuffix(seg0, sfx), rest, true
}

func (g *gatherCtx) candidates(in gitwt.Info, top, common, relBase string) []reuseCand {
	baseKey, rest, ok := reuseKeys(g.storeKey, in)
	if !ok || baseKey == "" {
		return nil
	}
	seg0 := baseKey + wtSuffix(in)
	keys := []string{baseKey + rest}
	var others []string
	if ents, err := os.ReadDir(g.storeRoot); err == nil {
		for _, e := range ents {
			n := e.Name()
			if e.IsDir() && n != seg0 && strings.HasPrefix(n, baseKey+wtSeparator) {
				others = append(others, n+rest)
			}
		}
	}
	var out []reuseCand
	collect := func(key string) []reuseCand {
		st := store.Handle(g.storeRoot, key)
		if !st.HasGraph() {
			return nil
		}
		srcs, err := st.Sources()
		if err != nil {
			return nil
		}
		var found []reuseCand
		for _, s := range srcs {
			checkout := s.Path
			if relBase != "." {
				p := filepath.ToSlash(s.Path)
				if !strings.HasSuffix(p, "/"+relBase) {
					continue
				}
				checkout = filepath.FromSlash(strings.TrimSuffix(p, "/"+relBase))
			}
			if !sameRepoCheckout(checkout, common, top) {
				continue
			}
			found = append(found, reuseCand{st: st, key: key, src: s})
		}
		return found
	}
	for _, k := range keys {
		out = append(out, collect(k)...)
	}
	var rest2 []reuseCand
	for _, k := range others {
		rest2 = append(rest2, collect(k)...)
	}
	sort.SliceStable(rest2, func(i, j int) bool {
		if rest2[i].src.AddedUnix != rest2[j].src.AddedUnix {
			return rest2[i].src.AddedUnix > rest2[j].src.AddedUnix
		}
		return rest2[i].key < rest2[j].key
	})
	return append(out, rest2...)
}

// HasReuseSource reports whether a linked worktree at dir has a sibling store
// it could be seeded from, so up can prefer local reuse over a remote pull.
func hasReuseSource(storeRoot, key, dir string) bool {
	in := gitwt.Find(dir)
	if !in.Linked {
		return false
	}
	baseKey, rest, ok := reuseKeys(key, in)
	if !ok {
		return false
	}
	if store.Handle(storeRoot, baseKey+rest).HasGraph() {
		return true
	}
	ents, err := os.ReadDir(storeRoot)
	if err != nil {
		return false
	}
	for _, e := range ents {
		if e.IsDir() && e.Name() != baseKey+wtSuffix(in) && strings.HasPrefix(e.Name(), baseKey+wtSeparator) &&
			store.Handle(storeRoot, e.Name()+rest).HasGraph() {
			return true
		}
	}
	return false
}

// siblings lists the stores of this repository's other checkouts, when absBase
// is in a linked worktree.
func (g *gatherCtx) siblings(absBase string) []reuseCand {
	in := gitwt.Find(absBase)
	if !in.Linked {
		return nil
	}
	top, common, err := g.view.info()
	if err != nil {
		return nil
	}
	relBase, err := filepath.Rel(top, realPath(absBase))
	if err != nil {
		return nil
	}
	return g.candidates(in, top, common, filepath.ToSlash(relBase))
}

// siblingFiles names a file of the index directory in each of those stores, for
// a store that does not have it yet. Unlike tryReuse this asks nothing about
// their trees: the reader matches entries by content.
func (g *gatherCtx) siblingFiles(s *store.Store, absBase, name string) []string {
	if g == nil || g.view == nil || g.storeRoot == "" {
		return nil
	}
	if _, err := os.Stat(s.IndexFile(name)); err == nil {
		return nil
	}
	var out []string
	for _, c := range g.siblings(absBase) {
		out = append(out, c.st.IndexFile(name))
	}
	return out
}

// tryReuse seeds s from the best source store and records this checkout.
// It returns true when s now holds a reused graph and a source record.
func (g *gatherCtx) tryReuse(s *store.Store, absBase string, dirs, excludes []string, curHead string, curHeadUnix int64, curSig, scopeSig string, adaptersSkipped bool, out io.Writer) bool {
	if g == nil || g.view == nil || g.storeRoot == "" || s.HasGraph() || curHead == "" {
		return false
	}
	cands := g.siblings(absBase)
	if len(cands) == 0 {
		return false
	}
	sc, err := g.view.scopeOf(dirs, excludes)
	if err != nil || !g.view.clean(sc) {
		return false
	}
	rules := boundaryRulesSig(absBase)
	inputs := g.view.inputsSig(absBase)
	if rules == "" || inputs == "" {
		return false
	}
	trace := os.Getenv("CTX_OPTIMIZE_REUSE_TRACE") != ""
	for _, c := range cands {
		why := ""
		switch {
		case len(c.src.Partial) > 0:
			why = "source gather partial"
		case !c.src.Clean:
			why = "source was not recorded clean"
		case c.src.Head == "":
			why = "source has no HEAD"
		case c.src.HistoryStale:
			why = "source history not refreshed"
		case c.src.Tool != toolSig():
			why = "written by another build"
		case c.src.RulesSig != rules:
			why = "boundary rules differ"
		case c.src.InputsSig != inputs:
			why = "ignore rules or packs differ"
		case c.src.ScopeSig != scopeSig:
			why = "module scope differs"
		case c.src.AdaptersSkipped != adaptersSkipped:
			why = "adapter scripts ran in one gather and not the other"
		}
		if why == "" && c.src.Head != curHead {
			changed, derr := g.view.changedSince(c.src.Head)
			if derr != nil {
				why = "source HEAD unknown to git"
			} else if sc.touches(changed) {
				why = "tree differs from the source's"
			}
		}
		if why != "" {
			if trace {
				fmt.Fprintf(out, "reuse: not from %s: %s\n", c.st.Dir, why)
			}
			continue
		}
		link := c.src.Head == curHead
		// Only TRIED: we hold s's lock, and waiting for a second one could
		// leave two updates waiting for each other (internal/store/lock.go).
		mode := ""
		ran, serr := c.st.TryLocked(func(src *store.Store) (err error) {
			if now, ok := recordedSource(src, c.src.Path); !ok || !reflect.DeepEqual(now, c.src) {
				return errors.New("the source was updated meanwhile")
			}
			mode, err = s.SeedFrom(src, link)
			return err
		})
		if !ran {
			serr = errors.New("the source is being updated")
		}
		if serr != nil {
			if trace {
				fmt.Fprintf(out, "reuse: seed from %s failed: %v\n", c.st.Dir, serr)
			}
			continue
		}
		rec := freshness.Source{
			Path: absBase, Head: curHead, HeadUnix: curHeadUnix, AddedUnix: time.Now().Unix(),
			TreeSig: curSig, RulesSig: rules, InputsSig: inputs, ScopeSig: scopeSig,
			Tool: toolSig(), Clean: true, AdaptersSkipped: adaptersSkipped,
		}
		if !link {
			// The tree is right, the co-change edges are the source HEAD's: do
			// not claim a HEAD, and let the next step re-run the history lane.
			rec.Head, rec.HeadUnix, rec.HistoryStale = "", 0, true
		}
		if rerr := s.RecordSource(rec); rerr != nil {
			return false
		}
		fmt.Fprintf(out, "reused (%s) from %s\n", mode, c.st.Dir)
		return true
	}
	return false
}
