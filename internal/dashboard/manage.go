// Management surface: the read endpoints that make the whole setup visible
// (/api/stores, /api/setup, /api/audit) and the guarded mutation endpoints.
// Design: openspec/changes/2026-07-14-dashboard-management/proposal.md.
//
// Every mutation is (1) loopback-only by peer address, (2) X-Ctx-Token
// checked, (3) routed through the same doors the CLI uses, and (4) appended
// to <store-root>/audit.ndjson.
package dashboard

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/audit"
	"github.com/muthuishere/ctx-optimize/internal/extract/code"
	"github.com/muthuishere/ctx-optimize/internal/extract/manifests"
	"github.com/muthuishere/ctx-optimize/internal/freshness"
	"github.com/muthuishere/ctx-optimize/internal/gitinfo"
	"github.com/muthuishere/ctx-optimize/internal/project"
	"github.com/muthuishere/ctx-optimize/internal/skills"
	"github.com/muthuishere/ctx-optimize/internal/store"
	"github.com/muthuishere/ctx-optimize/internal/usage"
)

// mutation wraps a handler with the write-side guards. Method mismatch is
// 405; a non-loopback peer or a missing/bad token is 403 — checked in that
// order so a remote probe learns nothing about the token.
func (s *server) mutation(method string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			jsonError(w, http.StatusMethodNotAllowed, "method "+r.Method+" not allowed (want "+method+")")
			return
		}
		if !isLoopback(r) {
			jsonError(w, http.StatusForbidden, "mutations are loopback-only — even with --host widened, writes never leave 127.0.0.1")
			return
		}
		if r.Header.Get("X-Ctx-Token") != s.token {
			jsonError(w, http.StatusForbidden, "missing or bad X-Ctx-Token (fetch GET /api/token same-origin)")
			return
		}
		next(w, r)
	}
}

// record appends one audit line (actor: dashboard). Fail-silent by design —
// a full disk must not turn a completed mutation into a reported failure —
// but the tests assert lines land.
func (s *server) record(action, target, beforeHash, afterHash string) {
	audit.Append(s.root, audit.Line{
		Actor: "dashboard", Action: action, Target: target,
		BeforeHash: beforeHash, AfterHash: afterHash,
	})
}

// ---- reads ----

// StoreInfo is one store as listed by /api/stores — the Repos screen row.
type StoreInfo struct {
	Key        string             `json:"key"`
	Root       string             `json:"root"`
	Nodes      int                `json:"nodes"`
	Edges      int                `json:"edges"`
	Summary    string             `json:"summary,omitempty"`
	Fresh      string             `json:"fresh"` // fresh|stale|unknown
	SourcePath string             `json:"source_path,omitempty"`
	AgeSeconds int64              `json:"age_seconds,omitempty"`
	Producers  map[string]int     `json:"producers,omitempty"`
	Reports    []freshness.Report `json:"freshness,omitempty"`
	Usage      *usage.Summary     `json:"usage,omitempty"`
	Links      *StoreLinks        `json:"links,omitempty"`
}

// StoreLinks carries the two bases the Viewer needs to build "open source"
// links for a node. RepoAbs is the absolute repo dir (the frontend joins
// <repo>/<source>:<line> into vscode:// and file:// URLs). GithubBase is the
// blob prefix "https://github.com/<owner>/<repo>/blob/<branch>" — present only
// when origin is actually a GitHub remote; the frontend appends
// "/<source>#L<start>-L<end>". Best-effort: no git / no origin / non-GitHub
// origin ⇒ GithubBase stays empty, never an error.
type StoreLinks struct {
	RepoAbs    string `json:"repo_abs,omitempty"`
	GithubBase string `json:"github_base,omitempty"`
}

