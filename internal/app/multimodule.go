// Multi-module support: scope resolution (the git-style upward walk), the
// scan verb, fan-out add, and navigator-routed federation. Design:
// openspec/changes/2026-07-13-multi-module-init/. Single-module repos never
// enter these paths — their behavior (and output bytes) are unchanged.
package app

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/boundaries"
	"github.com/muthuishere/ctx-optimize/internal/extract/code"
	"github.com/muthuishere/ctx-optimize/internal/extract/deplink"
	"github.com/muthuishere/ctx-optimize/internal/extract/githistory"
	"github.com/muthuishere/ctx-optimize/internal/extract/ignore"
	"github.com/muthuishere/ctx-optimize/internal/extract/manifests"
	"github.com/muthuishere/ctx-optimize/internal/extract/markdown"
	"github.com/muthuishere/ctx-optimize/internal/freshness"
	"github.com/muthuishere/ctx-optimize/internal/gitwt"
	"github.com/muthuishere/ctx-optimize/internal/navigator"
	"github.com/muthuishere/ctx-optimize/internal/project"
	"github.com/muthuishere/ctx-optimize/internal/scan"
	"github.com/muthuishere/ctx-optimize/internal/schema"
	"github.com/muthuishere/ctx-optimize/internal/sources"
	"github.com/muthuishere/ctx-optimize/internal/store"
	"github.com/muthuishere/ctx-optimize/internal/wiki"
)

// progressOut receives live progress ticks (stderr by default). Stdout is
// reserved for the deterministic, ordered result output, so piping stdout
// to a file stays clean and every stdout assertion is unaffected. Tests
// swap this to capture ticks.
var progressOut io.Writer = os.Stderr

type scopeKind int

const (
	scopeSingle scopeKind = iota // today's world: one dir, one store
	scopeModule                  // inside a declared module of a root
	scopeRoot                    // at a multi-module root (or its residual tree)
)

// scope is where a question was asked, resolved against the nearest config.
type scope struct {
	kind       scopeKind
	dir        string       // where the question was asked (abs)
	rootDir    string       // multi-module root dir (abs; == config dir for single)
	rootKey    string       // root store key
	storeKey   string       // module (or single) store key; == rootKey at root
	moduleName string       // navigator label when kind == scopeModule
	modulePath string       // federation namespace prefix: module rel-path (single) or "" (multi) when kind == scopeModule
	mod        *scan.Module // the resolved module when kind == scopeModule (carries Dirs/KeySeg/NSPrefix)
	cfg        *project.Config
	modules    []scan.Module // expanded, concrete (root configs only)
	request    string        // on a team server: which request this is (teamserve.go)
}

// syncPrefix is the remote-layout prefix for a module scope: the store-key
// segment under the root (mirrors the on-disk store dir). Single-path modules
// keep their rel path; multi-path modules use the module name.
func (sc *scope) syncPrefix() string {
	if sc.mod != nil {
		return sc.mod.KeySeg()
	}
	return sc.modulePath
}

// resolveScope walks up from --path (default cwd) to the nearest
// .ctxoptimize/config.json — how git finds .git. No config anywhere → single
// scope keyed by basename (compat with pre-config stores).
func resolveScope(f *flags) (*scope, error) {
	sc, err := findScope(f)
	if err == nil {
		sc.request = f.strs[requestFlag]
	}
	return sc, err
}

func findScope(f *flags) (*scope, error) {
	start, err := resolvePath(f)
	if err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(start)
	if err != nil {
		return nil, err
	}
	dir := abs
	for {
		cfgPath := filepath.Join(dir, filepath.FromSlash(project.FileName))
		if _, err := os.Stat(cfgPath); err == nil {
			cfg, err := project.Load(dir)
			if err != nil {
				return nil, err
			}
			return classifyScope(abs, dir, cfg)
		}
		if scopeBoundary(dir) {
			break // a linked worktree is its own checkout: never inherit a config from above it
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	// No config found: today's behavior — the asked dir is its own module.
	key, err := identityKey(abs, "")
	if err != nil {
		return nil, err
	}
	if in := gitwt.Find(abs); in.Linked && abs != filepath.Clean(in.Top) {
		// A subdirectory of a config-less worktree keeps a store of its own, as
		// a subdirectory of a plain repo does: named by it, under the worktree key.
		key += "--" + store.SanitizeKey(filepath.Base(abs))
	}
	return &scope{kind: scopeSingle, dir: abs, rootDir: abs, rootKey: key, storeKey: key}, nil
}

func classifyScope(asked, cfgDir string, cfg *project.Config) (*scope, error) {
	// Opt-in child config: the module declares itself; its root key rides in.
	if cfg.ModuleOf != "" {
		rootDir, rel := findRootAbove(cfgDir)
		if rootDir == "" {
			// Standalone use (cloned alone): behave like a single module.
			key, err := identityKey(cfgDir, cfg.Name)
			if err != nil {
				return nil, err
			}
			return &scope{kind: scopeSingle, dir: asked, rootDir: cfgDir, rootKey: key, storeKey: key, cfg: cfg}, nil
		}
		rootKey := moduleOfKey(rootDir, cfg.ModuleOf)
		return &scope{
			kind: scopeModule, dir: asked, rootDir: rootDir, rootKey: rootKey,
			storeKey:   store.SanitizeKeyPath(rootKey + "/" + rel),
			moduleName: moduleLabel(cfg.Name, rel), modulePath: rel, cfg: cfg,
		}, nil
	}
	rootKey, err := identityKey(cfgDir, cfg.Name)
	if err != nil {
		return nil, err
	}
	if len(cfg.Modules) == 0 {
		return &scope{kind: scopeSingle, dir: asked, rootDir: cfgDir, rootKey: rootKey, storeKey: rootKey, cfg: cfg}, nil
	}
	mods, err := scan.Expand(cfgDir, cfg.Modules)
	if err != nil {
		return nil, err
	}
	sc := &scope{dir: asked, rootDir: cfgDir, rootKey: rootKey, cfg: cfg, modules: mods}
	rel, err := filepath.Rel(cfgDir, asked)
	if err != nil {
		return nil, err
	}
	rel = filepath.ToSlash(rel)
	if rel != "." && !strings.HasPrefix(rel, "..") {
		// Longest-prefix match: nested modules resolve to the innermost.
		// A multi-path module matches if the cwd is under ANY of its dirs.
		var best *scan.Module
		var bestLen int
		for i := range mods {
			for _, p := range mods[i].Dirs() {
				if rel == p || strings.HasPrefix(rel, p+"/") {
					if best == nil || len(p) > bestLen {
						best = &mods[i]
						bestLen = len(p)
					}
				}
			}
		}
		if best != nil {
			sc.kind = scopeModule
			sc.mod = best
			sc.storeKey = store.SanitizeKeyPath(rootKey + "/" + best.KeySeg())
			sc.moduleName = moduleLabel(best.Name, best.KeySeg())
			sc.modulePath = best.NSPrefix()
			return sc, nil
		}
	}
	sc.kind = scopeRoot
	sc.storeKey = rootKey
	return sc, nil
}

// findRootAbove looks upward from a module dir for the enclosing root config
// (one with modules[]); returns its dir and the module's rel path.
func findRootAbove(moduleDir string) (rootDir, rel string) {
	dir := filepath.Dir(moduleDir)
	for {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(project.FileName))); err == nil {
			if cfg, err := project.Load(dir); err == nil && len(cfg.Modules) > 0 {
				if r, err := filepath.Rel(dir, moduleDir); err == nil {
					return dir, filepath.ToSlash(r)
				}
			}
		}
		if scopeBoundary(dir) {
			return "", ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", ""
		}
		dir = parent
	}
}

func moduleLabel(name, path string) string {
	if name != "" {
		return name
	}
	return scan.DefaultName(path)
}

// ---- scan verb ----