// githubBase normalizes an origin remote + branch into a GitHub blob-URL base.
// Handles the two forms `git remote get-url` prints — scp-style
// (git@github.com:owner/repo.git) and https (https://github.com/owner/repo.git)
// — plus ssh://. Returns "" for a non-GitHub host, a missing branch, or a path
// that is not owner/repo, so only a real GitHub remote yields a link.
func githubBase(origin, branch string) string {
	origin = strings.TrimSpace(origin)
	if origin == "" || branch == "" {
		return ""
	}
	origin = strings.TrimSuffix(origin, ".git")
	var path string
	switch {
	case strings.HasPrefix(origin, "git@github.com:"):
		path = strings.TrimPrefix(origin, "git@github.com:")
	case strings.HasPrefix(origin, "ssh://git@github.com/"):
		path = strings.TrimPrefix(origin, "ssh://git@github.com/")
	case strings.HasPrefix(origin, "https://github.com/"):
		path = strings.TrimPrefix(origin, "https://github.com/")
	case strings.HasPrefix(origin, "http://github.com/"):
		path = strings.TrimPrefix(origin, "http://github.com/")
	default:
		return "" // not a github.com remote — no link
	}
	path = strings.Trim(path, "/")
	// Must be exactly owner/repo (a single slash) — reject empty or deeper.
	if path == "" || strings.Count(path, "/") != 1 || strings.HasPrefix(path, "/") {
		return ""
	}
	return "https://github.com/" + path + "/blob/" + branch
}

// storeDetail is the EXPENSIVE half of a store row: producer counts (a full
// scan of nodes.ndjson) and freshness (git subprocesses per source). Measured
// on this machine at 875 stores: 1.1 GB of ndjson decoded and ~96 git
// invocations, all serially — 27.5 SECONDS for one page load, against 0.43s for
// the cheap half that comes straight out of the manifests.
//
// Two things fix it and both are needed. The scan is CACHED against the file's
// own size+mtime, so a store whose graph has not changed is never read twice;
// and the per-store work runs in PARALLEL, because it is entirely independent
// per store and was queued behind itself for no reason.
type storeDetail struct {
	producers map[string]int
	usage     *usage.Summary
	fresh     string
	reports   []freshness.Report
	source    string
	age       int64
	links     *StoreLinks
}

type producerCacheEntry struct {
	size, modUnix int64
	counts        map[string]int
}

// gitCacheEntry is one working tree's git facts. Measured: 612 sources across
// 875 stores — the stores nest, so a depth-1 count badly understates it — and
// 20.4 SECONDS of `git rev-parse` / `git log -1` / `git remote` serially.
//
// It is a TTL cache rather than an mtime one on purpose. There is no single
// file whose mtime reliably moves on every commit (`.git` directory mtime does
// not change when a ref file is rewritten in place), and a cache that is
// sometimes wrong about freshness is worse than one that is briefly stale.
// Freshness answers "how old is this store against its repo", measured in hours
// and days, so a minute of latency in that answer changes nothing — and the
// overview's Refresh button bypasses it outright for when it does.
type gitCacheEntry struct {
	at        time.Time
	head      string
	headUnix  int64
	origin    string
	branch    string
	hasRemote bool
}

const gitCacheTTL = 60 * time.Second

type detailCache struct {
	mu   sync.Mutex
	m    map[string]producerCacheEntry
	gitM map[string]gitCacheEntry
}

// git returns a working tree's HEAD and origin, spawning git only when the
// cached answer has aged out (or `force` demands it).
func (c *detailCache) git(path string, force bool) gitCacheEntry {
	if !force {
		c.mu.Lock()
		e, ok := c.gitM[path]
		c.mu.Unlock()
		if ok && time.Since(e.at) < gitCacheTTL {
			return e
		}
	}
	var e gitCacheEntry
	e.at = time.Now()
	e.head, e.headUnix, _ = gitinfo.Head(path)
	e.origin, e.branch, e.hasRemote = gitinfo.Remote(path)
	c.mu.Lock()
	c.gitM[path] = e
	c.mu.Unlock()
	return e
}

// producers returns the tally for a nodes file, reading it only when the file
// is not the one already tallied. Keyed on size AND mtime: either changing
// means a re-gather landed, and a store artifact is rewritten by atomic rename,
// so both move together.
func (c *detailCache) producers(path string) map[string]int {
	st, err := os.Stat(path)
	if err != nil {
		return nil
	}
	size, mod := st.Size(), st.ModTime().UnixNano()
	c.mu.Lock()
	if e, ok := c.m[path]; ok && e.size == size && e.modUnix == mod {
		c.mu.Unlock()
		return e.counts
	}
	c.mu.Unlock()

	counts := producerCounts(path)
	c.mu.Lock()
	c.m[path] = producerCacheEntry{size: size, modUnix: mod, counts: counts}
	c.mu.Unlock()
	return counts
}

func (s *server) handleStores(w http.ResponseWriter, r *http.Request) {
	mods, err := listModules(s.root)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]StoreInfo, len(mods))
	for i, m := range mods {
		out[i] = StoreInfo{
			Key: m.Key, Root: m.Root, Nodes: m.Nodes, Edges: m.Edges,
			Summary: m.Summary, Fresh: string(freshness.Unknown),
		}
	}
	// `?cheap=1` answers from the manifests alone. It exists so the overview can
	// PAINT before the expensive half is known — the page has the node and edge
	// counts, the names and the summaries at that point, which is most of what a
	// card shows.
	if r.URL.Query().Get("cheap") == "1" {
		jsonOK(w, out)
		return
	}

	// `?refresh=1` bypasses every cache: the button that says "this is stale,
	// go and look again" has to actually go and look.
	force := r.URL.Query().Get("refresh") == "1"
	if force {
		s.details.mu.Lock()
		s.details.m = map[string]producerCacheEntry{}
		s.details.gitM = map[string]gitCacheEntry{}
		s.details.mu.Unlock()
	}
	now := time.Now().Unix()
	workers := runtime.NumCPU()
	if workers > 8 {
		workers = 8 // these are IO- and subprocess-bound; more just thrashes
	}
	if workers < 1 {
		workers = 1
	}
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i := range mods {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			d := s.storeDetailFor(mods[i].Key, now, force)
			out[i].Producers = d.producers
			out[i].Usage = d.usage
			out[i].Fresh = d.fresh
			out[i].Reports = d.reports
			out[i].SourcePath = d.source
			out[i].AgeSeconds = d.age
			out[i].Links = d.links
		}(i)
	}
	wg.Wait()
	jsonOK(w, out)
}

func (s *server) storeDetailFor(key string, now int64, force bool) storeDetail {
	dir := filepath.Join(s.root, filepath.FromSlash(key))
	d := storeDetail{
		fresh:     string(freshness.Unknown),
		producers: s.details.producers(filepath.Join(dir, "graph", "nodes.ndjson")),
	}
	// Served-counter roll-up: same numbers `status` prints (answers served +
	// tokens/$ saved). A store with no metrics file yields a zero summary,
	// never an error — it just contributes 0.
	if sum, err := usage.Summarize(dir); err == nil {
		d.usage = sum
	}
	// source.json read directly (never store.Open here: the read path must not
	// create layout).
	srcs := readSources(filepath.Join(dir, "source.json"))
	if len(srcs) == 0 {
		return d
	}
	reports := make([]freshness.Report, 0, len(srcs))
	var first gitCacheEntry
	for i, src := range srcs {
		g := s.details.git(src.Path, force)
		if i == 0 {
			first = g
		}
		reports = append(reports, freshness.Evaluate(src, g.head, g.headUnix, now))
	}
	d.fresh = string(freshness.Overall(reports))
	d.reports = reports
	d.source = srcs[0].Path
	d.age = reports[0].AgeSeconds
	// Open-source link bases: repo dir is always usable; a GitHub blob base only
	// when origin is a real GitHub remote. Best-effort — no git / no origin ⇒ no
	// github link, never an error.
	links := &StoreLinks{RepoAbs: srcs[0].Path}
	if first.hasRemote {
		links.GithubBase = githubBase(first.origin, first.branch)
	}
	d.links = links
	return d
}

func readSources(path string) []freshness.Source {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var srcs []freshness.Source
	if json.Unmarshal(data, &srcs) != nil {
		return nil
	}
	return srcs
}