// cmdScan is the READ-ONLY generator preview: finds ALL module roots within
// the depth bound and prints the tree plus the exact config.json that
// `init --scan` would write. Changes nothing.
func cmdScan(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	path, err := resolvePath(f)
	if err != nil {
		return err
	}
	cfg, err := project.Load(path)
	if err != nil {
		return err
	}
	opts := scan.Options{}
	if cfg.Scan != nil {
		opts = *cfg.Scan
	}
	if v, ok := f.strs["depth"]; ok {
		d, err := strconv.Atoi(v)
		if err != nil || d < 1 {
			return fmt.Errorf("bad --depth %q", v)
		}
		opts.Depth = d
	}
	res, err := scan.Scan(path, opts)
	if err != nil {
		return err
	}
	if f.bools["json"] {
		return emit(stdout, res)
	}
	if len(res.Modules) == 0 {
		fmt.Fprintf(stdout, "no modules found (depth %d) — single-module repo; plain `ctx-optimize init` is all you need\n", res.Depth)
		return nil
	}
	fmt.Fprintf(stdout, "%d modules found (depth %d):\n", len(res.Modules), res.Depth)
	for _, m := range res.Modules {
		fmt.Fprintf(stdout, "  %-50s (%s)\n", m.Path, m.Marker)
	}
	if res.Clipped {
		fmt.Fprintf(stdout, "note: markers exist just past the depth bound — rerun with --depth %d or more\n", res.Depth+2)
	}
	name, err := defaultName(path)
	if err != nil {
		return err
	}
	if cfg.Name != "" {
		name = cfg.Name
	}
	proposed := &project.Config{Name: name, Modules: stripMarkers(res.Modules)}
	data, _ := jsonIndent(proposed)
	fmt.Fprintf(stdout, "\nproposed %s:\n%s", project.FileName, data)
	fmt.Fprintf(stdout, "\nwrite it with: ctx-optimize init --scan --yes\n")
	return nil
}

func stripMarkers(in []scan.Module) []scan.Module {
	out := make([]scan.Module, len(in))
	for i, m := range in {
		out[i] = scan.Module{Path: m.Path}
	}
	return out
}