// producerCounts tallies nodes per producer by streaming the ndjson — only
// the metadata.producer field is decoded.
func producerCounts(nodesPath string) map[string]int {
	f, err := os.Open(nodesPath)
	if err != nil {
		return nil
	}
	defer f.Close()
	counts := map[string]int{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<16), 1<<24)
	for sc.Scan() {
		if len(sc.Bytes()) == 0 {
			continue
		}
		var n struct {
			Metadata map[string]string `json:"metadata"`
		}
		if json.Unmarshal(sc.Bytes(), &n) != nil {
			continue
		}
		p := n.Metadata["producer"]
		if p == "" {
			p = "(unknown)"
		}
		counts[p]++
	}
	if len(counts) == 0 {
		return nil
	}
	return counts
}

// configKV is one effective setting with the level that decided it.
type configKV struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Source string `json:"source"` // project|global|default
}

// handleSetup renders the whole extension surface: effective config (both
// levels, source shown), packs per axis, adapters, remote — everything with
// its owning FILE path, because the file stays the source of truth. Pass
// ?path=<repo> for the project-level half; without it the view is global.
func (s *server) handleSetup(w http.ResponseWriter, r *http.Request) {
	gcfg, err := store.LoadGlobalConfig(s.root)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	resp := map[string]any{
		"store_root": s.root,
		"global":     map[string]any{"file": filepath.Join(s.root, "config.json"), "config": gcfg},
	}
	repoPath := r.URL.Query().Get("path")
	var pcfg *project.Config
	if repoPath != "" {
		if fi, err := os.Stat(repoPath); err != nil || !fi.IsDir() {
			jsonError(w, http.StatusBadRequest, "path is not a directory: "+repoPath)
			return
		}
		pcfg, err = project.Load(repoPath)
		if err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		resp["project"] = map[string]any{
			"path":   repoPath,
			"file":   filepath.Join(repoPath, filepath.FromSlash(project.FileName)),
			"config": pcfg,
		}
		if !pcfg.Remote.Empty() {
			// Command strings as committed — env-var NAMES only, never values.
			resp["remote"] = map[string]string{"push": pcfg.Remote.Push, "pull": pcfg.Remote.Pull, "from": project.FileName}
		}
	}

	// Effective config table (project > global > default), source labeled.
	pick := func(proj, glob string) (string, string) {
		if pcfg != nil && proj != "" {
			return proj, "project"
		}
		if glob != "" {
			return glob, "global"
		}
		return "ALL", "default"
	}
	var effective []configKV
	for _, k := range [][3]string{
		{"instructions", cfgStr(pcfg, func(c *project.Config) string { return c.Choice() }), gcfg.Instructions},
		{"skills", cfgStr(pcfg, func(c *project.Config) string { return c.Skills }), gcfg.Skills},
		{"hooks", cfgStr(pcfg, func(c *project.Config) string { return c.Hooks }), gcfg.Hooks},
	} {
		v, src := pick(k[1], k[2])
		effective = append(effective, configKV{Key: k[0], Value: v, Source: src})
	}
	resp["effective"] = effective

	// Axes. Every extension axis lists its discoverable pack files (the file
	// stays the source of truth); core recognizers are noted alongside.
	axes := []map[string]any{}
	packsRepo := repoPath
	if packsRepo == "" {
		packsRepo = s.root // no repo selected: global dirs only
	}
	grammarAxis := map[string]any{"axis": "grammars", "kind": "packs",
		"note": "drop <name>.wasm + <name>.json into ~/ctxoptimize/grammars/ or <repo>/.ctxoptimize/grammars/ (view-only here; build with `ctx-optimize languages add`)"}
	if packs, err := code.LoadPacks(packsRepo); err != nil {
		grammarAxis["error"] = err.Error()
	} else {
		list := []map[string]any{}
		for _, p := range packs {
			list = append(list, map[string]any{
				"name": p.Lang.Name, "exts": p.Lang.Exts,
				"wasm": p.WasmPath, "config": strings.TrimSuffix(p.WasmPath, ".wasm") + ".json",
			})
		}
		grammarAxis["packs"] = list
	}
	axes = append(axes, grammarAxis)
	routeAxis := map[string]any{"axis": "routes", "kind": "packs",
		"core": []string{"fastapi", "flask", "express", "nestjs", "angular",
			"react-router", "vue-router", "openapi", "drupal", "ingress"},
		"note": "core recognizers ship built-in — packs add call-shaped custom frameworks (`ctx-optimize routes add <name|github-url>`)"}
	if packs, err := code.LoadRoutePacks(packsRepo); err != nil {
		routeAxis["error"] = err.Error()
	} else {
		list := []map[string]any{}
		for _, p := range packs {
			list = append(list, map[string]any{"name": p.Name, "rules": len(p.Rules), "file": p.File})
		}
		routeAxis["packs"] = list
	}
	axes = append(axes, routeAxis)
	manifestAxis := map[string]any{"axis": "manifests", "kind": "packs",
		"core": []string{"npm", "maven", "csproj", "sln", "go.mod", "gradle", "k8s"},
		"note": "core recognizers ship built-in — packs add custom structured manifests (`ctx-optimize manifests add <name|github-url>`)"}
	if packs, err := manifests.LoadManifestPacks(packsRepo); err != nil {
		manifestAxis["error"] = err.Error()
	} else {
		list := []map[string]any{}
		for _, p := range packs {
			list = append(list, map[string]any{"name": p.Name, "rules": len(p.Rules), "file": p.File})
		}
		manifestAxis["packs"] = list
	}
	axes = append(axes, manifestAxis)
	adapterAxis := map[string]any{"axis": "adapters", "kind": "scripts",
		"note": "drop .js/.py/.sh into <repo>/.ctxoptimize/adapters/ — dropping the file IS the registration"}
	if repoPath != "" {
		if discovered, err := project.DiscoverAdapters(repoPath); err == nil {
			list := []map[string]string{}
			for _, a := range discovered {
				list = append(list, map[string]string{
					"name": a.Name, "run": a.Run,
					"file": filepath.Join(repoPath, filepath.FromSlash(project.AdaptersDir)),
				})
			}
			for _, a := range declaredAdapters(pcfg) {
				list = append(list, a)
			}
			adapterAxis["adapters"] = list
		}
	}
	axes = append(axes, adapterAxis)
	resp["axes"] = axes
	jsonOK(w, resp)
}

func cfgStr(c *project.Config, get func(*project.Config) string) string {
	if c == nil {
		return ""
	}
	return get(c)
}

func declaredAdapters(pcfg *project.Config) []map[string]string {
	if pcfg == nil {
		return nil
	}
	var out []map[string]string
	for _, a := range pcfg.Adapters {
		out = append(out, map[string]string{"name": a.Name, "run": a.Run, "file": project.FileName})
	}
	return out
}

func (s *server) handleAudit(w http.ResponseWriter, r *http.Request) {
	lines, err := audit.List(s.root)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if lines == nil {
		lines = []audit.Line{}
	}
	jsonOK(w, lines)
}

// ---- mutations ----

func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(v); err != nil {
		jsonError(w, http.StatusBadRequest, "bad json body: "+err.Error())
		return false
	}
	return true
}

func validRepoPath(w http.ResponseWriter, path string) bool {
	if path == "" {
		jsonError(w, http.StatusBadRequest, "path required")
		return false
	}
	if fi, err := os.Stat(path); err != nil || !fi.IsDir() {
		jsonError(w, http.StatusBadRequest, "path is not a directory: "+path)
		return false
	}
	return true
}

// handleOnboardScan previews module discovery — the first onboarding step.
func (s *server) handleOnboardScan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if !decodeBody(w, r, &req) || !validRepoPath(w, req.Path) {
		return
	}
	if s.ops == nil || s.ops.Scan == nil {
		jsonError(w, http.StatusServiceUnavailable, "scan unavailable in this handler")
		return
	}
	res, err := s.ops.Scan(req.Path)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.record("onboard.scan", req.Path, "", "")
	jsonOK(w, res)
}

// streamStart switches the response to a flushed plain-text progress stream.
// Errors after this point ride IN the stream as a final "ERROR: …" line —
// the status code is already committed.
func streamStart(w http.ResponseWriter) io.Writer {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if f, ok := w.(http.Flusher); ok {
		return flushWriter{w, f}
	}
	return w
}

type flushWriter struct {
	w io.Writer
	f http.Flusher
}

func (fw flushWriter) Write(p []byte) (int, error) {
	n, err := fw.w.Write(p)
	fw.f.Flush()
	return n, err
}