func jsonIndent(v any) (string, error) {
	var buf bytes.Buffer
	if err := emit(&buf, v); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// ---- init --scan ----

// initScan runs the generator and writes the FULL found list into the root
// config — Rails-generator style: generated once, owned by the user after.
func initScan(f *flags, path string, stdout io.Writer) error {
	cfg, err := project.Load(path)
	if err != nil {
		return err
	}
	opts := scan.Options{}
	if cfg.Scan != nil {
		opts = *cfg.Scan
	}
	if v, ok := f.strs["depth"]; ok {
		d, err := strconv.Atoi(v)
		if err != nil || d < 1 {
			return fmt.Errorf("bad --depth %q", v)
		}
		opts.Depth = d
	}
	var mods []scan.Module
	if globs := f.strs["modules"]; globs != "" {
		for _, g := range strings.Split(globs, ",") {
			if g = strings.TrimSpace(g); g != "" {
				mods = append(mods, scan.Module{Path: g})
			}
		}
	} else {
		res, err := scan.Scan(path, opts)
		if err != nil {
			return err
		}
		mods = stripMarkers(res.Modules)
		if len(mods) == 0 {
			fmt.Fprintln(stdout, "no modules found — falling back to single-module init")
			return nil
		}
		fmt.Fprintf(stdout, "%d modules found (depth %d):\n", len(mods), res.Depth)
		for _, m := range res.Modules {
			fmt.Fprintf(stdout, "  %-50s (%s)\n", m.Path, m.Marker)
		}
		if res.Clipped {
			fmt.Fprintf(stdout, "note: markers exist just past the depth bound — rerun with --depth %d or more\n", res.Depth+2)
		}
	}
	if !f.bools["yes"] {
		fmt.Fprint(stdout, "write these to "+project.FileName+" modules[]? [y/N] ")
		sc := bufio.NewScanner(os.Stdin)
		if !sc.Scan() || !strings.HasPrefix(strings.ToLower(strings.TrimSpace(sc.Text())), "y") {
			return fmt.Errorf("aborted — nothing written (use --yes to skip the prompt)")
		}
	}
	cfg.Modules = mods
	if cfg.Name == "" {
		if cfg.Name, err = defaultName(path); err != nil {
			return err
		}
	}
	if err := project.Save(path, cfg); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s written: %d modules — the list is yours now (edit, add, prune)\n", project.FileName, len(cfg.Modules))
	return nil
}

// adoptIfDeclaredModule handles plain `init` inside a dir some ancestor root
// already declares as a module: write the minimal child config (module_of)
// and open the MIRRORED store — never a shadow store keyed by basename.
func adoptIfDeclaredModule(f *flags, path string, stdout io.Writer) (bool, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(filepath.Join(abs, filepath.FromSlash(project.FileName))); err == nil {
		return false, nil // has its own config — normal init
	}
	rootDir, rel := findRootAbove(abs)
	if rootDir == "" || rel == "" {
		return false, nil
	}
	rootCfg, err := project.Load(rootDir)
	if err != nil {
		return false, err
	}
	mods, err := scan.Expand(rootDir, rootCfg.Modules)
	if err != nil {
		return false, err
	}
	var decl *scan.Module
	for i := range mods {
		if rel == mods[i].Path {
			decl = &mods[i]
			break
		}
	}
	if decl == nil {
		return false, nil // inside the root's residual tree — normal init
	}
	rootKey := store.SanitizeKey(rootCfg.Name)
	if rootKey == "" {
		if rootKey, err = defaultName(rootDir); err != nil {
			return false, err
		}
	}
	// module_of is committed: it names the REPO (rootKey); the store key below
	// additionally carries the worktree suffix when the root is a linked worktree.
	if err := project.Save(abs, &project.Config{
		Name: moduleLabel(decl.Name, decl.Path), ModuleOf: rootKey,
	}); err != nil {
		return false, err
	}
	storeRoot, err := store.Root(f.strs["store"])
	if err != nil {
		return false, err
	}
	s, err := store.Open(storeRoot, store.SanitizeKeyPath(moduleOfKey(rootDir, rootKey)+"/"+decl.Path))
	if err != nil {
		return false, err
	}
	if _, err := s.UpdateManifest(); err != nil {
		return false, err
	}
	fmt.Fprintf(stdout, "adopted as module %q of root %q — store: %s\n%s written (module_of) — commit it\n",
		decl.Path, rootKey, s.Dir, project.FileName)
	return true, nil
}

// ---- fan-out add ----

type gatherTask struct {
	base     string   // abs rel-path root for node IDs (rootDir for multi-path; == dirs[0] for single/residual)
	dirs     []string // abs dirs to gather (one for single-path & residual; several for a multi-path module)
	storeKey string   // store key
	label    string   // print label ("services/api" or "." for the root residual)
	excludes []string // abs subtree roots NOT to walk (child module dirs)
	residual bool     // root-tree-minus-modules task: its scope follows the module list, so the count-shrink guard is meaningless for it (ADR 2026-07-19-config-reconciliation)
}

// planTasks expands a root config into one task per module (recursing into
// child configs that declare their own modules — multi-level) plus the
// residual task for the root tree minus module subtrees. Declared modules
// may NEST (beam: a maven module under another's src/main/resources) — every
// task excludes the other declared dirs inside its own tree, so no file is
// ever extracted twice.
// progressHeartbeat is how long a task must run before the heartbeat mentions
// it. Long enough that a normal repo never prints one (every task finishes
// first), short enough that a big residual is never silent for long.
const progressHeartbeat = 15 * time.Second

func planTasks(rootDir, rootKey string, mods []scan.Module, seen map[string]bool) ([]gatherTask, error) {
	var tasks []gatherTask
	var allDirs []string
	for _, m := range mods {
		key := store.SanitizeKeyPath(rootKey + "/" + m.KeySeg())
		// Multi-path module: gather ALL its scattered dirs into ONE store,
		// IDs recorded relative to rootDir (base), so test→source calls
		// resolve in a single pass. No nested-root recursion for these.
		if m.Multi() {
			var dirs []string
			for _, p := range m.Dirs() {
				abs := filepath.Join(rootDir, filepath.FromSlash(p))
				if seen[abs] {
					continue
				}
				seen[abs] = true
				allDirs = append(allDirs, abs)
				dirs = append(dirs, abs)
			}
			if len(dirs) == 0 {
				continue
			}
			tasks = append(tasks, gatherTask{base: rootDir, dirs: dirs, storeKey: key, label: m.KeySeg()})
			continue
		}
		abs := filepath.Join(rootDir, filepath.FromSlash(m.Path))
		if seen[abs] {
			continue // gathered once per run; first declaration wins
		}
		seen[abs] = true
		allDirs = append(allDirs, abs)
		childCfg, err := project.Load(abs)
		if err != nil {
			return nil, err
		}
		if len(childCfg.Modules) > 0 {
			childMods, err := scan.Expand(abs, childCfg.Modules)
			if err != nil {
				return nil, err
			}
			sub, err := planTasks(abs, key, childMods, seen)
			if err != nil {
				return nil, err
			}
			// Rebase labels so output reads repo-relative from the top.
			for _, t := range sub {
				if t.label == "." {
					t.label = m.Path
				} else {
					t.label = m.Path + "/" + t.label
				}
				tasks = append(tasks, t)
			}
			continue
		}
		tasks = append(tasks, gatherTask{base: abs, dirs: []string{abs}, storeKey: key, label: m.Path})
	}
	sep := string(filepath.Separator)
	for i := range tasks {
		for _, d := range allDirs {
			inTask := false
			for _, td := range tasks[i].dirs {
				if d != td && strings.HasPrefix(d, td+sep) {
					inTask = true
					break
				}
			}
			if inTask {
				tasks[i].excludes = append(tasks[i].excludes, d)
			}
		}
	}
	tasks = append(tasks, gatherTask{base: rootDir, dirs: []string{rootDir}, storeKey: rootKey, label: ".", excludes: allDirs, residual: true})
	return tasks, nil
}

// relFromBase is the slash-form path of dir under base ("" when dir==base) —
// the namespace prefix that makes a multi-path module's IDs repo-root-relative.
func relFromBase(base, dir string) string {
	r, err := filepath.Rel(base, dir)
	if err != nil {
		return ""
	}
	if r = filepath.ToSlash(r); r == "." {
		return ""
	}
	return r
}

// prefixBatch rewrites a batch's node IDs, non-URI sources, and edge endpoints
// with prefix/ — the SAME namespacing namespacedLoad applies at read time, but
// baked in at gather time so a multi-path module's scattered dirs land in one
// store as collision-free, repo-root-relative facts.
func prefixBatch(b *schema.Batch, prefix string) {
	if prefix == "" {
		return
	}
	pre := strings.Trim(prefix, "/") + "/"
	for i := range b.Nodes {
		b.Nodes[i].ID = pre + b.Nodes[i].ID
		if b.Nodes[i].Source != "" && !strings.Contains(b.Nodes[i].Source, "://") {
			b.Nodes[i].Source = pre + b.Nodes[i].Source
		}
	}
	for i := range b.Edges {
		b.Edges[i].Source = pre + b.Edges[i].Source
		b.Edges[i].Target = pre + b.Edges[i].Target
	}
}

// gatherMerged runs a tier-1 extractor across every dir of a module and
// concatenates the batches, namespacing each dir's output by its path under
// base. Single-dir modules (base==dirs[0]) short-circuit to byte-identical
// legacy output. Used for markdown/manifests/git-history — producers with no
// cross-dir resolution; code takes a single multi-root pass instead.
func gatherMerged(base string, dirs, excludes []string, extract func(string, []string) (*schema.Batch, error)) (*schema.Batch, error) {
	var out *schema.Batch
	for _, d := range dirs {
		b, err := extract(d, excludes)
		if err != nil {
			return nil, err
		}
		prefixBatch(b, relFromBase(base, d))
		if out == nil {
			out = &schema.Batch{Producer: b.Producer}
		}
		out.Nodes = append(out.Nodes, b.Nodes...)
		out.Edges = append(out.Edges, b.Edges...)
	}
	if out == nil {
		out = &schema.Batch{}
	}
	return out, nil
}

// repoAdapters merges declared (config) and discovered (dropped-script)
// adapters for a repo, declared names winning.
func repoAdapters(base string) ([]project.Adapter, error) { return project.AllAdapters(base) }

// gatherInto runs the standard gather (markdown + code + manifests + git +
// adapters) into the given store. base is the rel-path root for node IDs; dirs
// is the set of folders to walk (one for a single-path module or the root
// residual, several for a multi-path module — ADR 2026-07-14). All prints go
// to out (buffered per worker in fan-out mode so scheduling never reorders).
// skipAdapters is the fast lane (`sync` / `add --no-adapters`): adapter
// scripts can be arbitrarily slow (DB dumps, doc converters), and skipping
// them is safe because Replace is producer-scoped — their nodes stay put.
// extractorVersion is a var only so a test can stand in for an upgrade.
var extractorVersion = code.ExtractorVersion

// treeSignature is a cheap stat-only fingerprint of a module's source tree
// (ADR 2026-07-24-lazy-autosync, lever 1): sorted "rel\0mtimeNano\0size" over
// every non-ignored file, hashed. No content read, no parse — O(files) stat,
// ~ms even on 12k files. mtime is a one-way liar: a `touch` can bump it with no
// content change (→ a SAFE unnecessary rebuild), but a real edit can never
// leave it unchanged, so a matching signature provably means "nothing changed".
func treeSignature(base string, excludes []string) (string, error) {
	skip := map[string]bool{}
	for _, e := range excludes {
		if abs, err := filepath.Abs(e); err == nil {
			skip[abs] = true
		}
	}
	ignored := ignore.New(base)
	h := sha256.New()
	// A newer extractor makes the same tree a different graph: re-gather once.
	fmt.Fprintf(h, "extractor\x00%d\n", extractorVersion)
	var lines []string
	err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if abs, aerr := filepath.Abs(path); aerr == nil && skip[abs] {
				return filepath.SkipDir
			}
			// Same rule as the extraction walks (ADR 2026-11-29 A1c): another
			// checkout's tree is not this module's source.
			if path != base && gitwt.IsNestedCheckout(path) {
				return filepath.SkipDir
			}
			// Skip VCS + build output, but KEEP .ctxoptimize/ — its packs,
			// adapters, and config change the graph and MUST invalidate the
			// short-circuit (a dropped routes pack is a real change).
			if path != base && (name == ".git" || name == "node_modules" ||
				name == "vendor" || name == "target" || name == "dist" || name == "build" ||
				strings.HasSuffix(name, "-out")) {
				return filepath.SkipDir
			}
			if ignored != nil {
				if rel, rerr := filepath.Rel(base, path); rerr == nil && rel != "." && ignored(filepath.ToSlash(rel)) {
					return filepath.SkipDir
				}
			}
			return nil
		}
		rel, rerr := filepath.Rel(base, path)
		if rerr != nil {
			return rerr
		}
		rel = filepath.ToSlash(rel)
		if ignored != nil && ignored(rel) {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil // vanished mid-walk — a change; the next real gather catches it
		}
		lines = append(lines, fmt.Sprintf("%s\x00%d\x00%d", rel, info.ModTime().UnixNano(), info.Size()))
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(lines)
	for _, l := range lines {
		h.Write([]byte(l))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// recordedSource returns the provenance stored for base, if any.
func recordedSource(s *store.Store, absBase string) (freshness.Source, bool) {
	srcs, err := s.Sources()
	if err != nil {
		return freshness.Source{}, false
	}
	for _, src := range srcs {
		if src.Path == absBase {
			return src, true
		}
	}
	return freshness.Source{}, false
}

// skipWiki (lever 3 / --no-wiki, ADR 2026-07-24-wiki-scale): refresh the GRAPH
// but leave the wiki untouched. Query/card/affected read the graph, never the
// wiki, so a resync only needs the graph fresh; regenerating the per-file wiki
// (O(files×degree) — ~98% of a Linux gather) is pure waste on that path. The
// wiki refreshes on an explicit add / sync without --no-wiki.
// reconcileProducers finds producers whose nodes are in the store but which did
// NOT contribute a batch this gather — retired adapters, a removed grammar
// pack's language, a producer renamed. Replace is producer-scoped, so nothing
// else prunes them.
//
// prune is deliberately hard to earn (see the call site): absence means either
// "retired" or "did not run this time", and the two are indistinguishable from
// here. Reporting is always safe; deleting is not.
func reconcileProducers(s *store.Store, ran map[string]bool, prune bool) (orphans []string, pruned int, err error) {
	nodes, err := s.Nodes()
	if err != nil {
		return nil, 0, err
	}
	counts := map[string]int{}
	for _, n := range nodes {
		p := n.Metadata["producer"]
		if p == "" || ran[p] {
			continue
		}
		// Source producers have their own reconcile (sources.Reconcile), keyed
		// off declared config entries rather than off what ran.
		if strings.HasPrefix(p, sources.ProducerPrefix) {
			continue
		}
		counts[p]++
	}
	for p := range counts {
		orphans = append(orphans, p)
	}
	sort.Strings(orphans)
	if !prune {
		return orphans, 0, nil
	}
	for _, p := range orphans {
		if _, _, rerr := s.Replace(&schema.Batch{Producer: p}, true); rerr != nil {
			return orphans, pruned, rerr
		}
		pruned += counts[p]
	}
	return orphans, pruned, nil
}

func gatherInto(s *store.Store, base string, dirs, excludes []string, force, skipAdapters, skipWiki bool, out io.Writer, g *gatherCtx) error {
	defer ignore.Share(base)()
	absBase, _ := filepath.Abs(base)
	prev, hasPrev := recordedSource(s, absBase)
	curHead, curHeadUnix, _ := gitHead(absBase)
	// Lever 1 — 0-change short-circuit: if the source tree's stat-signature
	// matches what we recorded last gather, nothing changed; skip extraction
	// entirely (no engine init, no parse, no wiki). --force bypasses.
	curSig, sigErr := treeSignature(base, excludes)
	scopeSig := scopeSignature(absBase, dirs, excludes)
	residual := g != nil && g.residual
	// B0: a linked worktree with no record for this base yet starts from a
	// sibling store when git proves the paths are the same (worktree_reuse.go).
	advs, _ := repoAdapters(absBase)
	adaptersSkipped := skipAdapters && len(advs) > 0
	if !force && !hasPrev && sigErr == nil && curSig != "" {
		if err := s.Locked(func(s *store.Store) error {
			if _, ok := recordedSource(s, absBase); ok { // another update got here first
				return nil
			}
			if !g.tryReuse(s, absBase, dirs, excludes, curHead, curHeadUnix, curSig, scopeSig, adaptersSkipped, out) {
				return nil
			}
			prev, hasPrev = recordedSource(s, absBase)
			if prev.HistoryStale {
				return nil
			}
			// What a cold gather would also have left: a current index, a
			// manifest, and the wiki when the repo asks for one.
			if !s.IndexCurrent() {
				if ierr := s.BuildIndex(); ierr != nil {
					fmt.Fprintf(out, "index: not rebuilt (%v) — lookups fall back to a full scan\n", ierr)
				}
			}
			if _, err := s.UpdateManifest(); err != nil {
				return err
			}
			if _, serr := os.Stat(filepath.Join(s.Dir, "wiki", "index.md")); serr != nil && !skipWiki {
				if _, werr := wiki.Generate(s); werr != nil {
					return werr
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	// A residual's scope follows the module list: an old record without a scope
	// signature cannot vouch for it, a recorded one must match.
	scopeSame := prev.ScopeSig == scopeSig || (prev.ScopeSig == "" && !residual)
	if !force && sigErr == nil && curSig != "" && hasPrev && prev.TreeSig != "" && prev.TreeSig == curSig && scopeSame {
		if prev.HistoryStale {
			return refreshHistory(s, g, absBase, base, dirs, excludes, prev, curHead, curHeadUnix, curSig, scopeSig, skipWiki, out)
		}
		// The graph stands, but an upgrade may have changed what its index holds.
		if !s.Empty() && !s.IndexCurrent() {
			if ierr := s.BuildIndex(); ierr != nil {
				fmt.Fprintf(out, "index: not rebuilt (%v) — lookups fall back to a full scan\n", ierr)
			}
		}
		fmt.Fprintf(out, "unchanged — source tree matches last gather; skipped (use --force to rebuild)\n")
		return nil
	}
	// Incremental: co-change edges derive from `git log`, so they can only
	// change when HEAD moves. Same HEAD as last gather → skip the git-history
	// lane and keep its existing edges untouched (byte-identical result).
	gitHistoryUnchanged := !force && hasPrev && !prev.HistoryStale && curHead != "" && curHead == prev.Head
	// What git says about these paths NOW, before extraction reads them: the
	// record is what lets another checkout decide whether this graph is theirs.
	cleanNow := false
	inputsNow := ""
	if g != nil && g.view != nil {
		if sc, serr := g.view.scopeOf(dirs, excludes); serr == nil {
			cleanNow = g.view.clean(sc)
		}
		inputsNow = g.view.inputsSig(absBase)
	}

	// Lane containment: a producer that fails must not take the others down
	// with it. This used to be seven early returns, and the worst shape was
	// the adapter lane — it returned AFTER code/markdown/manifests had already
	// been extracted but BEFORE the commit loop, so one broken adapter script
	// discarded a whole successful gather. Now every lane runs, everything
	// that worked is committed, and the failures are reported together and
	// returned as one error at the end. A partial gather is recorded as
	// partial (see recordSource) so nothing downstream reads it as complete.
	var laneErrs []string
	lane := func(name string, err error) bool {
		if err == nil {
			return true
		}
		fmt.Fprintf(out, "LANE FAILED %s: %v\n", name, err)
		laneErrs = append(laneErrs, fmt.Sprintf("%s: %v", name, err))
		return false
	}

	// The producers that only read the tree run at once; what they found is
	// taken, and reported, in the order below.
	var b, cb, bb, mb, rawb, gh *schema.Batch
	var err, cerr, merr, berr, gerr error
	var reading sync.WaitGroup
	read := func(fn func()) {
		reading.Add(1)
		go func() { defer reading.Done(); fn() }()
	}
	read(func() { b, err = gatherMerged(base, dirs, excludes, markdown.ExtractExcluding) })
	read(func() {
		cb, bb, cerr = code.ExtractCached(base, dirs, excludes, code.Cache{
			Path: s.IndexFile(code.CacheName), Seeds: g.siblingFiles(s, absBase, code.CacheName), Rebuild: force,
		})
	})
	read(func() { mb, merr = gatherMerged(base, dirs, excludes, manifests.ExtractExcluding) })
	read(func() { rawb, berr = gatherMerged(base, dirs, excludes, boundaries.ExtractExcluding) })
	if !gitHistoryUnchanged {
		read(func() { gh, gerr = gatherMerged(base, dirs, excludes, githistory.ExtractExcluding) })
	}
	reading.Wait()

	var batches []*schema.Batch
	if lane("docs", err) {
		batches = append(batches, b)
	}
	// Code: ONE pass across all dirs (base-relative IDs) so calls resolve
	// across a multi-path module's scattered folders (test→source).
	// ONE walk produces both the code batch and the boundary batch (ADR
	// 2026-08-14 D2). The boundary lane used to re-walk and re-read the whole
	// tree to run regexes over the bytes — 90% of its cost — and now rides
	// this parse instead.
	if cb == nil {
		cb = &schema.Batch{Producer: code.ProducerName}
	}
	// Always Replace, even when empty: an empty batch against an empty
	// producer is a no-op, but against previous code nodes it must hit the
	// shrink guard — skipping it here silently kept deleted code in the graph.
	if lane("code", cerr) {
		batches = append(batches, cb)
		if len(cb.Nodes) > 0 {
			fmt.Fprintf(out, "code: %d nodes, %d edges\n", len(cb.Nodes), len(cb.Edges))
		}
	}
	// Manifest lane: build-tool deps/tasks + k8s topology. Always Replace,
	// same emptied-module reasoning — removing a dependency from
	// package.json must prune its declares edge, never keep it silently.
	if mb == nil {
		mb = &schema.Batch{}
	}
	if lane("manifests", merr) {
		batches = append(batches, mb)
		if len(mb.Nodes) > 0 || len(mb.Edges) > 0 {
			fmt.Fprintf(out, "manifests: %d nodes, %d edges\n", len(mb.Nodes), len(mb.Edges))
		}
	}
	// Deplink lane: module:// → dep: bridges from this gather's own two
	// batches. Always Replace, same reasoning — a dropped dependency must
	// prune its resolves_to edges, never keep them silently.
	dl := deplink.Link(cb, mb, deplink.GoModulePaths(base, dirs))
	batches = append(batches, dl)
	if len(dl.Edges) > 0 {
		fmt.Fprintf(out, "deplink: %d resolves_to edges\n", len(dl.Edges))
	}
	// Boundary lane (ADR 2026-08-13-boundary-model-and-defaults): declarative
	// boundaries.json rules → port nodes + provides/consumes edges. Always
	// Replace, same emptied-module reasoning — deleting the code that read an
	// env var must prune its port, never keep it silently.
	// Raw-scan rules (the declared escape hatch for files no grammar parses)
	// still need their own pass; it early-returns unless such a rule exists.
	if bb == nil {
		bb = &schema.Batch{Producer: boundaries.Producer}
	}
	if rawb != nil {
		// Dedup on merge: a raw escape-hatch rule and an AST rule can name the
		// same port (a Kotlin grammar pack makes .kt parseable while the
		// declared .kt regex rule still exists). Two nodes with one id would
		// fail the schema door.
		seenPort := make(map[string]bool, len(bb.Nodes))
		for _, n := range bb.Nodes {
			seenPort[n.ID] = true
		}
		for _, n := range rawb.Nodes {
			if !seenPort[n.ID] {
				seenPort[n.ID] = true
				bb.Nodes = append(bb.Nodes, n)
			}
		}
		seenEdge := make(map[string]bool, len(bb.Edges))
		for _, e := range bb.Edges {
			seenEdge[e.Source+"\x00"+e.Target] = true
		}
		for _, e := range rawb.Edges {
			if k := e.Source + "\x00" + e.Target; !seenEdge[k] {
				seenEdge[k] = true
				bb.Edges = append(bb.Edges, e)
			}
		}
	}
	if lane("boundaries", berr) {
		batches = append(batches, bb)
		if len(bb.Nodes) > 0 {
			fmt.Fprintf(out, "boundaries: %d ports, %d edges\n", len(bb.Nodes), len(bb.Edges))
		}
	}
	// Co-change lane: edges only, best-effort (non-repo → empty batch).
	// Always Replace, same reasoning as the code batch — an empty history
	// must prune previously-stored pairs, not keep them silently. SKIPPED when
	// HEAD is unchanged (edges can't have moved) — not even added to batches,
	// so its producer isn't Replaced and its edges survive intact.
	if gitHistoryUnchanged {
		fmt.Fprintf(out, "git-history: unchanged (HEAD same), skipped\n")
	} else if lane("git-history", gerr) {
		batches = append(batches, gh)
		if len(gh.Edges) > 0 {
			fmt.Fprintf(out, "git-history: %d co-change edges\n", len(gh.Edges))
		}
	}
	// Adapters run from base (a multi-path module has no single dir — its
	// adapters live with the root config).
	adapters, aerr := repoAdapters(base)
	if aerr != nil {
		lane("adapters", aerr)
	}
	if skipAdapters {
		if len(adapters) > 0 {
			fmt.Fprintf(out, "adapters: %d skipped — ask the user to run `ctx-optimize adapters run` to refresh them\n", len(adapters))
		}
	} else {
		for _, a := range adapters {
			ab, rerr := runAdapter(base, a)
			// One broken adapter script used to discard the ENTIRE gather —
			// code, docs and manifests were already extracted but never
			// committed. Now it costs only its own batch.
			if !lane("adapter "+a.Name, rerr) {
				continue
			}
			batches = append(batches, ab)
			fmt.Fprintf(out, "adapter %s: %d nodes, %d edges\n", a.Name, len(ab.Nodes), len(ab.Edges))
		}
	}
	// Everything from here to the record is one commit: one writer at a time
	// (ADR 2027-01-02-one-writer-per-store). Reading and parsing above stay
	// outside, so two updates still parse at once.
	s, release, err := s.Hold()
	if err != nil {
		return err
	}
	defer release()
	// Did another update land since our first read, of a tree that is not ours?
	// Then the graph is a mix (what we skipped is theirs, the rest is older), so
	// this one leaves nothing that would make the next skip its look.
	now, hasNow := recordedSource(s, absBase)
	overtaken := (hasNow != hasPrev || !reflect.DeepEqual(now, prev)) && !(hasNow && curSig != "" && now.TreeSig == curSig)
	totalN, totalPruned := 0, 0
	// ONE read-merge-write for every producer (ADR 2026-08-14): committing them
	// in a loop meant N full passes over the graph — N reads, N sorts of every
	// node and edge, N whole-file writes — so each new producer re-paid the cost
	// of all the others. Same containment as before: one producer tripping the
	// shrink guard must not stop the others from landing.
	// The residual alone bypasses the shrink guard: adding or removing a module
	// legitimately moves most of its nodes. Nothing else follows from it.
	results, rerr := s.ReplaceAll(batches, force || residual)
	if rerr != nil {
		lane("commit", rerr)
	}
	for _, r := range results {
		if !lane("commit "+r.Producer, r.Err) {
			continue
		}
		totalN += r.Added
		totalPruned += r.Pruned
	}
	// Incremental: the wiki is a pure function of the graph. If Replace changed
	// nothing (0 added, 0 pruned) and a wiki already exists, it is byte-
	// identical — skip regeneration (the 464-page write is a real cost).
	graphChanged := totalN != 0 || totalPruned != 0
	wikiExists := false
	if _, serr := os.Stat(filepath.Join(s.Dir, "wiki", "index.md")); serr == nil {
		wikiExists = true
	}
	pages := 0
	if !skipWiki && (force || graphChanged || !wikiExists) {
		var werr error
		if pages, werr = wiki.Generate(s); werr != nil {
			return werr
		}
	}
	// Rebuild the lookup index whenever the graph moved (ADR
	// 2026-08-05-query-at-scale). Measured ~2.5s on linux's 2.85M nodes,
	// 0.008s on a 1,476-file repo — ~2% of a kernel gather, noise elsewhere.
	//
	// Best-effort ON PURPOSE: the index is an optimization that fails safe, so
	// a build failure must degrade speed, never correctness or the gather. A
	// missing or stale index is detected by its header and the reader falls
	// back to the full scan.
	//
	// `!IndexCurrent()` is the third arm and it is the one ADR 18 added: a
	// gather that changed nothing used to leave a store with a dead index and
	// nothing that would ever repair it (add, sync and up all declined; only
	// `add --force` rebuilt). The check is four stats and a 512-byte read, so an
	// already-current index costs nothing, and a v1 index from an older binary
	// heals on the next gather instead of never.
	if graphChanged || force || !s.IndexCurrent() {
		if ierr := s.BuildIndex(); ierr != nil {
			fmt.Fprintf(out, "index: not rebuilt (%v) — lookups fall back to a full scan\n", ierr)
		}
	}
	if _, err := s.UpdateManifest(); err != nil {
		return err
	}
	// Record source provenance so freshness can later tell whether this store
	// still reflects the repo. Always recorded (incl. non-git) so TreeSig +
	// HEAD drive the next short-circuit / git-history skip.
	// Retired-producer reconcile. Replace is producer-SCOPED, so a producer
	// that no longer runs is never replaced and its nodes live forever: delete
	// an adapter script and its nodes stay in the graph, even under --force.
	// Measured 2026-07-26 — a deleted adapter's `custom://thing` node survived
	// every subsequent gather. Same failure mode `sources.Reconcile` already
	// handles for source producers; this covers the rest.
	//
	// Reported by default, pruned only on request: a producer can be absent
	// because it was retired OR because this run skipped it (--no-adapters,
	// an unchanged git HEAD, a failed lane), and silently deleting a lane's
	// data because it did not run this time would be far worse than a stale
	// node. Only a gather with NO skips and NO failures may prune.
	ranProducers := map[string]bool{}
	for _, b := range batches {
		ranProducers[b.Producer] = true
	}
	completeRun := len(laneErrs) == 0 && !skipAdapters && !gitHistoryUnchanged
	if orphans, npruned, rerr := reconcileProducers(s, ranProducers, force && completeRun); rerr != nil {
		fmt.Fprintf(out, "warning: producer reconcile failed: %v\n", rerr)
	} else if len(orphans) > 0 {
		if npruned > 0 {
			fmt.Fprintf(out, "retired producers: pruned %d node(s) from %s\n", npruned, strings.Join(orphans, ", "))
			totalPruned += npruned
		} else {
			fmt.Fprintf(out, "note: %d retired producer(s) still in the graph: %s — they no longer run, so their nodes are stale.\n", len(orphans), strings.Join(orphans, ", "))
			fmt.Fprintln(out, "      prune with `ctx-optimize add . --force` (a complete run), or `store delete --yes && add .` to rebuild.")
		}
	}
	// Carry forward failures for lanes this run did NOT retry. `sync
	// --no-adapters` must not clear an adapter failure it never attempted —
	// laneErrs only knows about lanes that ran, so an untried lane would silently
	// drop out of the record and the store would report complete while the data
	// is still missing.
	partial := laneErrs
	if skipAdapters && hasPrev {
		for _, prior := range prev.Partial {
			if strings.HasPrefix(prior, "adapter") {
				partial = append(partial, prior+" (not retried: adapters skipped)")
			}
		}
	}
	rec := freshness.Source{
		Path: absBase, Head: curHead, HeadUnix: curHeadUnix, AddedUnix: time.Now().Unix(),
		TreeSig: curSig, Partial: partial, RulesSig: boundaryRulesSig(absBase),
		Clean: cleanNow, InputsSig: inputsNow, ScopeSig: scopeSig, Tool: toolSig(),
		AdaptersSkipped: adaptersSkipped,
	}
	if len(partial) > 0 {
		rec.Clean = false
		// A partial gather must not be short-circuited on the NEXT run as
		// "unchanged" — that would freeze the gap in place until something
		// else touched the tree. Clearing the signature forces a real retry.
		rec.TreeSig = ""
	}
	if overtaken {
		rec.Clean, rec.TreeSig, rec.HistoryStale = false, "", true
	}
	if err := s.RecordSource(rec); err != nil {
		return err
	}
	// Records another checkout left in this store describe a different tree:
	// forget them (ADR 2026-11-29 A2), so the next verdict is about this one.
	if err := s.PruneSources(func(p string) bool { return sourceCoversBase(p, absBase) }); err != nil {
		return err
	}
	fmt.Fprintf(out, "added %d nodes", totalN)
	if totalPruned > 0 {
		fmt.Fprintf(out, ", pruned %d stale", totalPruned)
	}
	fmt.Fprintf(out, " → %s\n", s.Dir)
	if pages > 0 {
		fmt.Fprintf(out, "wiki: %d pages → %s\n", pages, filepath.Join(s.Dir, "wiki"))
	} else if skipWiki {
		// One message, two causes, and the difference matters: a resync skip is
		// temporary, a config skip is the repo's standing choice. Either way
		// name the verb that produces a COMPLETE wiki, so "off" never means
		// "unavailable".
		fmt.Fprintf(out, "wiki: skipped — the graph is the query source; build it any time with `ctx-optimize wiki`\n")
	} else {
		fmt.Fprintf(out, "wiki: unchanged, skipped\n")
	}
	if len(laneErrs) > 0 {
		// Everything above IS committed. The error says what is missing, so
		// the caller can report a partial store rather than a silent one.
		return fmt.Errorf("%d producer lane(s) failed (partial store written): %s",
			len(laneErrs), strings.Join(laneErrs, "; "))
	}
	return nil
}

// refreshHistory finishes a store that was seeded by COPY from a checkout at
// another HEAD (Source.HistoryStale): the graph is this tree's, the co-change
// edges are not. Only the git-history lane runs; a cold gather of the same
// tree ends in the same bytes. On failure the record keeps its flag, so the
// next run retries.
func refreshHistory(s *store.Store, g *gatherCtx, absBase, base string, dirs, excludes []string, prev freshness.Source, curHead string, curHeadUnix int64, curSig, scopeSig string, skipWiki bool, out io.Writer) error {
	gh, gerr := gatherMerged(base, dirs, excludes, githistory.ExtractExcluding)
	if gerr != nil {
		fmt.Fprintf(out, "LANE FAILED git-history: %v\n", gerr)
		return fmt.Errorf("1 producer lane(s) failed (history refresh): git-history: %v", gerr)
	}
	s, release, err := s.Hold()
	if err != nil {
		return err
	}
	defer release()
	if now, _ := recordedSource(s, absBase); !reflect.DeepEqual(now, prev) {
		// another update landed while git was read: it wrote its own history
		fmt.Fprintln(out, "git-history: another update got there first, skipped")
		return nil
	}
	// force: the copied edges came from another HEAD, replacing them is the point.
	results, rerr := s.ReplaceAll([]*schema.Batch{gh}, true)
	if rerr != nil {
		return rerr
	}
	graphChanged := false
	for _, r := range results {
		if r.Err != nil {
			return r.Err
		}
		graphChanged = graphChanged || r.Added != 0 || r.Pruned != 0
	}
	if len(gh.Edges) > 0 {
		fmt.Fprintf(out, "git-history: %d co-change edges\n", len(gh.Edges))
	}
	if !s.IndexCurrent() {
		if ierr := s.BuildIndex(); ierr != nil {
			fmt.Fprintf(out, "index: not rebuilt (%v) — lookups fall back to a full scan\n", ierr)
		}
	}
	_, wikiErr := os.Stat(filepath.Join(s.Dir, "wiki", "index.md"))
	if !skipWiki && (graphChanged || wikiErr != nil) {
		if _, werr := wiki.Generate(s); werr != nil {
			return werr
		}
	}
	if _, err := s.UpdateManifest(); err != nil {
		return err
	}
	prev.Head, prev.HeadUnix, prev.HistoryStale = curHead, curHeadUnix, false
	prev.AddedUnix = time.Now().Unix()
	prev.TreeSig, prev.ScopeSig = curSig, scopeSig
	if err := s.RecordSource(prev); err != nil {
		return err
	}
	return s.PruneSources(func(p string) bool { return sourceCoversBase(p, absBase) })
}

// runMultiAdd fans the gather across every module concurrently, then
// regenerates the navigator. NO merged store — merge stays an explicit verb.
func runMultiAdd(sc *scope, f *flags, stdout io.Writer) error {
	storeRoot, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	tasks, err := planTasks(sc.rootDir, sc.rootKey, sc.modules, map[string]bool{})
	if err != nil {
		return err
	}
	// GOMAXPROCS, not NumCPU: this multiplies the code producer's per-module
	// worker pool, so it is the outer half of the memory budget. See the note at
	// internal/extract/code/code.go's workers.
	jobs := min(runtime.GOMAXPROCS(0), 8)
	if v, ok := f.strs["jobs"]; ok {
		j, err := strconv.Atoi(v)
		if err != nil || j < 1 {
			return fmt.Errorf("bad --jobs %q", v)
		}
		jobs = j
	}
	force := f.bools["force"]
	// Resolved ONCE outside the fan-out: every module of a repo honors the
	// repo's `"wiki"` setting, and loading the config per worker would be both
	// wasteful and racy.
	skipWikiAll := noWiki(f, sc)
	view := newCheckoutView(sc.rootDir)

	type result struct {
		out bytes.Buffer
		err error
	}
	results := make([]result, len(tasks))
	sem := make(chan struct{}, jobs)
	var wg sync.WaitGroup
	// Live progress (ADR 2026-07-19-up-progress-and-scaffold): worker output
	// stays buffered so stdout is deterministic across --jobs, but a one-line
	// tick per finished module goes to progressOut (stderr) the moment it
	// lands — a fan-out over many modules is otherwise silent until every
	// worker is done. Plain lines (no \r) keep CI logs readable.
	// Ticks fired only on COMPLETION, so a single long task printed nothing
	// while it ran: on chromium the output went `[47/48]` then silent for
	// minutes while the 3.6M-node residual gathered, and it read as hung
	// (issue #12). Two additions, both stderr-only so --json and piped output
	// are untouched, both plain lines so CI logs stay readable:
	//   • a line when a task STARTS — you can see what is running, instead of
	//     inferring it from what has not appeared yet;
	//   • a heartbeat naming the in-flight tasks and how long each has been
	//     going, so silence never means "no idea whether this is alive".
	var doneN int
	var progressMu sync.Mutex
	inflight := map[string]time.Time{}
	begin := func(label string) {
		progressMu.Lock()
		defer progressMu.Unlock()
		inflight[label] = time.Now()
		fmt.Fprintf(progressOut, "  → %s\n", label)
	}
	tick := func(label string) {
		progressMu.Lock()
		defer progressMu.Unlock()
		delete(inflight, label)
		doneN++
		fmt.Fprintf(progressOut, "[%d/%d] %s\n", doneN, len(tasks), label)
	}
	fmt.Fprintf(progressOut, "gathering %d modules (jobs=%d)…\n", len(tasks), jobs)

	// Heartbeat. Silent until a task has been running a while, so small repos
	// (every task well under the interval) print exactly what they printed
	// before and no test or log gains noise.
	heartbeatDone := make(chan struct{})
	go func() {
		t := time.NewTicker(progressHeartbeat)
		defer t.Stop()
		for {
			select {
			case <-heartbeatDone:
				return
			case <-t.C:
				progressMu.Lock()
				var parts []string
				for label, since := range inflight {
					if el := time.Since(since); el >= progressHeartbeat {
						parts = append(parts, fmt.Sprintf("%s (%s)", label, el.Round(time.Second)))
					}
				}
				n := doneN
				progressMu.Unlock()
				if len(parts) == 0 {
					continue
				}
				sort.Strings(parts) // deterministic line for a given set
				fmt.Fprintf(progressOut, "  … still running (%d/%d done): %s\n", n, len(tasks), strings.Join(parts, ", "))
			}
		}
	}()
	for i := range tasks {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			t := tasks[i]
			begin(t.label)
			defer func() { tick(t.label) }()
			s, err := store.Open(storeRoot, t.storeKey)
			if err != nil {
				results[i].err = err
				return
			}
			// residual: adding/removing a module legitimately moves most of
			// the root store's nodes into/out of module stores — a raw count
			// comparison there refuses correct gathers (volentis 206717→3018),
			// so the residual always replaces. Module stores keep the guard:
			// their scope is stable, a >50% drop there still means a broken run.
			results[i].err = gatherInto(s, t.base, t.dirs, t.excludes, force, f.bools["no-adapters"], skipWikiAll, &results[i].out,
				&gatherCtx{storeRoot: storeRoot, storeKey: t.storeKey, residual: t.residual, view: view})
		}(i)
	}
	wg.Wait()
	close(heartbeatDone)

	var failed []string
	for i, t := range tasks {
		fmt.Fprintf(stdout, "== %s\n", t.label)
		io.Copy(stdout, &results[i].out)
		if results[i].err != nil {
			fmt.Fprintf(stdout, "FAILED: %v\n", results[i].err)
			failed = append(failed, t.label)
		}
	}
	// The navigator is written even when modules failed. It is built from the
	// FULL task plan, not from the successes (see writeNavigator), so a partial
	// run cannot shrink it — and skipping it meant one broken module out of 48
	// denied root-level federation over the 47 that worked. Report the failures
	// AFTER, so the navigator error (if any) does not hide them either.
	nerr := writeNavigator(sc, storeRoot, tasks, stdout)
	if len(failed) > 0 {
		return fmt.Errorf("%d of %d modules failed: %s", len(failed), len(tasks), strings.Join(failed, ", "))
	}
	return nerr
}

// writeNavigator rebuilds the root navigator from the FULL task plan and
// reports orphaned stores. Called by every completed multi-module add and by
// up's partial reconcile (which gathers a task subset but must never shrink
// the navigator to that subset).
func writeNavigator(sc *scope, storeRoot string, tasks []gatherTask, stdout io.Writer) error {
	entries := make([]navigator.ModuleEntry, 0, len(tasks)-1)
	for _, t := range tasks {
		if t.label == "." {
			continue
		}
		entries = append(entries, navigator.ModuleEntry{
			Name: scan.DefaultName(t.label), Path: t.label, Store: t.storeKey,
		})
	}
	rootStore, err := store.Open(storeRoot, sc.rootKey)
	if err != nil {
		return err
	}
	rootStore, release, err := rootStore.Hold()
	if err != nil {
		return err
	}
	defer release()
	// Build only READS the module stores (no lock, no BuildIndex): taking a
	// module's lock here, under the root's, would break the rule in
	// internal/store/lock.go.
	idx, err := navigator.Build(sc.rootDir, storeRoot, sc.rootKey, entries)
	if err != nil {
		return err
	}
	if err := idx.Write(rootStore.Dir); err != nil {
		return err
	}
	if _, err := rootStore.UpdateManifest(); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "== navigator\n%d modules → %s\n", len(idx.Modules), filepath.Join(rootStore.Dir, "navigator.md"))
	if orphans := orphanStores(rootStore.Dir, sc.rootKey, tasks); len(orphans) > 0 {
		fmt.Fprintf(stdout, "note: %d module store(s) on disk are no longer in config.json — never searched, safe to delete under %s: %s\n",
			len(orphans), rootStore.Dir, strings.Join(orphans, ", "))
	}
	return nil
}

// orphanStores lists module store dirs under the root store that the current
// config no longer declares. Federation is config-driven so they are inert —
// but silent leftovers look authoritative, and a user re-adding the module
// later deserves to know the old data was never consulted meanwhile.
func orphanStores(rootStoreDir, rootKey string, tasks []gatherTask) []string {
	declared := map[string]bool{}
	for _, t := range tasks {
		declared[t.storeKey] = true
	}
	var orphans []string
	filepath.WalkDir(rootStoreDir, func(p string, d os.DirEntry, err error) error {
		if err != nil || !d.IsDir() || p == rootStoreDir {
			return nil
		}
		switch d.Name() {
		case "graph", "wiki", "reflections":
			return filepath.SkipDir
		}
		if _, e := os.Stat(filepath.Join(p, "graph")); e != nil {
			return nil // plain dir on the way down — keep walking
		}
		rel, e := filepath.Rel(rootStoreDir, p)
		if e != nil {
			return nil
		}
		if !declared[store.SanitizeKeyPath(rootKey+"/"+filepath.ToSlash(rel))] {
			orphans = append(orphans, filepath.ToSlash(rel))
			return filepath.SkipDir // one note covers anything nested inside
		}
		return nil
	})
	sort.Strings(orphans)
	return orphans
}

// refreshNavigatorEntry rebuilds the root navigator after a module-scoped
// add — only when one already exists (a root add created it); a module used
// standalone never conjures root artifacts.
func refreshNavigatorEntry(sc *scope, storeRoot string) error {
	rootStore, err := store.Open(storeRoot, sc.rootKey)
	if err != nil {
		return err
	}
	idx, err := navigator.Load(rootStore.Dir)
	if err != nil || idx == nil {
		return err
	}
	rootCfg, err := project.Load(sc.rootDir)
	if err != nil {
		return err
	}
	mods, err := scan.Expand(sc.rootDir, rootCfg.Modules)
	if err != nil {
		return err
	}
	entries := make([]navigator.ModuleEntry, 0, len(mods))
	for _, m := range mods {
		entries = append(entries, navigator.ModuleEntry{
			Name: moduleLabel(m.Name, m.KeySeg()), Path: m.KeySeg(),
			Store: store.SanitizeKeyPath(sc.rootKey + "/" + m.KeySeg()),
		})
	}
	rootStore, release, err := rootStore.Hold()
	if err != nil {
		return err
	}
	defer release()
	// read-only on the module stores, as in writeNavigator
	fresh, err := navigator.Build(sc.rootDir, storeRoot, sc.rootKey, entries)
	if err != nil {
		return err
	}
	return fresh.Write(rootStore.Dir)
}

// ---- federated read path ----

// namespacedLoad loads one module store with node IDs, edge endpoints, and
// Source paths prefixed by the module path — collision-free concat, and
// sources resolve from the repo root (cards can read bodies).
func namespacedLoad(storeRoot, key, modPath string) ([]schema.Node, []schema.Edge, error) {
	s, err := openRead(storeRoot, key)
	if err != nil {
		return nil, nil, err
	}
	nodes, err := s.Nodes()
	if err != nil {
		return nil, nil, err
	}
	edges, err := s.Edges()
	if err != nil {
		return nil, nil, err
	}
	if modPath == "" {
		return nodes, edges, nil
	}
	pre := strings.Trim(modPath, "/") + "/"
	for i := range nodes {
		nodes[i].ID = pre + nodes[i].ID
		if nodes[i].Source != "" && !strings.Contains(nodes[i].Source, "://") {
			nodes[i].Source = pre + nodes[i].Source
		}
	}
	for i := range edges {
		edges[i].Source = pre + edges[i].Source
		edges[i].Target = pre + edges[i].Target
	}
	return nodes, edges, nil
}

// loadFederated concatenates the selected modules (nil = all) plus the root
// residual store into one namespaced in-memory graph.
func loadFederated(sc *scope, storeRoot string, only []scan.Module) ([]schema.Node, []schema.Edge, error) {
	mods := only
	if mods == nil {
		mods = sc.modules
	}
	dirs := []string{filepath.Join(storeRoot, filepath.FromSlash(sc.rootKey))}
	for _, m := range mods {
		dirs = append(dirs, filepath.Join(storeRoot, filepath.FromSlash(store.SanitizeKeyPath(sc.rootKey+"/"+m.KeySeg()))))
	}
	return shareGraph(sc, strings.Join(dirs, "\x00"), dirs, func() ([]schema.Node, []schema.Edge, error) { return readFederated(sc, storeRoot, mods) })
}

func readFederated(sc *scope, storeRoot string, mods []scan.Module) ([]schema.Node, []schema.Edge, error) {
	var nodes []schema.Node
	var edges []schema.Edge
	rn, re, err := namespacedLoad(storeRoot, sc.rootKey, "")
	if err != nil {
		return nil, nil, err
	}
	nodes, edges = append(nodes, rn...), append(edges, re...)
	for _, m := range mods {
		key := store.SanitizeKeyPath(sc.rootKey + "/" + m.KeySeg())
		mn, me, err := namespacedLoad(storeRoot, key, m.NSPrefix())
		if err != nil {
			return nil, nil, err
		}
		nodes, edges = append(nodes, mn...), append(edges, me...)
	}
	return nodes, edges, nil
}

// expandRootModules loads the root config's module list for a scope that
// arrived without one (child-config module scope).
func expandRootModules(sc *scope) ([]scan.Module, error) {
	rootCfg, err := project.Load(sc.rootDir)
	if err != nil {
		return nil, err
	}
	return scan.Expand(sc.rootDir, rootCfg.Modules)
}

func modulePaths(mods []scan.Module) string {
	var ps []string
	for _, m := range mods {
		ps = append(ps, m.KeySeg())
	}
	return strings.Join(ps, ", ")
}

// boundaryNote is the honesty line for module-scoped graph analysis: the
// module store cannot contain cross-module edges, so a blast radius or path
// may be truncated at the boundary.
const boundaryNote = "note: module-scoped — cross-module edges are not in this graph; run with --root for repo-wide impact"

// federatedAll loads the whole repo's namespaced graph from a module scope —
// the escalation target for analysis verbs whose symbol isn't local.
func federatedAll(sc *scope, storeRoot string) ([]schema.Node, []schema.Edge, error) {
	if len(sc.modules) == 0 {
		mods, err := expandRootModules(sc)
		if err != nil {
			return nil, nil, err
		}
		sc.modules = mods
	}
	return loadFederated(sc, storeRoot, nil)
}

// crossModuleEcho reports whether the navigator knows ANOTHER module whose
// hub directory carries this label — the cheap signal that a module-scoped
// answer may be truncated at the boundary. No navigator (or no way to
// check) → true: stay honest rather than silently confident.
func crossModuleEcho(sc *scope, storeRoot, label string) bool {
	idx, err := navigator.Load(filepath.Join(storeRoot, filepath.FromSlash(sc.rootKey)))
	if err != nil || idx == nil {
		return true
	}
	for _, m := range idx.OwnerOf(label) {
		if m.Path != sc.syncPrefix() {
			return true
		}
	}
	return false
}

// moduleOwnerOf maps a namespaced (repo-relative) source path back to the
// declared module that owns it — for labeling escalated answers. A multi-path
// module owns a source if it falls under ANY of its dirs; its name is reported.
func moduleOwnerOf(sc *scope, source string) string {
	owner := "root"
	ownerLen := 0
	for _, m := range sc.modules {
		for _, p := range m.Dirs() {
			if source == p || strings.HasPrefix(source, p+"/") {
				if owner == "root" || len(p) > ownerLen {
					owner = m.KeySeg()
					ownerLen = len(p)
				}
			}
		}
	}
	return owner
}

// boundaryRulesSig is the rule vocabulary this gather ran with, recorded so a
// later run can tell "the code moved on" from "the rules moved on" — two
// different states with two different fixes, and only one of them is `add`.
//
// Best-effort: a rule set that cannot be loaded yields "", which Dated reads as
// "no opinion" rather than as drift. Refusing to record beats accusing wrongly.
func boundaryRulesSig(root string) string {
	rules, err := boundaries.Load(root)
	if err != nil {
		return ""
	}
	return boundaries.Fingerprint(rules)
}