// handleOnboardConfirm is `init [--scan --yes --modules a,b] && add .` with
// live progress — the same two verbs a CLI onboarding runs, streamed.
func (s *server) handleOnboardConfirm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path    string   `json:"path"`
		Name    string   `json:"name"`
		Modules []string `json:"modules"`
	}
	if !decodeBody(w, r, &req) || !validRepoPath(w, req.Path) {
		return
	}
	if s.ops == nil || s.ops.OnboardConfirm == nil {
		jsonError(w, http.StatusServiceUnavailable, "onboarding unavailable in this handler")
		return
	}
	cfgFile := filepath.Join(req.Path, filepath.FromSlash(project.FileName))
	before := audit.FileHash(cfgFile)
	out := streamStart(w)
	err := s.ops.OnboardConfirm(req.Path, req.Name, req.Modules, out)
	s.record("onboard.confirm", req.Path, before, audit.FileHash(cfgFile))
	if err != nil {
		fmt.Fprintf(out, "ERROR: %v\n", err)
		return
	}
	fmt.Fprintln(out, "DONE")
}

// handleRepoAdd is the re-gather trigger — `add <path>`, streamed.
func (s *server) handleRepoAdd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if !decodeBody(w, r, &req) || !validRepoPath(w, req.Path) {
		return
	}
	if s.ops == nil || s.ops.Gather == nil {
		jsonError(w, http.StatusServiceUnavailable, "re-gather unavailable in this handler")
		return
	}
	out := streamStart(w)
	err := s.ops.Gather(req.Path, out)
	s.record("repo.add", req.Path, "", "")
	if err != nil {
		fmt.Fprintf(out, "ERROR: %v\n", err)
		return
	}
	fmt.Fprintln(out, "DONE")
}

// handleConfigSet writes one settings key at either level through the same
// validated doors cmdConfig uses (same validators, same Save funcs, same
// loud errors). before/after hashes of the touched file land in the audit.
func (s *server) handleConfigSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Level string `json:"level"` // global|project
		Path  string `json:"path"`  // repo path, required for project
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	v := strings.ToUpper(strings.TrimSpace(req.Value))
	var validate func(string) error
	switch req.Key {
	case "instructions":
		validate = func(v string) error { _, err := project.PointerTargets(v); return err }
	case "skills":
		validate = func(v string) error { _, err := skills.SkillTargets(v); return err }
	case "hooks":
		validate = func(v string) error { _, err := skills.HookPlatforms(v); return err }
	default:
		jsonError(w, http.StatusBadRequest, fmt.Sprintf("unknown config key %q — keys: instructions, skills, hooks", req.Key))
		return
	}
	if err := validate(v); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	switch req.Level {
	case "global":
		file := filepath.Join(s.root, "config.json")
		before := audit.FileHash(file)
		gcfg, err := store.LoadGlobalConfig(s.root)
		if err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		setKey(gcfgFields(gcfg), req.Key, v)
		if err := store.SaveGlobalConfig(s.root, gcfg); err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.record("config.set "+req.Key+"="+v, file, before, audit.FileHash(file))
		jsonOK(w, map[string]string{"key": req.Key, "value": v, "level": "global", "file": file})
	case "project":
		if !validRepoPath(w, req.Path) {
			return
		}
		file := filepath.Join(req.Path, filepath.FromSlash(project.FileName))
		before := audit.FileHash(file)
		pcfg, err := project.Load(req.Path)
		if err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		setKey(pcfgFields(pcfg), req.Key, v)
		if err := project.Save(req.Path, pcfg); err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.record("config.set "+req.Key+"="+v, file, before, audit.FileHash(file))
		jsonOK(w, map[string]string{"key": req.Key, "value": v, "level": "project", "file": file})
	default:
		jsonError(w, http.StatusBadRequest, "level must be global or project")
	}
}

// field maps: one place that knows which struct field a key names.
func gcfgFields(g *store.GlobalConfig) map[string]*string {
	return map[string]*string{"instructions": &g.Instructions, "skills": &g.Skills, "hooks": &g.Hooks}
}

func pcfgFields(p *project.Config) map[string]*string {
	return map[string]*string{"instructions": (*string)(&p.Instructions), "skills": &p.Skills, "hooks": &p.Hooks}
}

func setKey(fields map[string]*string, key, value string) {
	if f, ok := fields[key]; ok {
		*f = value
	}
}

// handlePackAdd installs or scaffolds a routes|manifests pack through the SAME
// door the CLI's `routes add` / `manifests add` verbs use (the injected Ops
// closure calls those cmd funcs). scope=global lands the pack in the machine
// dir; scope=project needs a repo dir and lands it in <repo>/.ctxoptimize/.
// source is a bare name (scaffold a review-me template) or a github/json URL
// (fetch). A bad name/url surfaces the CLI's own loud error.
func (s *server) handlePackAdd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Axis   string `json:"axis"`   // routes|manifests
		Scope  string `json:"scope"`  // project|global
		Path   string `json:"path"`   // repo dir, required when scope=project
		Source string `json:"source"` // pack name or github/json URL
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Axis != "routes" && req.Axis != "manifests" {
		jsonError(w, http.StatusBadRequest, `axis must be "routes" or "manifests"`)
		return
	}
	if strings.TrimSpace(req.Source) == "" {
		jsonError(w, http.StatusBadRequest, "source required — a pack name or a github/json URL")
		return
	}
	global := req.Scope == "global"
	if !global {
		if req.Scope != "project" {
			jsonError(w, http.StatusBadRequest, `scope must be "project" or "global"`)
			return
		}
		if !validRepoPath(w, req.Path) {
			return
		}
	}
	if s.ops == nil || s.ops.AddPack == nil {
		jsonError(w, http.StatusServiceUnavailable, "pack add unavailable in this handler")
		return
	}
	var buf bytes.Buffer
	if err := s.ops.AddPack(req.Axis, req.Path, req.Source, global, &buf); err != nil {
		// The CLI's own loud error — surface it verbatim to the UI.
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.record(req.Axis+".pack.add "+req.Source, req.Path, "", "")
	jsonOK(w, map[string]string{
		"axis": req.Axis, "scope": req.Scope, "source": req.Source,
		"output": strings.TrimSpace(buf.String()),
	})
}

// handleStoreDelete removes one store dir — confirm-gated, sanitized, and
// only ever a dir that actually IS a store (has graph/).
func (s *server) handleStoreDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key     string `json:"key"`
		Confirm bool   `json:"confirm"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	key := store.SanitizeKeyPath(req.Key)
	if key == "" {
		jsonError(w, http.StatusBadRequest, "key required")
		return
	}
	if !req.Confirm {
		jsonError(w, http.StatusBadRequest, "confirm:true required — deletion is permanent")
		return
	}
	// Keep the 404 contract for "no such store" before handing off.
	dir := filepath.Join(s.root, filepath.FromSlash(key))
	if _, err := os.Stat(filepath.Join(dir, "graph")); err != nil {
		jsonError(w, http.StatusNotFound, "no store "+key)
		return
	}
	// store.Delete, not RemoveAll: it refuses the store root and any key that
	// would be rewritten, and it reports what it touched instead of guessing.
	// Nested module stores go WITH the root store — they are the same repo's
	// derived data, and deleting a repo's store while leaving its 33 module
	// stores on disk is a lie by omission (measured on chromium).
	deleted, kept, err := store.Delete(s.root, key, true)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.record("store.delete", deleted, "", "")
	jsonOK(w, map[string]any{"deleted": deleted, "kept_nested": kept})
}

// handleRemote triggers push/pull for a repo path — `remote push|pull`,
// streamed (S3 syncs can take a while).
func (s *server) handleRemote(verb string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Path string `json:"path"`
		}
		if !decodeBody(w, r, &req) || !validRepoPath(w, req.Path) {
			return
		}
		if s.ops == nil || s.ops.RemoteSync == nil {
			jsonError(w, http.StatusServiceUnavailable, "remote sync unavailable in this handler")
			return
		}
		out := streamStart(w)
		err := s.ops.RemoteSync(req.Path, verb, out)
		s.record("remote."+verb, req.Path, "", "")
		if err != nil {
			fmt.Fprintf(out, "ERROR: %v\n", err)
			return
		}
		fmt.Fprintln(out, "DONE")
	}
}
