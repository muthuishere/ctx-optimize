// Package app is the CLI: a deliberately dumb front over the internal
// packages. Hand-rolled dispatch and flags (house style — no cobra), --json
// on every read command, errors to stderr as "ctx-optimize: msg". The binary
// never calls a model, a database, or the network — except the three moments
// the user explicitly invokes: `remote push/pull` against the configured
// URL, `grammar build`'s one-time zig download, and `update`'s release
// check/download. Nothing network-shaped ever runs unasked.
package app

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/analyze"
	"github.com/muthuishere/ctx-optimize/internal/audit"
	"github.com/muthuishere/ctx-optimize/internal/compress"
	"github.com/muthuishere/ctx-optimize/internal/dashboard"
	"github.com/muthuishere/ctx-optimize/internal/export"
	"github.com/muthuishere/ctx-optimize/internal/extract/code"
	"github.com/muthuishere/ctx-optimize/internal/feedback"
	"github.com/muthuishere/ctx-optimize/internal/freshness"
	"github.com/muthuishere/ctx-optimize/internal/grammar"
	"github.com/muthuishere/ctx-optimize/internal/graphfilter"
	"github.com/muthuishere/ctx-optimize/internal/imgshrink"
	"github.com/muthuishere/ctx-optimize/internal/project"
	"github.com/muthuishere/ctx-optimize/internal/projroot"
	"github.com/muthuishere/ctx-optimize/internal/query"
	"github.com/muthuishere/ctx-optimize/internal/scan"
	"github.com/muthuishere/ctx-optimize/internal/schema"
	"github.com/muthuishere/ctx-optimize/internal/selfupdate"
	"github.com/muthuishere/ctx-optimize/internal/skills"
	"github.com/muthuishere/ctx-optimize/internal/sources"
	"github.com/muthuishere/ctx-optimize/internal/store"
	"github.com/muthuishere/ctx-optimize/internal/switches"
	metrics "github.com/muthuishere/ctx-optimize/internal/usage"
	"github.com/muthuishere/ctx-optimize/internal/version"
	"github.com/muthuishere/ctx-optimize/internal/wiki"
)

// Run dispatches args (without argv[0]) and returns the process exit code.
// stdout/stderr are injected so CLI tests capture output hermetically.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	// Main binary carries zero driver imports: real connector dials exec the
	// ctx-optimize-adapters companion. In-process registrations (test stubs,
	// the companion's own build) always win over the bridge.
	sources.ArmExecBridge()
	stderrW = stderr // the one-line "source:" note of a single-key config read
	cmd, rest := args[0], args[1:]
	// `run` (ADR 2026-12-04-compress-at-source): everything after `--` belongs to the wrapped
	// command, so no flag check, help scan or first-run install may look at it.
	if cmd == "run" {
		return cmdRun(rest, stdout, stderr, os.Stdin)
	}
	// A profile may send a lookup to a team server instead (ADR 2026-12-26-query-server).
	rest, code, done := dispatchProfile(cmd, rest, stdout, stderr)
	if done {
		return code
	}
	// A mistyped flag used to be ignored in silence, exit 0 — so
	// `boundaries --sensitve` printed everything while the reader believed they
	// were seeing only secrets. Reject it here, before any work, with the same
	// exit 2 an unknown VERB already returns. See flagcheck.go.
	if ferr := checkFlags(cmd, rest); ferr != nil {
		fmt.Fprintf(stderr, "ctx-optimize: %v\n", ferr)
		return 2
	}
	// `--help` was in the common allowlist and then ignored by every handler, so
	// `install --help` INSTALLED and `uninstall --help` uninstalled. Answer the
	// question here, before dispatch and before autosync, and touch nothing. See
	// wantsHelp in flagcheck.go.
	if wantsHelp(rest) && cmd != "code" { // `code` prints its own, fuller help
		verbHelp(stdout, cmd)
		return 0
	}
	// First run with no skill installed: install it, name every path written,
	// record it so the second run is silent. AFTER the --help check above —
	// `--help` must never trigger an install — and suppressed entirely in CI,
	// off a TTY, or under CTX_OPTIMIZE_NO_AUTO_INSTALL. See firstrun.go
	// (ADR 2026-08-15-skills-on-by-default, D1).
	firstRun(cmd, stdout, stderr)
	// Only after first run, which asks whether stdout is a terminal and so needs the real *os.File.
	switch cmd {
	case "add", "up", "sync", "init": // they gather: a closed stdout must not stop them
		stdout = tolerateClosedStdout(stdout)
	}
	// Lever 3 — lazy autosync (ADR 2026-07-24-lazy-autosync): a read verb on a
	// stale store either resyncs inline (block) or spawns a detached child and
	// answers now (lazy). Config-gated, default off — a no-op unless opted in.
	maybeAutosync(cmd, rest, stderr)
	var err error
	switch cmd {
	case "code": // CLI Code Mode over the read-only verbs (ADR 2026-11-22-code-mode)
		return cmdCode(rest, stdout, stderr)
	case "version", "--version", "-v":
		fmt.Fprintf(stdout, "ctx-optimize %s (%s, %s)\n", version.Version, version.Commit, version.Date)
	case "init":
		err = cmdInit(rest, stdout)
	case "scan":
		err = cmdScan(rest, stdout)
	case "add":
		if err = cmdAdd(rest, stdout, os.Stdin); err == nil {
			autoStoreCap(rest, stdout) // once per invocation, never in a hook or on a read verb
		}
	case "up":
		if err = cmdUp(rest, stdout); err == nil {
			autoStoreCap(rest, stdout)
		}
	case "sync": // resync THIS repo, incremental (levers 1+2). Code+local by
		// default (no dial); --adapters also re-runs adapter scripts; --all also
		// refreshes native sources (dials). ADR 2026-07-24-lazy-autosync D1/D2.
		if err = cmdSync(rest, stdout); err == nil {
			autoStoreCap(rest, stdout)
		}
	case "capture": // one source connector → Batch JSON on stdout, no store write
		err = cmdCapture(rest, stdout)
	case "adapters":
		err = cmdAdapters(rest, stdout)
	case "query", "ask": // `ask` — same verb graphify users reach for
		err = cmdQuery(rest, stdout, stderr)
	case "compress": // deterministic recoverable compression of a large tool output (ADR 2026-11-26)
		err = cmdCompress(rest, stdout, os.Stdin)
	case "read-lines": // exact original lines of a compressed output, never recompressed
		err = cmdReadLines(rest, stdout)
	case "image": // image shrink <file> [--edge N]: a smaller copy for the model (ADR 55)
		err = cmdImage(rest, stdout)
	case "usage": // compression numbers per session (ADR 2026-11-27-session-stats)
		err = cmdUsage(rest, stdout)
	case "search": // cross-OS literal sweep — same RE2 + file set as boundary rules (ADR 2026-08-13)
		err = cmdSearch(rest, stdout)
	case "services": // D5 services registry — the dependency IS the boundary (ADR 2026-08-13)
		err = cmdServices(rest, stdout)
	case "boundaries": // bare = the system-context answer (ADR 2026-08-15); `verify` = hold every rule to its evidence (ADR 2026-08-13)
		err = cmdBoundaries(rest, stdout)
	case "status":
		err = cmdStatus(rest, stdout)
	case "store":
		err = cmdStore(rest, stdout)
	case "__clean": // what the detached size-limit cleaner runs
		err = cmdStoreClean(rest, stdout)
	case "fresh":
		return cmdFresh(rest, stdout, stderr)
	case "save-result":
		err = cmdSaveResult(rest, stdout)
	case "reflect":
		err = cmdReflect(rest, stdout)
	case "path":
		err = cmdPath(rest, stdout)
	case "explain":
		err = cmdExplain(rest, stdout)
	case "card", "node":
		err = cmdCard(rest, stdout)
	case "verify":
		err = cmdVerify(rest, stdout)
	case "affected", "impact":
		err = cmdAffected(rest, stdout, stderr)
	case "change-plan", "plan":
		err = cmdChangePlan(rest, stdout)
	case "hubs":
		err = cmdHubs(rest, stdout, stderr)
	case "drift": // D6 boundary-surface disagreements — EXTRACTED×EXTRACTED findings only (ADR 2026-08-13)
		err = cmdDrift(rest, stdout)
	case "report":
		err = cmdReport(rest, stdout, stderr)
	case "wiki":
		err = cmdWiki(rest, stdout)
	case "merge":
		err = cmdMerge(rest, stdout)
	case "nodes":
		err = cmdNodes(rest, stdout, stderr)
	case "edges":
		err = cmdEdges(rest, stdout, stderr)
	case "deps":
		err = cmdDeps(rest, stdout, stderr)
	case "export":
		err = cmdExport(rest, stdout, stderr)
	case "serve", "dashboard":
		err = cmdServe(rest, stdout)
	case "profile", "profiles":
		err = cmdProfile(rest, stdout)
	case "languages", "grammar": // `grammar` kept as an alias
		err = cmdLanguages(rest, stdout)
	case "routes":
		err = cmdRoutes(rest, stdout)
	case "manifests":
		err = cmdManifests(rest, stdout)
	case "remote":
		err = cmdRemote(rest, stdout)
	case "config":
		err = cmdConfig(rest, stdout)
	case "model":
		err = cmdModel(rest, stdout, stderr)
	case "delegate":
		err = cmdDelegate(rest, stdout, stderr)
	case "log":
		err = cmdLog(rest, stdout)
	case "install":
		err = cmdInstall(rest, stdout)
	case "hook-context":
		if a, on := graphHookGate(rest, os.Stdin); on {
			err = cmdHookContext(a, stdout)
		}
	case "hook": // lifecycle hooks, opt-in via install (ADR 40); never fails the host
		err = cmdHook(rest, stdout, os.Stdin)
	case "update":
		err = cmdUpdate(rest, stdout)
	case "uninstall":
		err = cmdUninstall(rest, stdout)
	case "__autosync": // hidden: the detached child spawned by lazy autosync
		err = cmdAutosyncChild(rest)
	case "__compact": // hidden: the detached child that gzips old saved outputs and log parts
		err = cmdCompact(rest)
	case "help", "-h", "--help":
		usage(stdout)
	default:
		fmt.Fprintf(stderr, "ctx-optimize: unknown command %q\n\n", cmd)
		usage(stderr)
		return 2
	}
	if err != nil {
		fmt.Fprintf(stderr, "ctx-optimize: %v\n", err)
		return 1
	}
	return 0
}

// ---- flag parsing (tiny, dependency-free; house style) ----

type flags struct {
	strs  map[string]string
	bools map[string]bool
	args  []string

	// Set by `install --enable-all` only.
	only        map[string]bool // hosts whose hooks may be written; nil = every host found
	keepAdvisor bool            // never remove the user's advisorModel
}

// hostWanted reports whether this run may write a host's hooks.
func (f *flags) hostWanted(plat string) bool { return f.only == nil || f.only[plat] }

// set stores a string flag, JOINING a repeatable one rather than overwriting.
// The map used to keep only the last value, so
// `--where transport=network.http --where sensitive=true` silently discarded
// the transport condition and answered as if only the second had been asked —
// a plausible answer, which is worse than an error. graphfilter already reads a
// comma as AND, so joining is the semantics the reader already expects; every
// other repeat is rejected up front by checkFlags.
func (f *flags) set(name, val string) {
	if prev, ok := f.strs[name]; ok && repeatableFlags[name] && prev != "" && val != "" {
		f.strs[name] = prev + "," + val
		return
	}
	f.strs[name] = val
}

func parseFlags(args []string) *flags {
	f := &flags{strs: map[string]string{}, bools: map[string]bool{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "--") {
			f.args = append(f.args, a)
			continue
		}
		name := strings.TrimPrefix(a, "--")
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			f.set(name[:eq], name[eq+1:])
			continue
		}
		if i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
			f.set(name, args[i+1])
			i++
		} else {
			f.bools[name] = true
		}
	}
	return f
}

// ambOpts turns --include-ambiguous into the analyze option. Traversal verbs
// exclude AMBIGUOUS edges by default (ADR 2026-07-25-abstain-out-loud); this
// is the door for a caller who has read the abstention and wants the shortlist
// anyway — e.g. a method whose receiver could not be typed
// (ADR 2026-07-25-method-call-resolution), where the fact-only answer is a
// FLOOR. Every verb that honors it marks the widened rows.
func ambOpts(f *flags) []analyze.Option {
	if f.bools["include-ambiguous"] {
		return []analyze.Option{analyze.IncludeAmbiguous()}
	}
	return nil
}

// noWiki resolves whether this gather should skip wiki generation. Precedence,
// most-specific first: --wiki > --no-wiki > the repo's committed `"wiki"` key
// (#9) > the default, which since ADR 2026-07-27-wiki-off-by-default is OFF.
//
// --wiki is the per-run escape hatch that makes the new default reversible
// without editing a config: it forces a wiki even against a committed
// `"wiki": false`. The config is the ROOT's — a module dir almost never has its
// own — so one setting governs the whole repo, which is what "this repo does
// not want a per-file wiki" means.
func noWiki(f *flags, sc *scope) bool {
	if f.bools["wiki"] {
		return false
	}
	if f.bools["no-wiki"] {
		return true
	}
	cfg := sc.cfg
	if cfg == nil {
		var err error
		if cfg, err = project.Load(sc.rootDir); err != nil {
			// An unreadable config cannot opt IN to the wiki; the default
			// governs, and the default is off.
			return true
		}
	}
	return !cfg.WikiEnabled()
}

// resolvePath resolves --path (default cwd) — the module directory that both
// the store key and the repo-level ctx-optimize.json hang off.
func resolvePath(f *flags) (string, error) {
	if p := f.strs["path"]; p != "" {
		return p, nil
	}
	return os.Getwd()
}

// storeLocation resolves --path + --store into the store root and the key of
// the module the question was asked in. It goes through resolveScope, the ONE
// resolution every verb shares (ADR 2026-11-29 A1b): the upward config walk, a
// module's nested key, the linked-worktree key. The key defaults to the repo
// basename (~/ctxoptimize/<repo-name>/); a "name" in config.json overrides it.
func storeLocation(f *flags) (root, key string, err error) {
	sc, err := resolveScope(f)
	if err != nil {
		return "", "", err
	}
	root, err = store.Root(f.strs["store"])
	if err != nil {
		return "", "", err
	}
	return root, sc.storeKey, nil
}

// openStore resolves the store for --path and creates its layout when absent.
// Writers use it; a read verb must use openStoreRO.
func openStore(f *flags) (*store.Store, error) {
	root, key, err := storeLocation(f)
	if err != nil {
		return nil, err
	}
	return store.Open(root, key)
}

// openRead is store.Open for a read verb that already holds the resolved scope:
// same handle, but it never creates the directory.
func openRead(root, key string) (*store.Store, error) { return store.Handle(root, key), nil }

// openStoreRO is openStore for read verbs: it never creates a directory, so
// asking about a path that has no store leaves the store root untouched. The
// handle of a store that does not exist yet reads as empty.
func openStoreRO(f *flags) (*store.Store, error) {
	root, key, err := storeLocation(f)
	if err != nil {
		return nil, err
	}
	return store.Handle(root, key), nil
}

// ---- commands ----

// countingWriter measures bytes served so usage analytics reflect actual
// output volume (est tokens = bytes/4, same heuristic as the query budget).
type countingWriter struct {
	w io.Writer
	n int
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += n
	return n, err
}

// served records one answered read verb into the store's usage metrics.
// Fail-silent by design: analytics never break an answer.
func served(s *store.Store, verb, arg string, hits int, cw *countingWriter, t0 time.Time) {
	if s == nil {
		return
	}
	if fi, err := os.Stat(s.Dir); err != nil || !fi.IsDir() {
		return // a read never creates the store dir it was asked about
	}
	metrics.Record(s.Dir, metrics.Event{
		Verb: verb, Arg: arg, Hits: hits, Bytes: cw.n,
		MS: time.Since(t0).Milliseconds(),
	})
}

// cmdUp is THE front door (ADR 2026-07-16-up-verb, amended): make a usable
// store exist and be current, by whatever means, idempotently —
// docker-compose `up` semantics. Every decision a newcomer would otherwise
// have to make (is this repo even set up? did the team publish a store, or
// do I build one?) is made by the tool:
//
//	no config anywhere            → bootstrap: init (monorepo → --scan --yes) + full gather
//	no store + remote.pull        → run the pull (fall back to gather)
//	no store, no pull             → gather from source (full add)
//	store stale vs git HEAD       → fast re-gather (sync lane)
//	store fresh                   → no-op
//	freshness unknown (no git)    → report present, touch nothing
//
// `init` stays for authors who want control (--scan review,
// --instructions, module curation); `up` reports what it decided so the
// written config stays inspectable.
func cmdUp(args []string, stdout io.Writer) error {
	if err := upCore(args, stdout); err != nil {
		return err
	}
	// Worktree stores whose checkout is gone: say so once, never delete (C2).
	uf := parseFlags(args)
	if sc, err := resolveScope(uf); err == nil {
		if root, rerr := store.Root(uf.strs["store"]); rerr == nil {
			if hint := orphanHint(root, sc.rootKey, sc.rootDir, uf.strs["store"]); hint != "" {
				fmt.Fprint(stdout, hint)
			}
		}
	}
	// The committed usage card follows the binary: refresh the managed block
	// in .ctxoptimize/instructions.md (upgrade-only; user text outside the
	// markers untouched) — one person upgrades + commits, the whole team's
	// agents upgrade. Bootstrap already wrote it via init's Scaffold; this
	// covers the existing-config lanes.
	if sc, err := resolveScope(parseFlags(args)); err == nil && sc.cfg != nil {
		// A hand-written .ctxoptimize/ often carries ONLY config.json; the
		// bootstrap lane that scaffolds the inert templates never runs when a
		// config already exists (ADR 2026-07-19-up-progress-and-scaffold).
		// Fill in what is MISSING — never overwriting anything present, so
		// the brought-in config and any edited sample stay byte-identical.
		// The committed templates name the REPO's store, never a worktree's key.
		repoName := store.SanitizeKey(sc.cfg.Name)
		if repoName == "" {
			if repoName, err = defaultName(sc.rootDir); err != nil {
				return err
			}
		}
		created, err := project.EnsureSamples(sc.rootDir, repoName)
		if err != nil {
			return err
		}
		if len(created) > 0 {
			fmt.Fprintf(stdout, "scaffolded %d missing template file(s) in %s/ — commit them: %s\n",
				len(created), project.Dir, strings.Join(created, ", "))
		}
		// `--instructions NONE` = this run touches no agent-instruction file,
		// the card included.
		skipCard, err := effectiveInstructionsNone(parseFlags(args), sc.cfg)
		if err != nil {
			return err
		}
		changed := false
		if !skipCard {
			if changed, err = project.EnsureInstructions(sc.rootDir); err != nil {
				return err
			}
		}
		if changed {
			fmt.Fprintf(stdout, "%s refreshed — commit it (teammates' agents read it)\n", project.InstructionsFile)
		}
	}
	// Sources are the slow lane, run AFTER whatever the core decided (ADR
	// 2026-07-17): recorded env-var sources re-capture under the 24h TTL
	// rule (--sources=always|never), plus the reconcile report. A repo with
	// no sources declared adds zero cost here.
	return upSources(args, stdout)
}

// effectiveInstructionsNone resolves the instructions choice the way init
// does (flag, else project config, else global) and reports whether it is NONE.
func effectiveInstructionsNone(f *flags, cfg *project.Config) (bool, error) {
	norm := func(v string) string { return strings.TrimSuffix(strings.ToUpper(strings.TrimSpace(v)), ".MD") }
	if v, ok := f.strs["instructions"]; ok {
		return norm(v) == "NONE", nil
	}
	if cfg != nil && cfg.Choice() != "" {
		return norm(cfg.Choice()) == "NONE", nil
	}
	storeRoot, err := store.Root(f.strs["store"])
	if err != nil {
		return false, err
	}
	gcfg, err := store.LoadGlobalConfig(storeRoot)
	if err != nil {
		return false, err
	}
	return norm(gcfg.Instructions) == "NONE", nil
}

func upCore(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	sc, err := resolveScope(f)
	if err != nil {
		return err
	}
	// Bootstrap lane: nothing is set up yet — author the config, then fall
	// through to the gather below (the store is necessarily empty).
	if sc.cfg == nil {
		repoPath, err := resolvePath(f)
		if err != nil {
			return err
		}
		initArgs := []string{"--path", repoPath}
		if st := f.strs["store"]; st != "" {
			initArgs = append(initArgs, "--store", st)
		}
		res, err := scan.Scan(repoPath, scan.Options{})
		if err == nil && len(res.Modules) > 0 {
			fmt.Fprintf(stdout, "no config — bootstrapping as a MULTI-MODULE repo (%d modules found; edit .ctxoptimize/config.json to curate):\n", len(res.Modules))
			initArgs = append(initArgs, "--scan", "--yes")
		} else {
			fmt.Fprintln(stdout, "no config — bootstrapping:")
		}
		if err := cmdInit(initArgs, stdout); err != nil {
			return err
		}
		if sc, err = resolveScope(f); err != nil {
			return err
		}
	}
	storeRoot, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	// Flag pass-through for the gather lanes.
	pass := []string{}
	if p := f.strs["path"]; p != "" {
		pass = append(pass, "--path", p)
	}
	if st := f.strs["store"]; st != "" {
		pass = append(pass, "--store", st)
	}
	if f.bools["force"] {
		pass = append(pass, "--force")
	}
	if j := f.strs["jobs"]; j != "" {
		pass = append(pass, "--jobs", j)
	}
	s, err := store.Open(storeRoot, sc.storeKey)
	if err != nil {
		return err
	}
	nodes, err := s.Nodes()
	if err != nil {
		return err
	}
	// Multi-module root: reconcile the DECLARED module set against what is
	// on disk (ADR 2026-07-19-config-reconciliation). The root store's node
	// count gates nothing here — a broken/empty residual must re-gather the
	// residual, never trigger a full fan-out while populated module stores
	// sit on disk. A module just added to config (committed or not) is
	// simply a missing store and gets gathered on this run.
	if sc.kind == scopeRoot && len(sc.modules) > 0 {
		tasks, err := planTasks(sc.rootDir, sc.rootKey, sc.modules, map[string]bool{})
		if err != nil {
			return err
		}
		var missing []gatherTask
		for _, t := range tasks {
			ts, err := store.Open(storeRoot, t.storeKey)
			if err != nil {
				return err
			}
			tn, err := ts.Nodes()
			if err != nil {
				return err
			}
			if len(tn) == 0 {
				missing = append(missing, t)
			}
		}
		if len(missing) > 0 && len(missing) < len(tasks) {
			fmt.Fprintf(stdout, "up: %d of %d declared stores missing — gathering only those:\n", len(missing), len(tasks))
			for _, t := range missing {
				ts, err := store.Open(storeRoot, t.storeKey)
				if err != nil {
					return err
				}
				fmt.Fprintf(stdout, "== %s\n", t.label)
				if err := gatherInto(ts, t.base, t.dirs, t.excludes, f.bools["force"], f.bools["no-adapters"], noWiki(f, sc), stdout,
					&gatherCtx{storeRoot: storeRoot, storeKey: t.storeKey, residual: t.residual, view: newCheckoutView(sc.rootDir)}); err != nil {
					return err
				}
			}
			if err := writeNavigator(sc, storeRoot, tasks, stdout); err != nil {
				return err
			}
			fmt.Fprintln(stdout, "up: store ready — missing modules gathered")
			return nil
		}
		// All missing → the bootstrap lane below (pull, else full gather).
		// None missing → the freshness lane below. Both key off the ROOT
		// store here only because reconcile proved it representative.
		if len(missing) == len(tasks) {
			nodes = nil
		}
	}
	if len(nodes) == 0 {
		pc, err := project.Load(sc.rootDir)
		if err != nil {
			return err
		}
		pull := pc.RemoteCommand("pull")
		reuseFirst := false
		if pull != "" && hasReuseSource(storeRoot, sc.rootKey, sc.rootDir) {
			// A pulled graph describes the team's checkout, not this worktree's;
			// a sibling store of the same repo is seeded from by the gather below.
			fmt.Fprintln(stdout, "linked worktree with a sibling store — reusing it instead of pulling the team's graph")
			pull, reuseFirst = "", true
		}
		if pull != "" {
			fmt.Fprintln(stdout, "no local store — pulling the team's prebuilt graph:")
			if err := runSyncCommand("pull", pull, sc, storeRoot, stdout); err != nil {
				fmt.Fprintf(stdout, "pull failed (%v) — gathering from source instead\n", err)
			} else if pulled, err := s.Nodes(); err == nil && len(pulled) > 0 {
				fmt.Fprintln(stdout, "up: store ready (pulled)")
				return nil
			} else {
				fmt.Fprintln(stdout, "pull landed no store content — gathering from source instead")
			}
		} else if !reuseFirst {
			fmt.Fprintln(stdout, "no local store and no remote.pull declared — gathering from source:")
		}
		if err := cmdAdd(append(pass, "."), stdout, strings.NewReader("")); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "up: store ready — try: ctx-optimize query \"<2-4 terms>\"")
		return nil
	}
	reports, overall := freshnessReports(s, sc.rootDir)
	switch overall {
	case freshness.Fresh:
		fmt.Fprintln(stdout, "up: store ready — up to date with git HEAD")
		return nil
	case freshness.Unknown:
		fmt.Fprintf(stdout, "up: store present (%d nodes; freshness unknown — no git provenance). `ctx-optimize sync` to force a refresh\n", len(nodes))
		return nil
	}
	// A PARTIAL store must be retried in FULL. The fast path skips adapter
	// scripts, and if an adapter is what failed, skipping it would make the
	// re-gather "succeed" with the adapter's data still missing — clearing the
	// partial marker and reporting fresh. That would be worse than the bug this
	// state exists to expose.
	addArgs := append(pass, ".")
	foreignStore := false
	for _, r := range reports {
		if r.Foreign != "" {
			foreignStore = true
		}
	}
	if foreignStore {
		// Not this tree's graph: a fast re-gather would run into the shrink
		// guard (the store may be much bigger or smaller than this checkout) and
		// skip adapters. Take the full lane, forced, as Partial takes the full
		// one, and drop the foreign records.
		fmt.Fprintf(stdout, "store was gathered from another checkout (%s) — full re-gather from this one, adapters INCLUDED:\n", reports[0].Foreign)
		addArgs = append(addArgs, "--force")
	} else if overall == freshness.Partial {
		fmt.Fprintf(stdout, "store is incomplete (%s) — full re-gather, adapters INCLUDED:\n", freshnessLine(reports, overall, false))
	} else {
		fmt.Fprintf(stdout, "store is stale (%s) — fast re-gather, adapter scripts skipped:\n", freshnessLine(reports, overall, false))
		addArgs = append(addArgs, "--no-adapters")
	}
	if err := cmdAdd(addArgs, stdout, strings.NewReader("")); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "up: store refreshed")
	return nil
}

func cmdInit(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	path, err := resolvePath(f)
	if err != nil {
		return err
	}
	// Adoption rule: plain init inside a dir an ancestor root already
	// declares as a module joins that root's world (child config with
	// module_of, mirrored store) — never a shadow store keyed by basename.
	if !f.bools["scan"] {
		if adopted, err := adoptIfDeclaredModule(f, path, stdout); err != nil || adopted {
			return err
		}
	}
	// Clone case: the repo already carries a COMMITTED config.json with a
	// remote.pull command, and nothing is on disk yet. Authoring already
	// happened — init has no job here; `up` is the get-me-a-store verb
	// (pull, with a gather fallback). Redirect instead of silently
	// rebuilding. `--force` skips this for a local rebuild.
	if !f.bools["scan"] && !f.bools["force"] {
		if _, statErr := os.Stat(filepath.Join(path, filepath.FromSlash(project.FileName))); statErr == nil {
			cfg, err := project.Load(path)
			if err != nil {
				return err
			}
			if cfg.RemoteCommand("pull") != "" {
				if s, err := openStore(f); err == nil {
					if nodes, err := s.Nodes(); err == nil && len(nodes) == 0 {
						fmt.Fprintln(stdout, "already configured (remote.pull declared) with no local store — nothing to init.\nthe repo declares commands that up runs, so an agent must not run it: ask the user to run: ctx-optimize up   (pulls the team's prebuilt graph; falls back to a local gather)")
						return nil
					}
				}
			}
		}
	}
	// Scaffold the committable .ctxoptimize/ (config.json + adapters/ with an
	// inert template) before opening the store, so the store key can honor a
	// pre-existing "name".
	name, err := defaultName(path)
	if err != nil {
		return err
	}
	if err := project.Scaffold(path, name); err != nil {
		return err
	}
	if f.bools["scan"] {
		if err := initScan(f, path, stdout); err != nil {
			return err
		}
	}
	// Re-load: init --scan may just have written modules[] — the pointer
	// block and the store key both follow the final config.
	cfg, err := project.Load(path)
	if err != nil {
		return err
	}
	if cfg.Name != "" {
		name = store.SanitizeKey(cfg.Name)
	}
	// Which instruction files to touch: project setting first (committed,
	// team-pinned), then the machine-global config, then ALL.
	storeRoot, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	gcfg, err := store.LoadGlobalConfig(storeRoot)
	if err != nil {
		return err
	}
	instr := cfg.Choice()
	if instr == "" {
		instr = gcfg.Instructions
	}
	// --instructions CLAUDE|AGENTS|ALL|NONE overrides for this init AND
	// persists into the project config (committed), so the choice sticks —
	// accepted loosely ("agents.md" → AGENTS) but validated loudly: a typo
	// must never silently fall back to writing both files.
	if v, ok := f.strs["instructions"]; ok {
		norm := strings.TrimSuffix(strings.ToUpper(strings.TrimSpace(v)), ".MD")
		if _, err := project.PointerTargets(norm); err != nil {
			return fmt.Errorf("--instructions %q: want CLAUDE, AGENTS, ALL, or NONE (agents.md/claude.md accepted)", v)
		}
		instr = norm
		if cfg.Choice() != norm {
			cfg.Instructions = project.InstructionsChoice(norm)
			if err := project.Save(path, cfg); err != nil {
				return err
			}
		}
	}
	targets, err := project.PointerTargetsFor(path, instr)
	if err != nil {
		return err
	}
	pointed, err := project.EnsureAgentPointer(path, name, len(cfg.Modules), targets)
	if err != nil {
		return err
	}
	s, err := openStore(f)
	if err != nil {
		return err
	}
	if _, err := s.UpdateManifest(); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "store ready: %s\n%s/ scaffolded — commit it (config.json + instructions.md + adapters/)\n", s.Dir, project.Dir)
	// The scaffolded .ctxoptimize/.gitignore covers .env* going forward, but
	// a file committed BEFORE the ignore stays tracked (the index wins) —
	// detect and say so loudly.
	warnTrackedEnv(path, stdout)
	if len(pointed) > 0 {
		fmt.Fprintf(stdout, "agent pointer written to %s — commit these too; they make agent CLIs use the store unprompted\n", strings.Join(pointed, " + "))
	} else if len(targets) == 0 {
		fmt.Fprintln(stdout, "instructions = NONE — no CLAUDE.md/AGENTS.md touched")
	} else {
		// Re-init with identical content: say so explicitly — the files were
		// NOT rewritten (mtime untouched), which is the idempotency promise.
		fmt.Fprintf(stdout, "agent pointer already current in %s — nothing rewritten\n", strings.Join(targets, " + "))
	}
	return nil
}

// orAll renders an empty settings choice as its default for messages.
func orAll(v string) string {
	if v == "" {
		return "ALL"
	}
	return v
}

// cmdConfig gets/sets settings at two levels, git-style: machine-global
// (~/ctxoptimize/config.json, the default) and per-project with --project
// (.ctxoptimize/config.json, committable — a team can pin a repo's
// behavior). Project overrides global. Keys are flat artifact nouns, values
// name who gets the artifact:
//
//	instructions = CLAUDE | AGENTS | ALL | NONE  (files init writes)
//	skills       = CLAUDE | AGENTS | ALL         (dirs install --skills writes)
//	hooks        = CLAUDE | AGENTS | ALL | NONE  (platform hook files install writes)
//
// Meant to be scripted (an npm install step can run
// `ctx-optimize config instructions CLAUDE`).
func cmdConfig(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	storeRoot, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	gcfg, err := store.LoadGlobalConfig(storeRoot)
	if err != nil {
		return err
	}
	for _, w := range store.ConfigWarnings(storeRoot) {
		fmt.Fprintln(stderrW, "warning: "+w)
	}
	if len(f.args) > 0 && f.args[0] == outputDelegateWord { // machine-wide: no project scope to resolve
		return configOutputDelegate(f, storeRoot, stdout)
	}
	if err := refuseHelperFlags(f); err != nil {
		return err
	}
	// Nearest project config, git-style upward walk from --path/cwd.
	sc, err := resolveScope(f)
	if err != nil {
		return err
	}
	// A project may turn on output delegation, audit or shunt only when the global says on.
	if st := switches.Load(storeRoot, sc.rootDir); len(st.Ignored) > 0 {
		for _, k := range st.Ignored {
			fmt.Fprintf(stderrW, "warning: %s\n", st.IgnoredNote(k))
		}
	}
	pcfg := sc.cfg
	if pcfg == nil {
		pcfg = &project.Config{}
		// A --project write with no project config yet goes to the repo root (the git
		// checkout top), never to the subdirectory the command happened to run in
		// (ADR 2026-12-06-config-scope, 7). Reads are unaffected.
		if f.bools["project"] {
			sc.rootDir = projroot.WriteRoot(sc.dir)
		}
	}
	type key struct {
		validate func(string) error
		glob     *string
		proj     *string
	}
	keys := map[string]key{
		"instructions": {
			validate: func(v string) error { _, err := project.PointerTargets(v); return err },
			glob:     &gcfg.Instructions, proj: (*string)(&pcfg.Instructions),
		},
		"skills": {
			validate: func(v string) error { _, err := skills.SkillTargets(v); return err },
			glob:     &gcfg.Skills, proj: &pcfg.Skills,
		},
		"hooks": {
			validate: func(v string) error { _, err := skills.HookPlatforms(v); return err },
			glob:     &gcfg.Hooks, proj: &pcfg.Hooks,
		},
	}
	keyNames := []string{"instructions", "skills", "hooks"}
	toProject := f.bools["project"]
	if f.bools["project"] && f.bools["global"] {
		return fmt.Errorf("--project and --global are mutually exclusive — pick one (default is --global)")
	}
	effective := func(k key) (string, string) { // value, source
		if *k.proj != "" {
			// The opt-out sentinel is an in-memory detail: show plain false.
			if project.InstructionsChoice(*k.proj) == project.InstructionsOff {
				return "false", "project"
			}
			return *k.proj, "project"
		}
		if *k.glob != "" {
			return *k.glob, "global"
		}
		return "ALL", "default"
	}
	// compress.* are numeric tuning knobs for `compress` (ADR 2026-11-26),
	// global only; they live beside the enumerated keys but are not enumerated.
	if len(f.args) >= 1 && strings.HasPrefix(f.args[0], "compress.") {
		// --project never writes the global file, and a read shows the effective value
		// and its source (ADR 2026-12-06-config-scope, 9). A flagless global write keeps its form.
		if word := tuningWordForDotted(f.args[0]); word != "" && (toProject || len(f.args) == 1) {
			return configTuning(f, append([]string{word}, f.args[1:]...), f.args[0], storeRoot, gcfg, sc, pcfg, toProject, stdout)
		}
		if toProject {
			return fmt.Errorf("unknown compress key %q for --project — see: ctx-optimize config input-compress", f.args[0])
		}
		file := filepath.Join(storeRoot, "config.json")
		before := audit.FileHash(file)
		if err := configCompress(f.args, gcfg, storeRoot, stdout); err != nil {
			return err
		}
		if len(f.args) >= 2 { // a set: every mutation door logs (ADR 53 decision 1)
			audit.Append(storeRoot, audit.Line{Actor: "cli",
				Action: "config.set " + f.args[0] + "=" + f.args[1], Target: file,
				BeforeHash: before, AfterHash: audit.FileHash(file)})
		}
		return nil
	}
	if len(f.args) >= 1 && f.args[0] == "graph-injection" { // the spoken word for graph_injection
		f.args[0] = switches.GraphInjection
	}
	if len(f.args) >= 1 && f.args[0] == "external-worker" { // the spoken word for output_delegation
		f.args[0] = switches.OutputDelegation
	}
	if len(f.args) >= 1 && (f.args[0] == "autosync" || f.args[0] == "wiki") {
		return configScopeKey(f, storeRoot, gcfg, sc, pcfg, toProject, stdout)
	}
	if len(f.args) >= 1 && isStoreWord(f.args[0]) {
		return configStoreVerb(f, storeRoot, gcfg, toProject, stdout)
	}
	if len(f.args) >= 1 && f.args[0] == "input-compress" {
		return configCompressVerb(f, storeRoot, gcfg, sc, pcfg, toProject, stdout)
	}
	if len(f.args) >= 1 && switches.IsKey(f.args[0]) {
		if err := configSwitch(f, storeRoot, gcfg, sc, pcfg, toProject, stdout); err != nil {
			return err
		}
		if len(f.args) >= 2 {
			v, _ := switches.Normalize(f.args[1])
			switch f.args[0] {
			case switches.OutputDelegation, switches.CompressAudit, switches.GraphInjection:
			case switches.Shunt: // the gate hook installs only from a global on
				if v == "on" {
					return afterShuntMode(f, "compress.shunt_mode", "route", storeRoot, toProject, stdout)
				}
			default:
				return afterSwitchSet(f, storeRoot, v, toProject, stdout)
			}
		}
		return nil
	}
	switch len(f.args) {
	case 0: // list
		for _, name := range keyNames {
			v, src := effective(keys[name])
			if src == "default" {
				fmt.Fprintf(stdout, "%s = %s\n", name, v)
			} else {
				fmt.Fprintf(stdout, "%s = %s  (%s)\n", name, v, src)
			}
		}
		printSwitches(stdout, switches.Load(storeRoot, sc.rootDir))
		printScopeKeys(stdout, gcfg, pcfg)
		if l, err := storeLimit(storeRoot, gcfg); err != nil {
			fmt.Fprintf(stdout, "store-max = %s  (%v)\n", gcfg.StoreMax, err)
		} else {
			fmt.Fprintf(stdout, "store-max = %s  (%s)\nstore-max-mb = %d\n", humanBytes(l.bytes), l.desc, l.bytes>>20)
		}
		fmt.Fprintf(stdout, "store-auto-prune = %s\n", map[bool]string{true: "on", false: "off"}[storeAutoPruneOn(gcfg)])
		fmt.Fprintf(stdout, "global: %s\n", filepath.Join(storeRoot, "config.json"))
		if sc.cfg != nil {
			fmt.Fprintf(stdout, "project: %s\n", filepath.Join(sc.rootDir, filepath.FromSlash(project.FileName)))
		} else {
			fmt.Fprintf(stdout, "project: none found (a --project write goes to %s)\n", filepath.Join(projroot.WriteRoot(sc.dir), filepath.FromSlash(project.FileName)))
		}
		return nil
	case 1, 2:
		k, ok := keys[f.args[0]]
		if !ok {
			return fmt.Errorf("unknown config key %q — keys: %s, %s", f.args[0], strings.Join(keyNames, ", "), switchKeyList())
		}
		if len(f.args) == 1 {
			v, _ := effective(k)
			fmt.Fprintln(stdout, v)
			return nil
		}
		v := strings.ToUpper(strings.TrimSpace(f.args[1]))
		// `config instructions false --project` = the card opt-out (project only).
		cardOff := f.args[0] == "instructions" && strings.EqualFold(strings.TrimSpace(f.args[1]), "false")
		if cardOff {
			if !toProject {
				return fmt.Errorf("instructions false is a per-repo opt-out: add --project")
			}
			v = "false"
		} else if err := k.validate(v); err != nil {
			return err
		}
		if toProject {
			file := filepath.Join(sc.rootDir, filepath.FromSlash(project.FileName))
			before := audit.FileHash(file)
			if cardOff {
				*k.proj = string(project.InstructionsOff)
			} else {
				*k.proj = v
			}
			if err := project.Save(sc.rootDir, pcfg); err != nil {
				return err
			}
			// Same writer the dashboard uses: every mutation door logs.
			audit.Append(storeRoot, audit.Line{Actor: "cli",
				Action: "config.set " + f.args[0] + "=" + v, Target: file,
				BeforeHash: before, AfterHash: audit.FileHash(file)})
			fmt.Fprintf(stdout, "%s = %s  (project: %s — commit it)\n", f.args[0], v, file)
			return nil
		}
		file := filepath.Join(storeRoot, "config.json")
		before := audit.FileHash(file)
		*k.glob = v
		if err := store.SaveGlobalConfig(storeRoot, gcfg); err != nil {
			return err
		}
		audit.Append(storeRoot, audit.Line{Actor: "cli",
			Action: "config.set " + f.args[0] + "=" + v, Target: file,
			BeforeHash: before, AfterHash: audit.FileHash(file)})
		fmt.Fprintf(stdout, "%s = %s\n", f.args[0], v)
		return nil
	}
	return fmt.Errorf("usage: config [<key> [<value>]] [--project] — keys: %s, %s", strings.Join(keyNames, ", "), switchKeyList())
}

// cmdAdd is both the built-in producer runner (`add <path>`) and the
// universal door (`add --json -` / `add --json file`): every adapter in the
// world enters here, strictly validated.
// rebuildDrop deletes the store(s) this add is about to write, so the gather
// starts from nothing. Multi-module: every planned module store plus the root
// residual, because a retired producer can be in any of them.
//
// Missing stores are not an error — "rebuild" on a fresh checkout is just
// "gather". Anything that IS deleted is audited, exactly like `store delete`.
func rebuildDrop(f *flags, storeRoot string, sc *scope, stdout io.Writer) error {
	// Reuse the SAME plan the gather will use, so rebuild can never drop a key
	// the gather won't rewrite (or miss one it will).
	keys := []string{sc.storeKey, sc.rootKey}
	if tasks, terr := planTasks(sc.rootDir, sc.rootKey, sc.modules, map[string]bool{}); terr == nil {
		for _, t := range tasks {
			keys = append(keys, t.storeKey)
		}
	}
	seen := map[string]bool{}
	for _, key := range keys {
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		deleted, kept, err := store.Delete(storeRoot, key, false)
		if err != nil {
			// No store yet (or not a store): nothing to rebuild from.
			continue
		}
		_ = audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "store.rebuild", Target: deleted})
		fmt.Fprintf(stdout, "rebuild: dropped store %q\n", deleted)
		for _, k := range kept {
			fmt.Fprintf(stdout, "rebuild: kept nested module store %s (rebuilt by its own task)\n", k)
		}
	}
	return nil
}

func cmdAdd(args []string, stdout io.Writer, stdin io.Reader) error {
	f := parseFlags(args)
	// Source lane (ADR 2026-07-17, H2): a var-name-shaped positional
	// (^[A-Z_][A-Z0-9_]*$) is a SOURCE — resolve the env var, dial its URL,
	// capture, merge, record. Anything else keeps today's dir semantics.
	if _, jsonDoor := f.strs["json"]; !jsonDoor && !f.bools["json"] &&
		len(f.args) == 1 && sources.IsEnvName(f.args[0]) {
		return cmdAddSource(f, f.args[0], stdout)
	}
	// A positional target IS the module: `add ~/other-repo` must open
	// other-repo's store, never Replace the cwd's graph with foreign code.
	if f.strs["path"] == "" && len(f.args) > 0 {
		f.strs["path"] = f.args[0]
	}
	sc, err := resolveScope(f)
	if err != nil {
		return err
	}
	storeRoot, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	// --rebuild: drop the store first, then gather into an empty one. The
	// blunt instrument for "resync from scratch". It exists because Replace is
	// producer-scoped, so a RETIRED producer's nodes survive every incremental
	// gather; the reconcile in gatherInto reports those and prunes them on a
	// complete --force run, and this is the guaranteed version for when you
	// would rather not reason about it.
	//
	// Nested module stores are KEPT (store.Delete's default) — rebuilding a
	// monorepo root must not silently destroy its modules' stores; each module
	// is rebuilt by its own task in the same run.
	if f.bools["rebuild"] {
		if err := rebuildDrop(f, storeRoot, sc, stdout); err != nil {
			return err
		}
	}

	// The --json door UPSERTS (a one-off pipe may be partial); the gather
	// path below REPLACES per producer (a re-gather is that producer's whole
	// truth — deleted sources leave the graph, shrink-guarded by --force).
	// The door targets the SCOPE's store: piped from a module dir, the batch
	// lands in that module's mirrored store.
	if src, ok := f.strs["json"]; ok || f.bools["json"] {
		s, err := store.Open(storeRoot, sc.storeKey)
		if err != nil {
			return err
		}
		var data []byte
		if !ok || src == "-" {
			data, err = io.ReadAll(stdin)
		} else {
			data, err = os.ReadFile(src)
		}
		if err != nil {
			return fmt.Errorf("read batch: %w", err)
		}
		var b schema.Batch
		if err := json.Unmarshal(data, &b); err != nil {
			return fmt.Errorf("parse batch json: %w", err)
		}
		s, release, err := s.Hold()
		if err != nil {
			return err
		}
		defer release()
		n, e, err := s.Merge(&b) // Merge validates — the door fails closed
		if err != nil {
			return err
		}
		pages, err := wiki.Generate(s) // wiki-by-default: every add refreshes it
		if err != nil {
			return err
		}
		if _, err := s.UpdateManifest(); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "added %d nodes, %d edges → %s\n", n, e, s.Dir)
		fmt.Fprintf(stdout, "wiki: %d pages → %s\n", pages, filepath.Join(s.Dir, "wiki"))
		return nil
	}

	// Multi-module root: fan out (one worker per module, navigator refresh).
	if sc.kind == scopeRoot && len(sc.modules) > 0 {
		return runMultiAdd(sc, f, stdout)
	}

	// Module scope: gather the WHOLE module dir (asking from a subdir still
	// refreshes the module, not a shadow store keyed by the subdir).
	// Single scope: gather the config's dir (or the asked dir when no config
	// exists anywhere — today's behavior).
	// base is the rel-path root for node IDs; dirs are the folders to walk.
	// A multi-path module (ADR 2026-07-14) gathers ALL its scattered dirs
	// into the one store, base==rootDir; a single-path module or single repo
	// gathers one dir.
	base := sc.rootDir
	dirs := []string{sc.rootDir}
	if sc.kind == scopeModule && sc.mod != nil && sc.mod.Multi() {
		dirs = nil
		for _, p := range sc.mod.Dirs() {
			dirs = append(dirs, filepath.Join(sc.rootDir, filepath.FromSlash(p)))
		}
	} else if sc.kind == scopeModule {
		base = filepath.Join(sc.rootDir, filepath.FromSlash(sc.modulePath))
		dirs = []string{base}
	}
	s, err := store.Open(storeRoot, sc.storeKey)
	if err != nil {
		return err
	}
	if err := gatherInto(s, base, dirs, nil, f.bools["force"], f.bools["no-adapters"], noWiki(f, sc), stdout,
		&gatherCtx{storeRoot: storeRoot, storeKey: sc.storeKey, view: newCheckoutView(sc.rootDir)}); err != nil {
		return err
	}
	if sc.kind == scopeModule {
		if err := refreshNavigatorEntry(sc, storeRoot); err != nil {
			return err
		}
	}
	return nil
}

// cmdSync is the resync verb (ADR 2026-07-24-lazy-autosync, D1): bring THIS
// repo's store current with its code, incrementally (rides levers 1+2 — a
// 0-change resync short-circuits in ~ms). It takes NO path — `add <path>` is the
// verb for another repo. Scope of the refresh:
//
//	sync              code + local producers (markdown/manifests/git/deplink) — NO dial
//	sync --adapters   the above + re-run the repo's adapter scripts
//	sync --all        the above + refresh native sources (DIALS DB/bucket/queue schemas)
//
// The default never runs a script or touches the network; --adapters/--all are
// explicit operator choices. (Lever-3 auto-sync always uses the plain, code-only
// path — never --adapters/--all.)
func cmdSync(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	if len(f.args) > 0 {
		return fmt.Errorf("sync takes no path — it always resyncs the repo you're in (use `add <path>` for another repo)")
	}
	all := f.bools["all"]
	// Prepend "." so a trailing bool flag (e.g. `sync --adapters`) can't swallow
	// it as a value; forward the caller's flags (--path/--store/--force) as-is.
	addArgs := append([]string{"."}, args...)
	if !all && !f.bools["adapters"] {
		addArgs = append(addArgs, "--no-adapters")
	}
	if err := cmdAdd(addArgs, stdout, os.Stdin); err != nil {
		return err
	}
	if all {
		// Full refresh: dial native sources too (the same lane `up` runs),
		// forced past the 24h TTL since --all is an explicit ask.
		srcArgs := append([]string{"--sources", "always"}, args...)
		if err := upSources(srcArgs, stdout); err != nil {
			return err
		}
	}
	return nil
}

// runAdapter executes a declared adapter command (cwd = the repo) and parses
// its stdout as a schema.Batch. The command is user-committed config — same
// trust model as npm scripts or a Taskfile.
func runAdapter(repo string, a project.Adapter) (*schema.Batch, error) {
	if a.Name == "" || a.Run == "" {
		return nil, fmt.Errorf("needs both name and run")
	}
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/c", a.Run)
	} else {
		cmd = exec.Command("sh", "-c", a.Run)
	}
	cmd.Dir = repo
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%w\n%s", err, strings.TrimSpace(errb.String()))
	}
	var b schema.Batch
	if err := json.Unmarshal(out.Bytes(), &b); err != nil {
		return nil, fmt.Errorf("stdout is not a batch: %w", err)
	}
	return &b, nil
}

// cmdAdapters is the slow lane split out of the gather: `sync` skips adapter
// scripts, this verb runs them on demand (all, or one by name). Replace stays
// producer-scoped, so running one adapter never disturbs the code graph.
func cmdAdapters(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	sub := "list"
	if len(f.args) > 0 {
		sub = f.args[0]
	}
	sc, err := resolveScope(f)
	if err != nil {
		return err
	}
	base := sc.rootDir
	adapters, err := repoAdapters(base)
	if err != nil {
		return err
	}
	switch sub {
	case "list":
		if len(adapters) == 0 {
			fmt.Fprintln(stdout, "no adapters — drop .js/.py/.sh scripts in .ctxoptimize/adapters/ (see example.js.sample)")
		}
		for _, a := range adapters {
			fmt.Fprintf(stdout, "%s\t%s\n", a.Name, a.Run)
		}
		// Native sources ride the same catalog: recorded entries + the
		// scheme set the built-in connectors route.
		pc, err := project.Load(sc.rootDir)
		if err != nil {
			return err
		}
		listSources(pc, stdout)
		return nil
	case "help": // setup card, generated from the connector's own Params()
		if len(f.args) < 2 {
			return fmt.Errorf("usage: ctx-optimize adapters help <scheme> — schemes: %s", strings.Join(sources.SupportedSchemes(), " "))
		}
		card, err := sources.HelpCard(f.args[1])
		if err != nil {
			return err
		}
		fmt.Fprint(stdout, card)
		return nil
	case "run":
		name := ""
		if len(f.args) > 1 {
			name = f.args[1]
		}
		storeRoot, err := store.Root(f.strs["store"])
		if err != nil {
			return err
		}
		s, err := store.Open(storeRoot, sc.storeKey)
		if err != nil {
			return err
		}
		ran := 0
		for _, a := range adapters {
			if name != "" && a.Name != name {
				continue
			}
			ab, err := runAdapter(base, a)
			if err != nil {
				return fmt.Errorf("adapter %s: %w", a.Name, err)
			}
			if _, _, err := s.Replace(ab, f.bools["force"]); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "adapter %s: %d nodes, %d edges\n", a.Name, len(ab.Nodes), len(ab.Edges))
			ran++
		}
		if ran == 0 {
			if name != "" {
				return fmt.Errorf("no adapter named %q — `ctx-optimize adapters list` shows what exists", name)
			}
			fmt.Fprintln(stdout, "no adapters — drop .js/.py/.sh scripts in .ctxoptimize/adapters/ (see example.js.sample)")
			return nil
		}
		s, release, err := s.Hold()
		if err != nil {
			return err
		}
		defer release()
		pages, err := wiki.Generate(s)
		if err != nil {
			return err
		}
		if _, err := s.UpdateManifest(); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "wiki: %d pages → %s\n", pages, filepath.Join(s.Dir, "wiki"))
		return nil
	}
	return fmt.Errorf("usage: ctx-optimize adapters <list | run [name] | help <scheme>>")
}

func cmdQuery(args []string, stdout, stderr io.Writer) error {
	f := parseFlags(args)
	if len(f.args) == 0 {
		return fmt.Errorf("usage: ctx-optimize query \"<question>\" [--budget N] [--json] [--modules all|a,b] [--root] [--include-content]")
	}
	sc, err := resolveScope(f)
	if err != nil {
		return err
	}
	storeRoot, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	budget := 2000
	if v, ok := f.strs["budget"]; ok {
		if b, err := strconv.Atoi(v); err == nil {
			budget = b
		}
	}
	q := strings.Join(f.args, " ")
	t0 := time.Now()
	cw := &countingWriter{w: stdout}
	includeContent := f.bools["include-content"]

	// Single scope: today's behavior, byte-identical unless --include-content.
	if sc.kind == scopeSingle {
		s, err := openRead(storeRoot, sc.storeKey)
		if err != nil {
			return err
		}
		var qd *discloser
		res, ok := queryIndexed(f, sc, storeRoot, nil, q, budget)
		if !ok {
			nodes, edges, err := loadStore(sc, s)
			if err != nil {
				return err
			}
			edgesBefore := len(edges)
			if nodes, edges, qd, err = narrowQuery(f, nodes, edges); err != nil {
				return err
			}
			res = query.RunIndexed(nodes, edges, neighborsFor(s, edgesBefore, len(edges)), q, budget)
		}
		if includeContent {
			hydrateHits(res.Hits, bodyRootFor(sc))
		}
		defer func() { served(s, "query", q, len(res.Hits), cw, t0) }()
		disc := qd.explain(len(res.Hits) == 0)
		if f.bools["json"] {
			emitDisclosure(stderr, disc)
			return emit(cw, res)
		}
		fmt.Fprint(cw, query.Render(res))
		fmt.Fprint(cw, disc.Block())
		return nil
	}

	// Module scope: innermost first — the module's own store; zero hits (or
	// --root) escalates to root federation. Every block labels its scope.
	if sc.kind == scopeModule && !f.bools["root"] {
		s, err := openRead(storeRoot, sc.storeKey)
		if err != nil {
			return err
		}
		res, ok := queryIndexed(f, sc, storeRoot, nil, q, budget)
		if !ok {
			nodes, edges, err := loadStore(sc, s)
			if err != nil {
				return err
			}
			if nodes, edges, _, err = narrowQuery(f, nodes, edges); err != nil {
				return err
			}
			res = query.Run(nodes, edges, q, budget)
		}
		if len(res.Hits) > 0 {
			if includeContent {
				hydrateHits(res.Hits, bodyRootFor(sc))
			}
			defer func() { served(s, "query", q, len(res.Hits), cw, t0) }()
			if f.bools["json"] {
				return emit(cw, map[string]any{"scope": sc.moduleName, "result": res})
			}
			fmt.Fprintf(cw, "[%s]\n", sc.moduleName)
			fmt.Fprint(cw, query.Render(res))
			return nil
		}
		// --json owns stdout: the banner must not precede the one JSON object
		// (it made `query --json` unparseable and Code Mode's ops.ctx.query a string).
		if f.bools["json"] {
			fmt.Fprintf(stderr, "[%s] no hits — escalating to root\n", sc.moduleName)
		} else {
			fmt.Fprintf(cw, "[%s] no hits — escalating to root\n", sc.moduleName)
		}
	}
	return federatedQuery(sc, storeRoot, f, q, budget, cw, stderr, t0)
}

// federatedQuery answers from the multi-module root: EVERY module store (+
// the root residual) concatenated into one namespaced pass — graphify's
// one-graph-one-search simplicity, kept because it's cheap (beam's 310
// modules / 188k nodes load + rank in ~0.6s). No ranking gate, no widen
// dance; --modules a,b narrows explicitly when the user wants less.
func federatedQuery(sc *scope, storeRoot string, f *flags, q string, budget int, cw *countingWriter, stderr io.Writer, t0 time.Time) error {
	if len(sc.modules) == 0 {
		mods, err := expandRootModules(sc)
		if err != nil {
			return err
		}
		sc.modules = mods
	}
	mods := sc.modules
	scopeLabel := "root: all modules"
	if v, ok := f.strs["modules"]; ok && v != "all" {
		want := map[string]bool{}
		for _, p := range strings.Split(v, ",") {
			want[strings.Trim(strings.TrimSpace(p), "/")] = true
		}
		var narrowed []scan.Module
		for _, m := range sc.modules {
			if want[m.KeySeg()] || want[moduleLabel(m.Name, m.KeySeg())] {
				narrowed = append(narrowed, m)
			}
		}
		if len(narrowed) == 0 {
			return fmt.Errorf("--modules %q matched nothing; declared: %s", v, modulePaths(sc.modules))
		}
		mods = narrowed
		scopeLabel = "root: " + modulePaths(mods)
	}
	var qd *discloser
	res, ok := queryIndexed(f, sc, storeRoot, append([]scan.Module{}, mods...), q, budget)
	if !ok {
		nodes, edges, err := loadFederated(sc, storeRoot, mods)
		if err != nil {
			return err
		}
		if nodes, edges, qd, err = narrowQuery(f, nodes, edges); err != nil {
			return err
		}
		res = query.Run(nodes, edges, q, budget)
	}
	if f.bools["include-content"] {
		hydrateHits(res.Hits, bodyRootFor(sc))
	}
	if rs, err := openRead(storeRoot, sc.rootKey); err == nil {
		defer func() { served(rs, "query", q, len(res.Hits), cw, t0) }()
	}
	disc := qd.explain(len(res.Hits) == 0)
	if f.bools["json"] {
		emitDisclosure(stderr, disc)
		return emit(cw, map[string]any{"scope": scopeLabel, "result": res})
	}
	fmt.Fprintf(cw, "[%s]\n", scopeLabel)
	fmt.Fprint(cw, query.Render(res))
	fmt.Fprint(cw, disc.Block())
	return nil
}

// cmdStore is the store-management group. Today: `store delete`, the CLI
// counterpart of the dashboard's delete, which until now had no CLI equivalent
// at all — leaving `rm -rf ~/ctxoptimize/<name>` as the only answer, aimed by
// hand at a root that holds every repo's store plus the audit log.
func cmdStore(args []string, stdout io.Writer) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "--") {
		return cmdStoreReport(args, stdout)
	}
	switch args[0] {
	case "delete", "rm", "remove":
		return cmdStoreDelete(args[1:], stdout)
	case "gc":
		return cmdStoreGC(args[1:], stdout)
	case "prune":
		return cmdStorePrune(args[1:], stdout)
	default:
		return fmt.Errorf("unknown store subcommand %q — only: delete, gc, prune", args[0])
	}
}

// cmdStoreDelete removes the store for the module you are IN, and nothing else.
// The key is resolved exactly as `add`/`status` resolve it (config name, else
// the module key) — never from a path argument, so there is no way to point this
// at an arbitrary directory.
//
// Deletion is permanent and derived-data-only: `.ctxoptimize/` stays (that is
// committed config, not a cache) and a sibling repo's store is never in scope.
// Re-gather with `add .`.
func cmdStoreDelete(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	if len(f.args) > 0 {
		return fmt.Errorf("store delete takes no positional argument — it deletes the store for the module you are in (use --path DIR to point elsewhere)")
	}
	storeRoot, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	// ALWAYS the whole repo. The scope's ROOT key is the target even when cwd is
	// a module dir, because a repo's module stores are that same repo's derived
	// data and re-gathering is seconds — a per-module delete is surface with no
	// use case (owner-directed 2026-07-26).
	//
	// This also removes a bug: the per-module path resolved the key with
	// ModuleKey, producing `svcB` where the store actually lives at
	// `dtest/svcB`, so `store delete` inside a module always missed.
	sc, err := resolveScope(f)
	if err != nil {
		return err
	}
	key := sc.rootKey
	dir := filepath.Join(storeRoot, filepath.FromSlash(key))
	nested := []string{}
	if n, nerr := store.PreviewDelete(storeRoot, key); nerr == nil {
		nested = n
	}
	if !f.bools["yes"] {
		// Say exactly what goes BEFORE asking. A confirmation that does not
		// name the blast radius is theatre — and it must never UNDER-state it.
		fmt.Fprintf(stdout, "would delete %d store(s) for repo %q under %s\n", len(nested)+1, key, dir)
		if len(nested) > 0 {
			fmt.Fprintf(stdout, "  the root store + %d module store(s)%s\n", len(nested), summarizeList(nested, 5))
		}
		fmt.Fprintln(stdout, "  .ctxoptimize/ in the repo is NOT touched; re-gather with `add .`")

		// At a terminal, ASK — printing "pass --yes" makes the user type the
		// whole command twice for no added safety. Off a terminal (pipe, CI,
		// the dashboard) there is nobody to answer, and a missing answer must
		// never read as consent: refuse and say how to opt in explicitly.
		if !stdinIsTerminal() {
			fmt.Fprintln(stdout, "pass --yes to do it (stdin is not a terminal, so nothing was asked)")
			return nil
		}
		fmt.Fprint(stdout, "delete it? [y/N] ")
		reply, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(reply)) {
		case "y", "yes":
		default:
			fmt.Fprintln(stdout, "cancelled — nothing was deleted")
			return nil
		}
	}
	deleted, _, err := store.Delete(storeRoot, key, true)
	if err != nil {
		return err
	}
	if aerr := audit.Append(storeRoot, audit.Line{
		Actor: "cli", Action: "store.delete", Target: deleted,
	}); aerr != nil {
		fmt.Fprintf(stdout, "warning: store deleted but audit log not written: %v\n", aerr)
	}
	// One line, with the count. chromium has 33 module stores, and 33 lines of
	// confirmation bury the one line that matters.
	fmt.Fprintf(stdout, "deleted %d store(s) for repo %q → %s\n", len(nested)+1, deleted, dir)
	fmt.Fprintln(stdout, "re-gather with `ctx-optimize add .`")
	return nil
}

// stdinIsTerminal reports whether there is a human who can answer a prompt.
// Pure stdlib, no x/term dependency.
//
// ModeCharDevice alone is NOT enough: /dev/null is a character device with
// nobody behind it, so `store delete < /dev/null` printed a prompt, read EOF,
// and reported "cancelled" — the safe outcome by luck, with the wrong
// explanation. Excluded by identity, which is exact where a name comparison
// would not be.
func stdinIsTerminal() bool {
	info, err := os.Stdin.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	if devNull, derr := os.Stat(os.DevNull); derr == nil && os.SameFile(info, devNull) {
		return false
	}
	return true
}

// summarizeList renders ": a, b, c … and N more" — long enough to recognise
// what is in the set, short enough that the important line stays visible.
// Returns "" for an empty list so callers can print a bare count.
func summarizeList(items []string, max int) string {
	if len(items) == 0 {
		return ""
	}
	if len(items) <= max {
		return ": " + strings.Join(items, ", ")
	}
	return fmt.Sprintf(": %s … and %d more", strings.Join(items[:max], ", "), len(items)-max)
}

func cmdStatus(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	sc, err := resolveScope(f)
	if err != nil {
		return err
	}
	storeRoot, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	s := store.Handle(storeRoot, sc.storeKey) // a read verb never creates a store dir
	nodes, err := s.Nodes()
	if err != nil {
		return err
	}
	edges, err := s.Edges()
	if err != nil {
		return err
	}
	pc := sc.cfg
	if pc == nil {
		pc = &project.Config{}
	}
	remoteLine := ""
	switch {
	case pc.RemoteCommand("push") != "" && pc.RemoteCommand("pull") != "":
		remoteLine = "push + pull declared"
	case pc.RemoteCommand("push") != "":
		remoteLine = "push declared (no pull)"
	case pc.RemoteCommand("pull") != "":
		remoteLine = "pull declared (no push)"
	}
	reports, overall := freshnessReports(s, sc.rootDir)
	// The lookup index is an optimization that fails safe, so a dead one is
	// invisible — `card` just runs 270x slower (ADR 18 D3). One word here is
	// what makes it visible.
	indexState := s.IndexState()
	st := map[string]any{
		"store": s.Dir, "nodes": len(nodes), "edges": len(edges),
		"remote":    remoteLine,
		"freshness": reports, "fresh": string(overall),
		"index": indexState,
	}
	if stamps, err := sources.SourceStamps(s.Dir); err == nil && len(stamps) > 0 {
		st["sources"] = stamps // id → last-captured unix (sanitized ids only)
	}
	// Absent when the wiki is current or was never built — the key appearing
	// at all IS the warning.
	wikiStale := wikiStaleness(s.Dir)
	if !wikiStale.IsZero() {
		st["wiki"] = map[string]any{"stale": true, "built": wikiStale.Unix()}
	}
	sum, sumErr := metrics.Summarize(s.Dir)
	if sumErr == nil && sum.Total > 0 {
		st["served"] = sum
	}
	artFiles, artBytes := 0, int64(0)
	if root, rerr := store.Root(f.strs["store"]); rerr == nil {
		if artFiles, artBytes = compress.Usage(root); artFiles > 0 {
			st["artifacts"] = map[string]any{"files": artFiles, "bytes": artBytes, "dir": compress.Dir(root)}
		}
	}
	imgFiles, imgBytes := 0, int64(0)
	if root, rerr := store.Root(f.strs["store"]); rerr == nil {
		if imgFiles, imgBytes = imgshrink.Usage(root); imgFiles > 0 {
			st["images"] = map[string]any{"files": imgFiles, "bytes": imgBytes, "dir": imgshrink.Dir(root)}
		}
	}
	// Switches (config input_compression|image_compression|output_delegation|all):
	// every switch is off until turned on, so a fresh install reads "off (default)".
	swLine, swOff, swDefault, auditOffHint := "", map[string]string{}, false, false
	if root, rerr := store.Root(f.strs["store"]); rerr == nil {
		st2 := switches.Load(root, sc.rootDir)
		for _, k := range switches.Keys {
			r := st2.Effective(k)
			if k != switches.All || r.Source != "default" { // "all" only when it was set
				state := "off"
				if r.On {
					state = "on"
				}
				swLine += " " + strings.ReplaceAll(switches.Display(k), " ", "-") + "=" + state
			}
			if !r.On {
				swOff[switches.Display(k)] = "off (" + r.Source + ")"
				if k == switches.InputCompression || k == switches.ImageCompression {
					swDefault = swDefault || r.Source == "default"
				}
				if k == switches.CompressAudit {
					auditOffHint = true
				}
			}
		}
	}
	if len(swOff) > 0 {
		st["switches_off"] = swOff
	}
	if f.bools["json"] {
		return emit(stdout, st)
	}
	if swLine != "" {
		hint := "(ctx-optimize config)"
		switch {
		case swDefault: // text or image is off and nobody set it: say how to turn it on
			hint = "(compression is off by default — ctx-optimize config input-compress on)"
		case auditOffHint:
			hint = "(audit off: no numbers are collected — ctx-optimize config input-compress audit on)"
		}
		defer fmt.Fprintf(stdout, "switches:%s  %s\n", swLine, hint)
	}
	fmt.Fprintf(stdout, "store:  %s\nnodes:  %d\nedges:  %d\nremote: %s", s.Dir, len(nodes), len(edges), orNone(remoteLine))
	fmt.Fprintf(stdout, "\nfresh:  %s\n", freshnessLine(reports, overall, declaresCommands(sc.rootDir)))
	fmt.Fprintf(stdout, "index:  %s\n", indexLine(indexState, declaresCommands(sc.rootDir)))
	if !wikiStale.IsZero() {
		fmt.Fprintf(stdout, "wiki:   NOT refreshed since %s — the graph is newer\n", wikiStale.Format("2006-01-02"))
		fmt.Fprintf(stdout, "        rebuild: ctx-optimize wiki  ·  remove: ctx-optimize wiki --delete\n")
	}
	if line := sourcesStatusLine(s.Dir, time.Now()); line != "" {
		fmt.Fprintf(stdout, "sources: %s\n", line)
	}
	// The money line: what answering from the store (instead of a
	// grep-and-read chain) has saved so far, per the usage estimator.
	if sumErr == nil && sum.Total > 0 {
		fmt.Fprintf(stdout, "served: %d answers · ~%d tokens saved (~$%.2f)\n", sum.Total, sum.EstSaved, sum.EstUSD)
	}
	if artFiles > 0 {
		root, _ := store.Root(f.strs["store"])
		fmt.Fprintf(stdout, "saved outputs: %d files, %.1f MB in %s\n", artFiles, float64(artBytes)/(1<<20), compress.Dir(root))
	}
	if imgFiles > 0 {
		root, _ := store.Root(f.strs["store"])
		fmt.Fprintf(stdout, "shrunk images: %d files, %.1f MB in %s (count against compress.max_store_mb)\n", imgFiles, float64(imgBytes)/(1<<20), imgshrink.Dir(root))
	}
	return nil
}

// indexLine renders the index state, saying what a non-current index COSTS —
// "stale" alone reads like a warning about correctness, and it is not one.
func indexLine(state string, declares bool) string {
	switch state {
	case "current":
		return "✓ lookups use the index"
	case "stale":
		return "stale — lookups fall back to a full scan; " + runHint(declares, "rebuild", "ctx-optimize add .")
	default:
		return "absent — lookups fall back to a full scan; " + runHint(declares, "build", "ctx-optimize add .")
	}
}

// wikiStaleness reports when a wiki is sitting on disk that gathers no longer
// refresh (ADR 2026-07-27-wiki-off-by-default §4). Zero time means "nothing to
// say" — no wiki, or one at least as new as the graph.
//
// A stale wiki is strictly worse than no wiki: it reads as current and cites
// lines that have moved. Since the default flip, `add` stops refreshing it
// silently, so status is where that fact has to surface.
//
// Two constraints, both learned the hard way:
//
//   - The predicate is wiki/index.md, NOT the wiki/ directory. store.New
//     pre-creates graph/ wiki/ cards/ hooks/ unconditionally, so an EMPTY
//     wiki/ is the normal state of every store that has only ever gathered
//     with the wiki off — i.e. every store, by default. Keying off the dir
//     would warn about a wiki that was never built.
//   - Two os.Stat calls on fixed paths, never a ReadDir/WalkDir. Enumerating
//     wiki/ is what cost 8s per gather on chromium's 434,597 pages (#9), and
//     status is a verb people run constantly.
func wikiStaleness(dir string) time.Time {
	wi, err := os.Stat(filepath.Join(dir, "wiki", "index.md"))
	if err != nil {
		return time.Time{}
	}
	g, err := os.Stat(filepath.Join(dir, "graph", "nodes.ndjson"))
	if err != nil {
		return time.Time{}
	}
	if !wi.ModTime().Before(g.ModTime()) {
		return time.Time{}
	}
	return wi.ModTime()
}

// freshnessReports evaluates every recorded source against its repo's CURRENT
// git HEAD. Pure comparison in internal/freshness; the git read is best-effort
// here (a moved/removed repo yields an unknown, never an error).
//
// checkout is the root of the checkout the verb runs from (ADR 2026-11-29 A2).
// Only sources recorded from THAT checkout are judged. A store whose sources
// all lie elsewhere (a copied directory sharing a pinned name, a moved repo)
// was not gathered from this tree, and one that holds a foreign record beside
// its own was written from elsewhere too: both are Stale, never Fresh, and `up`
// answers with a forced full gather that drops the foreign records.
func freshnessReports(s *store.Store, checkout string) ([]freshness.Report, freshness.State) {
	srcs, err := s.Sources()
	if err != nil || len(srcs) == 0 {
		return nil, freshness.Unknown
	}
	srcs, foreign := forCheckout(srcs, checkout)
	var reports []freshness.Report
	// No source belongs to this checkout. A store recorded elsewhere still
	// answers for it when it carries no git provenance to contradict (head ""),
	// or was gathered at exactly the commit this checkout is at: that is how a
	// PULLED store (remote.pull) looks on a clone. Anything else is not this
	// tree's graph.
	adopted := ""
	if len(srcs) == 0 && len(foreign) > 0 {
		curHead, _, _ := gitHead(checkout)
		if foreign[0].Head == "" || (curHead != "" && curHead == foreign[0].Head) {
			srcs, foreign, adopted = foreign[:1], nil, checkout
		}
	}
	// Foreign records beside (or instead of) this checkout's own: the store was
	// written from somewhere else too. One forced gather from here fixes it (it
	// drops them), so say Stale, naming where they came from.
	if len(foreign) > 0 {
		curHead, _, _ := gitHead(checkout)
		reports = append(reports, freshness.Report{
			Path: checkout, State: freshness.Stale, StoreHead: foreign[0].Head, CurrentHead: curHead,
			Foreign: foreign[0].Path,
		})
	}
	now := time.Now().Unix()
	for _, src := range srcs {
		headOf := src.Path
		if adopted != "" {
			headOf = adopted
		}
		curHead, curUnix, _ := gitHead(headOf)
		rep := freshness.Evaluate(src, curHead, curUnix, now)
		// Rule drift is orthogonal to git freshness: a store can be perfectly
		// up to date with HEAD and still hold answers in a vocabulary this
		// binary no longer uses. It rides along rather than becoming a State,
		// because it does not change what `Overall` means to a hook.
		rep.Dated = src.Dated(boundaryRulesSig(src.Path))
		reports = append(reports, rep)
	}
	return reports, freshness.Overall(reports)
}

// freshnessLine renders a one-line human verdict for status / fresh.
// runHint phrases a next step for whoever reads the line. When the repo declares commands
// (remote.pull, adapters, sources) `up`/`add` run them, so an agent reading this is told to ask the
// user rather than to run it (ADR 2026-12-06-config-scope, decision 10).
func runHint(declares bool, verb, cmd string) string {
	if declares {
		return "ask the user to " + strings.ToLower(verb) + ": " + cmd
	}
	return verb + ": " + cmd
}

func freshnessLine(reports []freshness.Report, overall freshness.State, declares bool) string {
	// Said first and regardless of the git verdict, because git freshness
	// cannot see it: a store can be exactly at HEAD and still answer in a
	// vocabulary the binary has stopped using. A reqsume store ended up holding
	// `storage.local` and `storage.browser` at once, drawn as two rows of the
	// same colour, with nothing on screen able to say why.
	//
	// Whether a plain `add` clears it depends on WHERE the rules moved, and
	// both were measured: a change to `.ctxoptimize/boundaries.json` is a
	// change to the source tree, so `add` re-gathers and fixes it; a change in
	// the binary or in ~/ctxoptimize/boundaries leaves the tree identical, so
	// `add` correctly reports "unchanged — skipped" and the store stays dated.
	// The line names --force because it is the answer in both cases.
	for _, r := range reports {
		if r.Dated {
			return "! DATED — this store's boundary answers came from a DIFFERENT rule set. " +
				runHint(declares, "Run", "ctx-optimize add . --force") + " (a plain `add` skips an unchanged tree)"
		}
	}
	switch overall {
	case freshness.Fresh:
		return "✓ up to date with git HEAD"
	case freshness.Partial:
		// Name the lanes. "Incomplete" without saying WHICH part is missing
		// leaves the reader unable to judge whether their question is affected.
		for _, r := range reports {
			if len(r.Partial) > 0 {
				return fmt.Sprintf("✗ PARTIAL — the last gather failed %d lane(s): %s; the store is INCOMPLETE. %s",
					len(r.Partial), strings.Join(r.Partial, "; "), runHint(declares, "Re-run", "ctx-optimize add ."))
			}
		}
		return "✗ PARTIAL — the last gather did not complete; the store is INCOMPLETE"
	case freshness.Unknown:
		if len(reports) == 0 {
			if declares {
				return "(unknown — no git provenance; ask the user to run `add` in a git repo to enable)"
			}
			return "(unknown — no git provenance; run `add` in a git repo to enable)"
		}
		return "(unknown — source repo not found)"
	default: // stale
		for _, r := range reports {
			if r.State == freshness.Stale && r.Foreign != "" {
				return fmt.Sprintf("✗ STALE — this store was gathered from %s, not from this checkout (%s); %s", r.Foreign, r.Path, runHint(declares, "run", "ctx-optimize up"))
			}
			if r.State == freshness.Stale {
				return fmt.Sprintf("✗ STALE — store at %s, repo now at %s; %s",
					shortSHA(r.StoreHead), shortSHA(r.CurrentHead), runHint(declares, "run", "ctx-optimize add ."))
			}
		}
		return "✗ STALE"
	}
}

func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	if s == "" {
		return "?"
	}
	return s
}

// cmdFresh is the agent/hook gate: is the store still current with git HEAD?
// It only READS the store (never creates dirs) and exits 0 fresh / 1 stale /
// 2 unknown so a hook can decide whether to re-add before trusting an answer.
func cmdFresh(args []string, stdout, stderr io.Writer) int {
	f := parseFlags(args)
	sc, err := resolveScope(f)
	if err != nil {
		fmt.Fprintf(stderr, "ctx-optimize: %v\n", err)
		return 2
	}
	storeRoot, err := store.Root(f.strs["store"])
	if err != nil {
		fmt.Fprintf(stderr, "ctx-optimize: %v\n", err)
		return 2
	}
	s := store.Handle(storeRoot, sc.storeKey) // read-only: an unknown path must not grow a store dir
	reports, overall := freshnessReports(s, sc.rootDir)
	if f.bools["json"] {
		if err := emit(stdout, map[string]any{"fresh": string(overall), "freshness": reports}); err != nil {
			fmt.Fprintf(stderr, "ctx-optimize: %v\n", err)
			return 2
		}
	} else {
		fmt.Fprintln(stdout, freshnessLine(reports, overall, declaresCommands(sc.rootDir)))
	}
	return freshness.ExitCode(overall)
}

// cmdSaveResult records how a store answer worked out — the agent's side of
// the learning loop. time.Now() lives HERE; the feedback package only ever
// sees injected times, so its tests stay deterministic.
func cmdSaveResult(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	if f.strs["question"] == "" {
		return fmt.Errorf(`usage: ctx-optimize save-result --question Q --answer A [--type query|path|explain|affected] [--nodes "id1,id2"] [--outcome useful|dead_end|corrected] [--correction C]`)
	}
	s, err := openStore(f)
	if err != nil {
		return err
	}
	var nodes []string
	for _, n := range strings.Split(f.strs["nodes"], ",") {
		if n = strings.TrimSpace(n); n != "" {
			nodes = append(nodes, n)
		}
	}
	r := feedback.Result{
		Question:   f.strs["question"],
		Answer:     f.strs["answer"],
		Type:       f.strs["type"],
		Nodes:      nodes,
		Outcome:    f.strs["outcome"],
		Correction: f.strs["correction"],
		When:       time.Now().UTC(),
	}
	if err := feedback.Save(s, r); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "saved result (%d nodes cited) → %s\n", len(nodes), filepath.Join(s.Dir, "memory", "results.ndjson"))
	return nil
}

// cmdReflect aggregates saved results into reflections/LESSONS.md — pure
// deterministic tallying (half-life decay), no LLM anywhere.
func cmdReflect(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	s, err := openStore(f)
	if err != nil {
		return err
	}
	halfLife := 30.0
	if v, ok := f.strs["half-life-days"]; ok {
		hl, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return fmt.Errorf("bad --half-life-days %q", v)
		}
		halfLife = hl
	}
	minCorr := 2
	if v, ok := f.strs["min-corroboration"]; ok {
		mc, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("bad --min-corroboration %q", v)
		}
		minCorr = mc
	}
	l, err := feedback.Reflect(s, time.Now().UTC(), halfLife, minCorr)
	if err != nil {
		return err
	}
	if f.bools["json"] {
		return emit(stdout, l)
	}
	for _, ns := range l.PreferredNodes {
		fmt.Fprintf(stdout, "prefer   %s  (score %.3f, %d useful)\n", ns.Node, ns.Score, ns.Useful)
	}
	for _, ns := range l.DeadEnds {
		fmt.Fprintf(stdout, "dead end %s  (score %.3f)\n", ns.Node, ns.Score)
	}
	for _, c := range l.Corrections {
		fmt.Fprintf(stdout, "corrected %q → %s\n", c.Question, c.Correction)
	}
	fmt.Fprintf(stdout, "%d preferred, %d dead ends, %d corrections → %s\n",
		len(l.PreferredNodes), len(l.DeadEnds), len(l.Corrections), filepath.Join(s.Dir, "reflections", "LESSONS.md"))
	return nil
}

// loadGraph is the shared read path for the analysis verbs. Scope-aware:
// single → that store (unchanged); module → the module's mirrored store;
// multi-module root → the federated concat of every module + the residual
// (namespaced, collision-free), so path/affected/explain see the whole repo.
func loadGraph(f *flags) ([]schema.Node, []schema.Edge, error) {
	nodes, edges, _, _, err := loadGraphScoped(f)
	return nodes, edges, err
}

func loadGraphScoped(f *flags) ([]schema.Node, []schema.Edge, *scope, string, error) {
	sc, err := resolveScope(f)
	if err != nil {
		return nil, nil, nil, "", err
	}
	storeRoot, err := store.Root(f.strs["store"])
	if err != nil {
		return nil, nil, nil, "", err
	}
	// --root from inside a module: answer repo-wide (what the boundary note
	// tells users to do), same federated graph the root scope gets.
	if sc.kind == scopeModule && f.bools["root"] {
		nodes, edges, err := federatedAll(sc, storeRoot)
		if err != nil {
			return nil, nil, nil, "", err
		}
		sc.kind = scopeRoot
		sc.storeKey = sc.rootKey
		return nodes, edges, sc, storeRoot, nil
	}
	if sc.kind == scopeRoot && len(sc.modules) > 0 {
		nodes, edges, err := loadFederated(sc, storeRoot, nil)
		return nodes, edges, sc, storeRoot, err
	}
	s, err := openRead(storeRoot, sc.storeKey)
	if err != nil {
		return nil, nil, nil, "", err
	}
	nodes, edges, err := loadStore(sc, s)
	return nodes, edges, sc, storeRoot, err
}

func cmdPath(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	if len(f.args) != 2 {
		return fmt.Errorf(`usage: ctx-optimize path "A" "B" [--root]`)
	}
	nodes, edges, sc, storeRoot, err := loadGraphScoped(f)
	if err != nil {
		return err
	}
	t0 := time.Now()
	cw := &countingWriter{w: stdout}
	stdout = cw
	st, _ := openStoreRO(f)
	defer func() { served(st, "path", strings.Join(f.args, " → "), 1, cw, t0) }()
	steps, perr := analyze.ShortestPath(nodes, edges, f.args[0], f.args[1], ambOpts(f)...)
	scopeNote := ""
	// Module-scope miss (an endpoint isn't local): retry repo-wide, labeled.
	if perr != nil && sc != nil && sc.kind == scopeModule {
		if fn, fe, ferr := federatedAll(sc, storeRoot); ferr == nil {
			if s2, err2 := analyze.ShortestPath(fn, fe, f.args[0], f.args[1], ambOpts(f)...); err2 == nil {
				scopeNote = fmt.Sprintf("[not in %s — answered repo-wide]", sc.moduleName)
				steps, perr = s2, nil
				sc = nil // repo-wide now: the boundary note no longer applies
			}
		}
	}
	if perr != nil { // path has no --fuzzy, so its refusal must not offer it
		return errors.New(strings.Replace(perr.Error(), ", or --fuzzy to take the top candidate", "", 1))
	}
	note := ""
	if sc != nil && sc.kind == scopeModule &&
		(crossModuleEcho(sc, storeRoot, f.args[0]) || crossModuleEcho(sc, storeRoot, f.args[1])) {
		note = boundaryNote
	}
	if f.bools["json"] {
		out := map[string]any{"steps": steps}
		if note != "" {
			out["note"] = note
		}
		if scopeNote != "" {
			out["scope"] = scopeNote
		}
		return emit(stdout, out)
	}
	if scopeNote != "" {
		fmt.Fprintln(stdout, scopeNote)
	}
	if len(steps) == 0 {
		fmt.Fprintln(stdout, "same node")
		return nil
	}
	fmt.Fprintln(stdout, steps[0].From)
	weakest := ""
	for _, st := range steps {
		hop := ""
		if st.Confidence == schema.Ambiguous {
			hop = "  ? AMBIGUOUS"
			weakest = st.Relation
		}
		fmt.Fprintf(stdout, "  %s %s %s%s\n", st.Dir, st.Relation, st.To, hop)
	}
	if weakest != "" {
		fmt.Fprintln(stdout, "? this path crosses an AMBIGUOUS edge (--include-ambiguous): it is a candidate route, not a fact.")
	}
	if note != "" {
		fmt.Fprintln(stdout, note)
	}
	return nil
}

// viaNote: the answer is about a node the caller did not name literally.
func viaNote(via string) bool { return via != "" && via != "exact-id" && via != "exact-label" }

func cmdExplain(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	if len(f.args) != 1 {
		return fmt.Errorf(`usage: ctx-optimize explain "X"`)
	}
	nodes, edges, err := loadGraph(f)
	if err != nil {
		return err
	}
	t0 := time.Now()
	cw := &countingWriter{w: stdout}
	stdout = cw
	st, _ := openStoreRO(f)
	defer func() { served(st, "explain", f.args[0], 1, cw, t0) }()
	ex, err := analyze.Explain(nodes, edges, f.args[0], ambOpts(f)...)
	if id, ok := fuzzyPick(err, f); ok {
		if ex, err = analyze.Explain(nodes, edges, id, ambOpts(f)...); err == nil {
			ex.ResolvedVia = "fuzzy" // --fuzzy took a candidate: stay labeled
		}
	}
	if err != nil {
		return err
	}
	if f.bools["json"] {
		return emit(stdout, ex)
	}
	if viaNote(ex.ResolvedVia) {
		fmt.Fprintf(stdout, "[resolved via %s → %s]\n", ex.ResolvedVia, ex.Node.ID)
	}
	fmt.Fprint(stdout, analyze.RenderExplanation(ex))
	return nil
}

func cmdCard(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	if len(f.args) != 1 {
		return fmt.Errorf(`usage: ctx-optimize card "X"`)
	}
	t0 := time.Now()
	cw := &countingWriter{w: stdout}

	// Index fast path (ADR 2026-08-05-query-at-scale): when the name resolves
	// exactly by id or label, the card needs one node and the edges touching
	// it — not 2.85M nodes and 5.5M edges. Measured on linux: 4,039ms -> ~2ms.
	//
	// It answers ONLY the cases it can prove identical, and hands everything
	// else (a missing name, --fuzzy, a phrase) to the full path below unchanged.
	// So the fast path can make `card` quick; it cannot make it different.
	// TestIndexedVerbsMatchFullLoad pins that claim.
	var nodes []schema.Node
	var edges []schema.Edge
	var sc *scope
	var storeRoot string
	var c *analyze.CardData
	var cerr error
	scopeNote := ""

	fast := false
	if l, ok := locate(f); ok {
		if l.err != nil {
			cerr, fast = l.err, true
		} else if c, ok = l.card(f); ok {
			sc, storeRoot, scopeNote, fast = l.sc, l.storeRoot, l.scopeNote, true
		}
		l.Close()
	}
	if !fast {
		var err error
		nodes, edges, sc, storeRoot, err = loadGraphScoped(f)
		if err != nil {
			return err
		}
		c, cerr = analyze.Card(nodes, edges, f.args[0], ambOpts(f)...)
		if id, ok := fuzzyPick(cerr, f); ok {
			if c, cerr = analyze.Card(nodes, edges, id, ambOpts(f)...); cerr == nil {
				c.ResolvedVia = "fuzzy" // --fuzzy took a candidate: stay labeled
			}
		}
	}
	bodyRoot := f.strs["path"]
	if servingTeam() && sc != nil {
		// A client's folder is where it stands, not a root it named: find the
		// source as the same command without --path would.
		if bodyRoot = ""; sc.kind == scopeSingle {
			bodyRoot = sc.dir
		}
	}
	if bodyRoot == "" && sc != nil {
		switch sc.kind {
		case scopeModule: // module sources are module-relative
			bodyRoot = filepath.Join(sc.rootDir, filepath.FromSlash(sc.modulePath))
		case scopeRoot: // federated sources are namespaced repo-relative
			bodyRoot = sc.rootDir
		}
	}
	if scopeNote != "" {
		bodyRoot = sc.rootDir // namespaced sources resolve from the repo root
	}
	// Module-scope miss: don't fail — the symbol likely lives in a sibling
	// module. Retry against the federated root graph and say where it was.
	if cerr != nil && sc != nil && sc.kind == scopeModule {
		if len(sc.modules) == 0 {
			var mErr error
			if sc.modules, mErr = expandRootModules(sc); mErr != nil {
				return cerr
			}
		}
		fn, fe, ferr := loadFederated(sc, storeRoot, nil)
		if errors.Is(ferr, errServerBusy) {
			return ferr // not the same as "not found"
		}
		if ferr == nil {
			if fc, ferr2 := analyze.Card(fn, fe, f.args[0], ambOpts(f)...); ferr2 == nil {
				owner := moduleOwnerOf(sc, fc.Node.Source)
				scopeNote = fmt.Sprintf("[not in %s — found in %s]", sc.moduleName, owner)
				c, cerr = fc, nil
				bodyRoot = sc.rootDir // namespaced sources resolve from the repo root
			}
		}
	}
	if cerr != nil {
		return cerr
	}
	if f.bools["include-content"] {
		// SPIKE (openspec/changes/2026-07-24-content-hydration): verbatim,
		// untruncated body on demand, in place of bodyHead's default 30-line
		// preview. Default (no flag) stays byte-identical to today.
		if body, berr := readSourceBody(bodyRoot, c.Node); berr == nil {
			c.Body = body
		} else {
			c.Body = bodyHead(bodyRoot, c.Node)
			c.ContentError = berr.Error()
		}
	} else {
		c.Body = bodyHead(bodyRoot, c.Node)
	}
	st, _ := openStoreRO(f) // path resolution only — cheap; nil is fine
	defer func() { served(st, "card", f.args[0], 1, cw, t0) }()
	if f.bools["json"] {
		// --json owns stdout: the escalation note rides in the object (as
		// affected/path/change-plan do), never as a line before it.
		if scopeNote != "" {
			return emit(cw, struct {
				*analyze.CardData
				Scope string `json:"scope"`
			}{c, scopeNote})
		}
		return emit(cw, c)
	}
	if scopeNote != "" {
		fmt.Fprintln(cw, scopeNote)
	}
	if viaNote(c.ResolvedVia) {
		fmt.Fprintf(cw, "[resolved via %s → %s]\n", c.ResolvedVia, c.Node.ID)
	}
	fmt.Fprint(cw, analyze.RenderCard(c))
	return nil
}

// bodyRootFor resolves the directory a scope's node.Source paths are
// relative to — the same rule cmdCard's bodyRoot switch already applies
// (module sources are module-relative, federated/root and single-scope
// sources are repo-relative). Shared by `query --include-content`.
func bodyRootFor(sc *scope) string {
	if sc == nil {
		return ""
	}
	if sc.kind == scopeModule {
		return filepath.Join(sc.rootDir, filepath.FromSlash(sc.modulePath))
	}
	return sc.rootDir // scopeSingle, scopeRoot
}

// hydrateHits fills Content/ContentError on each hit in place — the
// content-hydration spike (openspec/changes/2026-07-24-content-hydration):
// query.Run stays pure (no file I/O); this is the ONLY place a hit's
// verbatim source body is read, and only when --include-content asked for
// it. A hit with a missing file or no location degrades to ContentError,
// never fails the whole query.
//
// Freshness caveat: reads the file AS-IS at answer time; if it drifted since
// the store was gathered, the sliced range may no longer match what was
// indexed (run `ctx-optimize verify` to check drift before trusting a
// citation to a human).
func hydrateHits(hits []query.Hit, root string) {
	for i := range hits {
		if !mayRead(hits[i].Node.Source) {
			continue
		}
		body, err := readSourceBody(root, hits[i].Node)
		if err != nil {
			hits[i].ContentError = err.Error()
			continue
		}
		// Same gate as bodyHead: hydration re-reads the cited line off disk,
		// so a config_key anchored at `password=…` would print the credential
		// into agent context. Applied here (not inside readSourceBody) so
		// verify's drift comparison keeps seeing the real bytes.
		hits[i].Content = redactSensitiveLines(body)
	}
}

// bodyHead returns the first lines of the node's source span, read from the
// local file at card time — the S1e finding: a card without the body forces
// the agent into a follow-up read that costs more than the whole card. The
// file is only reachable when the card is asked from (or --path points at)
// the repo; anywhere else the card silently omits the body.
const bodyHeadLines = 30
const bodyHeadBytes = 1600

func bodyHead(root string, n schema.Node) string {
	m := regexp.MustCompile(`^L(\d+)(?:-L(\d+))?$`).FindStringSubmatch(n.Location)
	if m == nil || n.Source == "" || strings.Contains(n.Source, "://") {
		return ""
	}
	start, _ := strconv.Atoi(m[1])
	end := start
	if m[2] != "" {
		end, _ = strconv.Atoi(m[2])
	}
	if root == "" {
		root = "."
	}
	if !mayRead(n.Source) {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(n.Source)))
	if err != nil {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	if start < 1 || start > len(lines) {
		return ""
	}
	last := min(end, len(lines))
	shown := min(last, start+bodyHeadLines-1)
	body := strings.Join(lines[start-1:shown], "\n")
	if len(body) > bodyHeadBytes {
		body = body[:bodyHeadBytes]
		if i := strings.LastIndexByte(body, '\n'); i > 0 {
			body = body[:i]
		}
	}
	if shown < last {
		body += fmt.Sprintf("\n… (%d more lines to %s)", last-shown, n.Location)
	}
	return redactSensitiveLines(body)
}

// sensitiveKeyRe matches the KEY half of a `key: value` / `key = value` line
// whose name says the value is a credential. Word-ish boundaries keep it from
// firing on innocent names (`token_count`, `passwordless`) while still
// catching the real spellings across formats.
var sensitiveKeyRe = regexp.MustCompile(`(?i)(^|[^a-z0-9])(password|passwd|pwd|secret|credentials?|token|api[_-]?key|access[_-]?key|private[_-]?key|client[_-]?secret|connection[_-]?string|sas[_-]?token)([^a-z0-9]|$)`)

// redactSensitiveLines is the LAST gate before a file's own bytes reach the
// model. The store never holds a secret VALUE, but hydration re-reads the
// cited line off disk — so a `config_key` node anchored at
// `spring.datasource.password=…` printed the credential straight into agent
// context (measured on .properties/.ini/.toml/compose; plain `card`, no
// --include-content needed). That violates the hard rule that a secret's
// value must never enter an agent's context window.
//
// Redaction is per LINE and keyed on the NAME, never on the value's shape:
// deterministic, and it keeps the citation useful (you still learn the key
// exists, at that exact line) while the value stays on disk. Over-redaction is
// the correct failure mode here — the reverse is unrecoverable, since a leaked
// value cannot be pulled back out of a model's context.
func redactSensitiveLines(body string) string {
	if body == "" {
		return body
	}
	lines := strings.Split(body, "\n")
	for i, ln := range lines {
		if key, _, found := cutAtAssignment(ln); found && sensitiveKeyRe.MatchString(key) {
			indent := ln[:len(ln)-len(strings.TrimLeft(ln, " \t"))]
			lines[i] = indent + strings.TrimSpace(key) +
				": <redacted: sensitive key — value withheld from agent context>"
			continue
		}
		// A harmless-looking key can still carry an embedded credential:
		// `DB_URL: postgres://user:pw@db/app` leaked past the key check.
		lines[i] = maskURLCredentials(ln)
	}
	return strings.Join(lines, "\n")
}

// urlCredRe matches the userinfo half of a URL that carries a password
// (`scheme://user:pass@host`). Textual by design — never net/url.Parse, the
// same fail-closed rule internal/sources follows, because a malformed URL must
// still be masked rather than skipped.
var urlCredRe = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.\-]*://[^\s:/@]+):[^\s@/]+@`)

// maskURLCredentials rewrites `scheme://user:pass@host` to
// `scheme://user:***@host`, matching how internal/sources reports a dialed
// source. Keeps the line readable and citable; drops only the credential.
func maskURLCredentials(ln string) string {
	if !strings.Contains(ln, "://") {
		return ln
	}
	return urlCredRe.ReplaceAllString(ln, "$1:***@")
}

// cutAtAssignment splits a config line at its first `:` or `=` separator.
// A URL-ish `http://…` colon is not an assignment, so require the separator to
// be followed by whitespace, end of line, or (for `=`) anything.
func cutAtAssignment(ln string) (key, val string, found bool) {
	for i := 0; i < len(ln); i++ {
		switch ln[i] {
		case '=':
			return ln[:i], ln[i+1:], true
		case ':':
			if i+1 == len(ln) || ln[i+1] == ' ' || ln[i+1] == '\t' {
				return ln[:i], ln[i+1:], true
			}
		}
	}
	return "", "", false
}

// cmdHookContext is the generic agent-hook entry point: harness hooks (e.g.
// Claude Code UserPromptSubmit) run it once per prompt; it prints a short
// store pointer ONLY when the cwd repo carries .ctxoptimize/ and its store
// has nodes — otherwise it stays silent and costs nothing. Deterministic,
// no flags, safe to wire into any hook system that captures stdout.
func cmdHookContext(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	// Scope-aware like every read verb: the upward walk finds the repo's
	// config from any subdir, and the message matches where the prompt is —
	// a module dir points at that module's graph, a multi-module root points
	// at the navigator.
	sc, err := resolveScope(f)
	if err != nil || sc.cfg == nil {
		return nil // hooks must never fail the prompt; no config → silent
	}
	storeRoot, err := store.Root(f.strs["store"])
	if err != nil {
		return nil
	}
	s, err := openRead(storeRoot, sc.storeKey)
	if err != nil {
		return nil
	}
	nodes, err := s.Nodes()
	if err != nil {
		return nil
	}
	var msg string
	switch {
	case sc.kind == scopeModule:
		if len(nodes) == 0 {
			return nil
		}
		msg = fmt.Sprintf("You are inside module %q of a multi-module repo with a pre-built ctx-optimize knowledge store (%d nodes for this module). Use it INSTEAD of grep-and-read. PICK BY INTENT — find something: `ctx-optimize query \"<2-4 terms>\"` · inspect a known symbol (sig/doc/callers, no file read): `ctx-optimize card <symbol>` · ABOUT TO EDIT a symbol (one call = callers + blast radius + which tests to run): `ctx-optimize change-plan <symbol>` · blast radius only: `ctx-optimize affected <symbol>` · list/filter by kind or relation (no jq, all modules): `ctx-optimize nodes --kind K` / `edges --relation R` / `deps --scope dev` · external surface (hosts it calls, env vars that are secrets, binaries it spawns, routes it exposes): `ctx-optimize boundaries`. Answers are scoped to this module; zero hits auto-escalate repo-wide (`--root` forces it). Output is parsed fact with file:line — cite it directly. TOOL CHOICE: symbols/structure/callers → store verbs; exact literal strings, config VALUES, comments, member fields → `ctx-optimize search '<regex>'` (the store does not index those, but this sweeps the SAME file set the store gathered, so counts reconcile — and it needs no rg/grep/PowerShell on any OS; `--count`/`--files`/`--json` parse directly), EXCEPT external hosts, env-var NAMES, spawned binaries and exposed routes, which ARE indexed as `port` nodes — ask `boundaries`, not grep. Two store misses = switch tools, not words. When the answer depends on BEHAVIOR, read the cited range — that is the point of the location. Before a human acts on a citation: `ctx-optimize verify \"<label or file:L10-L20>\"`.", sc.moduleName, len(nodes))
	case sc.kind == scopeRoot && len(sc.modules) > 0:
		total := len(nodes)
		count := 0
		for _, m := range sc.modules {
			ms, err := openRead(storeRoot, store.SanitizeKeyPath(sc.rootKey+"/"+m.KeySeg()))
			if err != nil {
				continue
			}
			if mn, err := ms.Nodes(); err == nil && len(mn) > 0 {
				total += len(mn)
				count++
			}
		}
		if total == 0 {
			return nil
		}
		msg = fmt.Sprintf("This is a multi-module repo with a pre-built ctx-optimize knowledge store: %d modules, %d nodes total, plus a navigator (module map + hubs at `~/ctxoptimize/%s/navigator.md`). Use it INSTEAD of grep-and-read. PICK BY INTENT — find something: `ctx-optimize query \"<2-4 terms>\"` · inspect a known symbol (sig/doc/callers, no file read): `ctx-optimize card <symbol>` · ABOUT TO EDIT a symbol (one call = callers + blast radius + which tests to run): `ctx-optimize change-plan <symbol>` · blast radius only: `ctx-optimize affected <symbol>` · list/filter by kind or relation (no jq, all modules): `ctx-optimize nodes --kind K` / `edges --relation R` / `deps --scope dev` · external surface (hosts it calls, env vars that are secrets, binaries it spawns, routes it exposes): `ctx-optimize boundaries`. From the root, query federates across the best-matching modules; run inside a module dir to scope to it. Output is parsed fact with file:line — cite it directly. TOOL CHOICE: symbols/structure/callers → store verbs; exact literal strings, config VALUES, comments, member fields → `ctx-optimize search '<regex>'` (the store does not index those, but this sweeps the SAME file set the store gathered, so counts reconcile — and it needs no rg/grep/PowerShell on any OS; `--count`/`--files`/`--json` parse directly), EXCEPT external hosts, env-var NAMES, spawned binaries and exposed routes, which ARE indexed as `port` nodes — ask `boundaries`, not grep. Two store misses = switch tools, not words. When the answer depends on BEHAVIOR, read the cited range — that is the point of the location. Before a human acts on a citation: `ctx-optimize verify \"<label or file:L10-L20>\"`.", count, total, sc.rootKey)
	default:
		if len(nodes) == 0 {
			return nil
		}
		msg = fmt.Sprintf("This repo has a pre-built ctx-optimize knowledge store (%d nodes). Use it INSTEAD of grep-and-read. PICK BY INTENT — find something: `ctx-optimize query \"<2-4 terms>\"` · inspect a known symbol (sig/doc/callers, no file read): `ctx-optimize card <symbol>` · ABOUT TO EDIT a symbol (one call = callers + blast radius + which tests to run): `ctx-optimize change-plan <symbol>` · blast radius only: `ctx-optimize affected <symbol>` · list/filter by kind or relation (no jq, all modules): `ctx-optimize nodes --kind K` / `edges --relation R` / `deps --scope dev` · external surface (hosts it calls, env vars that are secrets, binaries it spawns, routes it exposes): `ctx-optimize boundaries`. Output is parsed fact with file:line — cite it directly; open files only for what the store lacks. TOOL CHOICE: symbols/structure/callers → store verbs; exact literal strings, config VALUES, comments, member fields → `ctx-optimize search '<regex>'` (the store does not index those, but this sweeps the SAME file set the store gathered, so counts reconcile — and it needs no rg/grep/PowerShell on any OS; `--count`/`--files`/`--json` parse directly), EXCEPT external hosts, env-var NAMES, spawned binaries and exposed routes, which ARE indexed as `port` nodes — ask `boundaries`, not grep. Two store misses = switch tools, not words. When the answer depends on BEHAVIOR, read the cited range — that is the point of the location. Before a human acts on a citation: `ctx-optimize verify \"<label or file:L10-L20>\"`.", len(nodes))
	}
	t0 := time.Now()
	cw := &countingWriter{w: stdout}
	stdout = cw
	defer func() { served(s, "hook-context", "", 1, cw, t0) }()
	// Two wire formats: the Claude hook contract (also understood by Codex
	// and Devin — the ecosystem converged on it) and Copilot's sessionStart
	// contract. Plain text is Claude-only, so JSON is the default.
	switch f.strs["format"] {
	case "copilot":
		return emit(stdout, map[string]string{"additionalContext": msg})
	case "text":
		fmt.Fprintln(stdout, msg)
		return nil
	default:
		return emit(stdout, map[string]any{
			"hookSpecificOutput": map[string]string{
				"hookEventName":     "UserPromptSubmit",
				"additionalContext": msg,
			},
		})
	}
}

// affectedIndexBudget caps the index lookups (EdgesTo + NodeByID calls) an
// indexed blast-radius walk may make before it hands the question to the full
// path. The check runs per level BEFORE the level is paid for (analyze's plan
// hook), so an oversized walk is refused as soon as a level reveals its size,
// having spent only the earlier, under-budget levels. Measured on linux
// (2026-09-14), ~12-20 µs per lookup against a ~3.4 s full load: a
// post-payment 150k cap had sent `affected kfree --include-ambiguous --depth 3`
// (109,860 rows) from 3.6 s to 6.9 s. Walks under the cap answer in
// milliseconds; walks over it pay at most what their earlier levels cost.
const affectedIndexBudget = 25000

var errIndexBudget = errors.New("indexed walk exceeded its budget")

func cmdAffected(args []string, stdout, stderr io.Writer) error {
	f := parseFlags(args)
	if len(f.args) != 1 {
		return fmt.Errorf(`usage: ctx-optimize affected "X" [--depth N] [--relation R] [--root]`)
	}
	depth := 2
	if v, ok := f.strs["depth"]; ok {
		if d, err := strconv.Atoi(v); err == nil {
			depth = d
		}
	}
	var relations []string
	if r, ok := f.strs["relation"]; ok {
		relations = append(relations, r)
	}

	// Index fast path — same contract as card's: answer only what it can prove
	// identical, hand everything else to the full load below unchanged. That
	// includes a node filter (--kind and friends): its disclosure is measured
	// against every node in the store, which a point lookup never reads.
	// The blast radius is a reverse walk from ONE node, so on linux it needs a
	// few hundred edge lookups, not 2.85M nodes and 5.5M edges parsed first.
	var nodes []schema.Node
	var edges []schema.Edge
	var sc *scope
	var storeRoot string
	var target *schema.Node
	var impacts []analyze.Impact
	var aerr error
	var via string
	scopeNote := ""
	fast := false
	if pred, perr := graphfilter.ParsePred(f.strs); perr == nil && pred.Empty() {
		if l, ok := locate(f); ok {
			if l.err != nil {
				aerr, fast = l.err, true
			} else if impacts, ok = l.affected(f, depth, relations); ok {
				if into, ierr := l.incoming(l.found.ID); ierr == nil {
					target, via, edges, storeRoot, scopeNote, fast = l.found, l.via, into, l.storeRoot, l.scopeNote, true
					if scopeNote == "" { // repo-wide: the boundary note does not apply
						sc = l.sc
					}
				}
			}
			l.Close()
		}
	}
	if !fast {
		target, impacts = nil, nil
		var err error
		nodes, edges, sc, storeRoot, err = loadGraphScoped(f)
		if err != nil {
			return err
		}
	}
	t0 := time.Now()
	cw := &countingWriter{w: stdout}
	stdout = cw
	st, _ := openStoreRO(f)
	defer func() { served(st, "affected", f.args[0], 1, cw, t0) }()
	if !fast {
		target, via, impacts, aerr = analyze.AffectedVia(nodes, edges, f.args[0], depth, relations, ambOpts(f)...)
		if id, ok := fuzzyPick(aerr, f); ok {
			target, _, impacts, aerr = analyze.AffectedVia(nodes, edges, id, depth, relations, ambOpts(f)...)
			via = "fuzzy"
		}
	}
	// Module-scope miss: the symbol likely lives in a sibling module —
	// answer repo-wide and say where it was (mirrors cmdCard).
	if aerr != nil && sc != nil && sc.kind == scopeModule {
		if fn, fe, ferr := federatedAll(sc, storeRoot); errors.Is(ferr, errServerBusy) {
			return ferr // not the same as "not found"
		} else if ferr == nil {
			if t2, v2, i2, err2 := analyze.AffectedVia(fn, fe, f.args[0], depth, relations, ambOpts(f)...); err2 == nil {
				via = v2
				scopeNote = fmt.Sprintf("[not in %s — found in %s]", sc.moduleName, moduleOwnerOf(sc, t2.Source))
				target, impacts, aerr = t2, i2, nil
				sc = nil // repo-wide now: the boundary note no longer applies
				edges = fe
			}
		}
	}
	if aerr != nil {
		return aerr
	}
	// Post-filter the blast set by the shared predicate (e.g. --kind test →
	// "which impacted nodes are tests"). Node-dims only; ordering preserved.
	var disc *graphfilter.Disclosure
	if pred, perr := graphfilter.ParsePred(f.strs); perr != nil {
		return perr
	} else if !pred.Empty() {
		kept := impacts[:0:0]
		for _, im := range impacts {
			if pred.MatchNode(im.Node) {
				kept = append(kept, im)
			}
		}
		impacts = kept
		// The blast set is post-filtered on NODE dims only, so the disclosure
		// speaks about nodes and is measured against the whole store.
		disc = newDiscloser(pred, nodes, nil, true, false).explain(len(impacts) == 0)
	}
	note := ""
	if sc != nil && sc.kind == scopeModule && crossModuleEcho(sc, storeRoot, target.Label) {
		note = boundaryNote
	}
	into := edgesInto(edges, target.ID)
	un, unplaced := unattributedFor(analyze.CardFor(target, "", into), into, impacts), ""
	if un != nil {
		unplaced = un.text
	}
	if f.bools["ndjson"] {
		emitDisclosure(stderr, disc)
		if viaNote(via) {
			fmt.Fprintf(stderr, "[resolved via %s → %s]\n", via, target.ID)
		}
		enc := json.NewEncoder(stdout)
		for _, im := range impacts {
			if err := enc.Encode(im); err != nil {
				return err
			}
		}
		fmt.Fprint(stderr, unplaced)
		return nil
	}
	if f.bools["json"] {
		out := map[string]any{"target": target, "affected": impacts}
		if viaNote(via) {
			out["resolved_via"] = via
		}
		if analyze.UntrackedNote(target) != "" {
			out["callers_incomplete"] = true
		}
		if note != "" {
			out["note"] = note
		}
		if scopeNote != "" {
			out["scope"] = scopeNote
		}
		if un != nil {
			out["unattributed"] = un
		}
		emitDisclosure(stderr, disc)
		return emit(stdout, out)
	}
	if scopeNote != "" {
		fmt.Fprintln(stdout, scopeNote)
	}
	if viaNote(via) {
		fmt.Fprintf(stdout, "[resolved via %s → %s]\n", via, target.ID)
	}
	if n := analyze.UntrackedNote(target); n != "" {
		fmt.Fprintln(stdout, n)
	}
	fmt.Fprintf(stdout, "changing %s impacts %d nodes (depth %d):\n", target.Label, len(impacts), depth)
	maybes := 0
	for _, im := range impacts {
		// A widened row must never look like a fact. The marker rides on the
		// row itself, not just a footer, because rows get copied one at a time.
		mark := " "
		if im.Confidence == schema.Ambiguous {
			mark = "?"
			maybes++
		}
		fmt.Fprintf(stdout, " %sd%d %s  [%s]  via %s on %s\n", mark, im.Depth, im.Node.Label, im.Node.Kind, im.Via, im.DependsOn)
	}
	if maybes > 0 {
		fmt.Fprintf(stdout, "? %d of these arrived on an AMBIGUOUS edge (--include-ambiguous): candidates, NOT facts. Verify before acting.\n", maybes)
	}
	if note != "" {
		fmt.Fprintln(stdout, note)
	}
	fmt.Fprint(stdout, unplaced)
	fmt.Fprint(stdout, disc.Block())
	return nil
}

// cmdReport — one call for "explain this repo to me": subsystems, hubs, the
// seams between subsystems, and what the graph could NOT resolve. The last
// section is the one no comparable tool prints; see internal/analyze/report.go
// for why we report gaps instead of graphify-style "surprising connections".
func cmdReport(args []string, stdout, stderr io.Writer) error {
	f := parseFlags(args)
	nodes, edges, err := loadGraph(f)
	if err != nil {
		return err
	}
	t0 := time.Now()
	cw := &countingWriter{w: stdout}
	stdout = cw
	st, _ := openStoreRO(f)
	defer func() { served(st, "report", "", 1, cw, t0) }()
	var disc *graphfilter.Disclosure
	if pred, perr := graphfilter.ParsePred(f.strs); perr != nil {
		return perr
	} else if !pred.Empty() {
		all, allE := nodes, edges
		nodes, edges = graphfilter.Apply(nodes, edges, pred)
		disc = newDiscloser(pred, all, allE, true, true).explain(len(nodes) == 0 || len(edges) == 0)
	}
	r := analyze.Report(nodes, edges)
	if f.bools["json"] {
		emitDisclosure(stderr, disc)
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(r)
	}
	fmt.Fprint(stdout, analyze.RenderReport(r))
	fmt.Fprint(stdout, disc.Block())
	return nil
}

func cmdHubs(args []string, stdout, stderr io.Writer) error {
	f := parseFlags(args)
	nodes, edges, err := loadGraph(f)
	if err != nil {
		return err
	}
	t0 := time.Now()
	cw := &countingWriter{w: stdout}
	stdout = cw
	st, _ := openStoreRO(f)
	defer func() { served(st, "hubs", "", 1, cw, t0) }()
	top := 10
	if v, ok := f.strs["top"]; ok {
		if n, err := strconv.Atoi(v); err == nil {
			top = n
		}
	}
	// Pre-filter so hubs rank WITHIN the kind (e.g. --kind file → top file
	// hubs), not "top hubs, keep files".
	var disc *graphfilter.Disclosure
	if pred, perr := graphfilter.ParsePred(f.strs); perr != nil {
		return perr
	} else if !pred.Empty() {
		all, allE := nodes, edges
		nodes, edges = graphfilter.Apply(nodes, edges, pred)
		disc = newDiscloser(pred, all, allE, true, true).explain(len(nodes) == 0 || len(edges) == 0)
	}
	hubs := analyze.Hubs(nodes, edges, top, ambOpts(f)...)
	if f.bools["ndjson"] {
		emitDisclosure(stderr, disc)
		enc := json.NewEncoder(stdout)
		for _, h := range hubs {
			if err := enc.Encode(h); err != nil {
				return err
			}
		}
		return nil
	}
	if f.bools["json"] {
		emitDisclosure(stderr, disc)
		return emit(stdout, map[string]any{"hubs": hubs})
	}
	for _, h := range hubs {
		fmt.Fprintf(stdout, "%4d (%d in / %d out)  %s  [%s]  %s\n", h.In+h.Out, h.In, h.Out, h.Node.Label, h.Node.Kind, h.Node.Source)
	}
	fmt.Fprint(stdout, disc.Block())
	return nil
}

// cmdWiki builds the deterministic markdown wiki from the graph. Since ADR
// 2026-07-27-wiki-off-by-default this verb IS the wiki: gathers no longer
// generate one unless asked (`--wiki`, or `"wiki": true` in the config).
//
// --delete removes it. It exists because the flip leaves real pages on disk in
// every repo that gathered before the upgrade, and those pages now go stale
// silently. The alternative users would otherwise reach for is `store delete`,
// which drops the whole graph — 2.85M nodes on linux — plus a re-gather, to
// reclaim an artifact they were not using. A stale wiki also is not free: the
// manifest walk re-hashes it on every gather (≈1.1s at linux's 60k pages), so
// "leave it and ignore it" keeps costing something.
//
// Scoped by construction: wiki/ is self-contained, nothing outside it links in,
// and this verb rebuilds it in full from the graph.
func cmdWiki(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	s, err := openStore(f)
	if err != nil {
		return err
	}
	if f.bools["delete"] {
		return deleteWiki(s, f.strs["store"], stdout)
	}
	s, release, err := s.Hold()
	if err != nil {
		return err
	}
	defer release()
	pages, err := wiki.Generate(s)
	if err != nil {
		return err
	}
	if _, err := s.UpdateManifest(); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "wiki: %d pages → %s\n", pages, filepath.Join(s.Dir, "wiki"))
	return nil
}

// deleteWiki removes THIS store's wiki/ and nothing else, then refreshes the
// manifest so the pages stop being fingerprinted on every later gather.
//
// No confirmation prompt, unlike `store delete`. The blast radius is one
// derived directory that `ctx-optimize wiki` reconstructs from the graph in
// under a second — the asymmetry that makes `store delete` ask (an expensive,
// slow re-gather) does not exist here.
func deleteWiki(s *store.Store, storeFlag string, stdout io.Writer) error {
	dir := filepath.Join(s.Dir, "wiki")
	// index.md, not the directory: store.New pre-creates an empty wiki/ in
	// every store, so its presence proves nothing (see wikiStaleness).
	if _, err := os.Stat(filepath.Join(dir, "index.md")); err != nil {
		fmt.Fprintf(stdout, "wiki: nothing to delete — no wiki in %s\n", s.Dir)
		return nil
	}
	s, release, err := s.Hold()
	if err != nil {
		return err
	}
	defer release()
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if _, err := s.UpdateManifest(); err != nil {
		return err
	}
	root, rerr := store.Root(storeFlag)
	if rerr == nil {
		if aerr := audit.Append(root, audit.Line{
			Actor: "cli", Action: "wiki.delete", Target: s.Dir,
		}); aerr != nil {
			fmt.Fprintf(stdout, "warning: wiki deleted but audit log not written: %v\n", aerr)
		}
	}
	fmt.Fprintf(stdout, "wiki: deleted → %s\n", dir)
	fmt.Fprintln(stdout, "the graph is untouched; rebuild any time with `ctx-optimize wiki`")
	return nil
}

// cmdMerge combines module stores into one merged view — the multi-module
// answer: per-module graphs stay canonical, a merged store is derived and
// re-derivable. Sources are store keys (folder names under the root) or
// repo paths.
func cmdMerge(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	into := store.SanitizeKey(f.strs["into"])
	if into == "" || len(f.args) == 0 {
		return fmt.Errorf("usage: ctx-optimize merge <module|path>... --into <name>")
	}
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	target, err := store.Open(root, into)
	if err != nil {
		return err
	}
	// Every source is read first, each under its own lock, and only then is the
	// target locked: a merge never holds two locks (internal/store/lock.go).
	var keys []string
	var batches []*schema.Batch
	for _, src := range f.args {
		var key string
		if fi, err := os.Stat(src); err == nil && fi.IsDir() {
			// A dir resolves through the SAME scope resolution as every verb
			// (ADR 2026-07-19-merge-nested-module-keys): a declared module dir
			// yields its nested store key (mono/services/api); a standalone
			// dir falls back to config name > basename exactly as before.
			sc, err := resolveScope(&flags{strs: map[string]string{"path": src}, bools: map[string]bool{}})
			if err != nil {
				return err
			}
			key = sc.storeKey
		} else {
			// Bare name: try the store-relative path form first (slashes
			// preserved — how fan-out keys nested module stores), then the
			// flattened single-segment form.
			key = store.SanitizeKeyPath(src)
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(key), "graph")); err != nil {
				key = store.SanitizeKey(src)
			}
		}
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(key), "graph")); err != nil {
			return fmt.Errorf("no module %q in %s — run `ctx-optimize add` there first", key, root)
		}
		ss, err := store.Open(root, key)
		if err != nil {
			return err
		}
		// Original producer metadata survives — Merge only stamps when absent.
		b := &schema.Batch{Producer: "merge:" + key}
		if err := ss.Locked(func(ss *store.Store) (err error) {
			if b.Nodes, err = ss.Nodes(); err != nil {
				return err
			}
			b.Edges, err = ss.Edges()
			return err
		}); err != nil {
			return err
		}
		keys, batches = append(keys, key), append(batches, b)
	}
	target, release, err := target.Hold()
	if err != nil {
		return err
	}
	defer release()
	totalN, totalE := 0, 0
	for i, b := range batches {
		n, e, err := target.Merge(b)
		if err != nil {
			return err
		}
		totalN += n
		totalE += e
		fmt.Fprintf(stdout, "merged %s: %d new nodes, %d new edges\n", keys[i], n, e)
	}
	if _, err := target.UpdateManifest(); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "merged → %s (%d nodes, %d edges added)\n", target.Dir, totalN, totalE)
	return nil
}

// cmdExport dumps the graph for other tools: json (default), dot (Graphviz),
// graphml (yEd/Gephi/networkx), csv (nodes.csv + edges.csv), obsidian (a
// wikilinked vault — requires --out DIR), or all (every format under --out DIR).
func cmdExport(args []string, stdout, stderr io.Writer) error {
	f := parseFlags(args)
	s, err := openStoreRO(f)
	if err != nil {
		return err
	}
	nodes, err := s.Nodes()
	if err != nil {
		return err
	}
	edges, err := s.Edges()
	if err != nil {
		return err
	}
	// Native filter flags (ADR 2026-07-24): narrow both streams through the
	// shared core before any format is written — no jq needed. Bare `export`
	// with no filter flags is byte-identical to before (non-breaking).
	pred, perr := graphfilter.ParsePred(f.strs)
	if perr != nil {
		return perr
	}
	allN, allE := nodes, edges
	nodes, edges = graphfilter.Apply(nodes, edges, pred)
	// export's stdout is a DATA DOCUMENT in any of six formats (and may be a
	// file via --out), so the disclosure always goes to stderr as JSON.
	// Apply leaves a stream untouched when the predicate names no dimension
	// for it, so "empty" means EITHER stream came back empty — a --kind that
	// wipes every node still leaves the edge stream whole.
	emitDisclosure(stderr, newDiscloser(pred, allN, allE, true, true).explain(len(nodes) == 0 || len(edges) == 0))
	out := f.strs["out"]
	format := f.strs["format"]
	if format == "" {
		format = "json"
	}
	// --ndjson: one record per line (nodes then edges), OS-native filterable.
	if f.bools["ndjson"] {
		var w io.Writer = stdout
		if out != "" {
			file, ferr := os.Create(out)
			if ferr != nil {
				return ferr
			}
			defer file.Close()
			w = file
		}
		enc := json.NewEncoder(w)
		for _, n := range nodes {
			if err := enc.Encode(n); err != nil {
				return err
			}
		}
		for _, e := range edges {
			if err := enc.Encode(e); err != nil {
				return err
			}
		}
		return nil
	}
	switch format {
	case "json", "dot", "graphml":
		var w io.Writer = stdout
		if out != "" {
			file, err := os.Create(out)
			if err != nil {
				return err
			}
			defer file.Close()
			w = file
		}
		switch format {
		case "json":
			return emit(w, map[string]any{"nodes": nodes, "edges": edges})
		case "dot":
			return writeDOT(w, nodes, edges)
		default:
			return export.GraphML(w, nodes, edges)
		}
	case "csv":
		if out == "" {
			// No --out: both tables to stdout as labeled sections.
			fmt.Fprintln(stdout, "# nodes.csv")
			var eb bytes.Buffer
			if err := export.CSV(stdout, &eb, nodes, edges); err != nil {
				return err
			}
			fmt.Fprintln(stdout, "# edges.csv")
			_, err := eb.WriteTo(stdout)
			return err
		}
		if err := os.MkdirAll(out, 0o755); err != nil {
			return err
		}
		if err := writeCSVFiles(out, nodes, edges); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "wrote %s\nwrote %s\n", filepath.Join(out, "nodes.csv"), filepath.Join(out, "edges.csv"))
		return nil
	case "obsidian":
		if out == "" {
			return fmt.Errorf("export --format obsidian requires --out DIR (the vault directory)")
		}
		files, err := export.Obsidian(out, nodes, edges)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "wrote %s (obsidian vault, %d files)\n", out, files)
		return nil
	case "all":
		if out == "" {
			return fmt.Errorf("export --format all requires --out DIR")
		}
		if err := os.MkdirAll(out, 0o755); err != nil {
			return err
		}
		writeArtifact := func(name string, render func(io.Writer) error) error {
			p := filepath.Join(out, name)
			file, err := os.Create(p)
			if err != nil {
				return err
			}
			defer file.Close()
			if err := render(file); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "wrote %s\n", p)
			return nil
		}
		if err := writeArtifact("graph.json", func(w io.Writer) error {
			return emit(w, map[string]any{"nodes": nodes, "edges": edges})
		}); err != nil {
			return err
		}
		if err := writeArtifact("graph.dot", func(w io.Writer) error { return writeDOT(w, nodes, edges) }); err != nil {
			return err
		}
		if err := writeArtifact("graph.graphml", func(w io.Writer) error { return export.GraphML(w, nodes, edges) }); err != nil {
			return err
		}
		if err := writeCSVFiles(out, nodes, edges); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "wrote %s\nwrote %s\n", filepath.Join(out, "nodes.csv"), filepath.Join(out, "edges.csv"))
		vault := filepath.Join(out, "obsidian")
		files, err := export.Obsidian(vault, nodes, edges)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "wrote %s (obsidian vault, %d files)\n", vault, files)
		return nil
	default:
		return fmt.Errorf("unknown export format %q (json | dot | graphml | csv | obsidian | all)", format)
	}
}

// writeDOT renders the Graphviz form (unchanged from the original inline export).
func writeDOT(w io.Writer, nodes []schema.Node, edges []schema.Edge) error {
	fmt.Fprintln(w, "digraph ctxoptimize {")
	fmt.Fprintln(w, "  rankdir=LR; node [shape=box];")
	for _, n := range nodes {
		fmt.Fprintf(w, "  %q [label=%q];\n", n.ID, n.Label+"\n("+n.Kind+")")
	}
	for _, e := range edges {
		fmt.Fprintf(w, "  %q -> %q [label=%q];\n", e.Source, e.Target, e.Relation)
	}
	_, err := fmt.Fprintln(w, "}")
	return err
}

// writeCSVFiles writes nodes.csv + edges.csv under dir.
func writeCSVFiles(dir string, nodes []schema.Node, edges []schema.Edge) error {
	nf, err := os.Create(filepath.Join(dir, "nodes.csv"))
	if err != nil {
		return err
	}
	defer nf.Close()
	ef, err := os.Create(filepath.Join(dir, "edges.csv"))
	if err != nil {
		return err
	}
	defer ef.Close()
	return export.CSV(nf, ef, nodes, edges)
}

// cmdServe hosts the local dashboard — embedded React app + JSON API over
// the store root. Localhost by default: it is a window onto your store, not
// a service (pass --host to expose the READ side deliberately, e.g. behind a
// tunnel you control — mutation endpoints stay loopback-only regardless).
// The Ops closures below ARE the mutation doors: each one calls the same
// command function the CLI dispatches to, so the dashboard can do nothing
// the CLI couldn't.
func cmdServe(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	if ok, err := serveTeam(f, root, stdout); ok {
		return err
	}
	ops := serveOps(f.strs["store"])
	host := f.strs["host"]
	if host == "" {
		host = "127.0.0.1"
	}
	port := f.strs["port"]
	if port == "" {
		port = "4747"
	}
	addr := net.JoinHostPort(host, port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	// If a repo path was given, land the browser on that module directly.
	link := "http://" + addr + "/"
	if p := f.strs["path"]; p != "" {
		pc, _ := project.Load(p)
		key, _ := identityKey(p, pc.Name)
		if key != "" {
			link += "?module=" + key
		}
	}
	fmt.Fprintf(stdout, "dashboard: %s  (store root: %s) — Ctrl-C to stop\n", link, root)
	return http.Serve(ln, dashboard.NewHandler(root, ops))
}

// serveOps builds the dashboard's mutation doors. storeFlag rides into every
// closure so a --store override applies to dashboard-triggered verbs too.
func serveOps(storeFlag string) *dashboard.Ops {
	withStore := func(args []string) []string {
		if storeFlag != "" {
			return append(args, "--store", storeFlag)
		}
		return args
	}
	return &dashboard.Ops{
		Scan: func(path string) (*scan.Result, error) {
			cfg, err := project.Load(path)
			if err != nil {
				return nil, err
			}
			opts := scan.Options{}
			if cfg.Scan != nil {
				opts = *cfg.Scan
			}
			return scan.Scan(path, opts)
		},
		OnboardConfirm: func(path, name string, modules []string, out io.Writer) error {
			if name != "" {
				cfg, err := project.Load(path)
				if err != nil {
					return err
				}
				if cfg.Name != name {
					cfg.Name = name
					if err := project.Save(path, cfg); err != nil {
						return err
					}
				}
			}
			initArgs := []string{"--path", path}
			if len(modules) > 0 {
				initArgs = append(initArgs, "--scan", "--yes", "--modules", strings.Join(modules, ","))
			}
			if err := cmdInit(withStore(initArgs), out); err != nil {
				return err
			}
			return cmdAdd(withStore([]string{"--path", path}), out, strings.NewReader(""))
		},
		Gather: func(path string, out io.Writer) error {
			return cmdAdd(withStore([]string{"--path", path}), out, strings.NewReader(""))
		},
		RemoteSync: func(path, verb string, out io.Writer) error {
			return cmdRemote(append([]string{verb}, withStore([]string{"--path", path})...), out)
		},
		AddPack: func(axis, path, source string, global bool, out io.Writer) error {
			// Same door as `ctx-optimize routes add` / `manifests add`: build
			// the CLI args and dispatch to the exact command func. Route/
			// manifest packs live in dirs (repo or machine), not the store, so
			// no --store threading is needed.
			args := []string{"add", source}
			if path != "" {
				args = append(args, "--path", path)
			}
			if global {
				args = append(args, "--global")
			}
			switch axis {
			case "routes":
				return cmdRoutes(args, out)
			case "manifests":
				return cmdManifests(args, out)
			default:
				return fmt.Errorf("unknown pack axis %q (routes|manifests)", axis)
			}
		},
	}
}

// cmdLog prints the append-only mutation audit (<store-root>/audit.ndjson) —
// read-only, creates nothing.
func cmdLog(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	lines, err := audit.List(root)
	if err != nil {
		return err
	}
	if f.bools["json"] {
		if lines == nil {
			lines = []audit.Line{}
		}
		return emit(stdout, lines)
	}
	if len(lines) == 0 {
		fmt.Fprintln(stdout, "no changes recorded yet — mutations (dashboard or `config` set) append to "+audit.Path(root))
		return nil
	}
	for _, l := range lines {
		hashes := ""
		if l.BeforeHash != "" || l.AfterHash != "" {
			hashes = "  " + shortSHA(l.BeforeHash) + "→" + shortSHA(l.AfterHash)
		}
		fmt.Fprintf(stdout, "%s  %-9s %-24s %s%s\n", l.TS, l.Actor, l.Action, l.Target, hashes)
	}
	return nil
}

// cmdRemote is the whole sharing surface: `remote push` / `remote pull` run
// the transport COMMAND declared in the committed config.json —
//
//	{"remote": {"push": "node .ctxoptimize/push.js", "pull": "node .ctxoptimize/pull.js"}}
//
// The binary ships no transport of its own (ADR
// 2026-07-16-scripted-remote-transports — sync bytes move through YOUR
// script): the command owns the copy; the binary resolves scope, hands the
// store context over in env, and fails loudly on a non-zero exit. `remote
// init` is retired — config.json is the single source.
func cmdRemote(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: ctx-optimize remote <push|pull>")
	}
	sub, rest := args[0], args[1:]
	f := parseFlags(rest)
	switch sub {
	case "init", "create":
		return fmt.Errorf("`remote %s` is gone (v0.4) — the remote IS your script now: declare {\"remote\": {\"push\": \"<cmd>\", \"pull\": \"<cmd>\"}} in %s; recipes + ready samples: .ctxoptimize/remote.example.md, push.js.sample, pull.js.sample (written by init)", sub, project.FileName)
	case "push", "pull":
		if len(f.args) > 0 {
			return fmt.Errorf("remote %s takes no arguments — the transport command lives in %s under \"remote\"", sub, project.FileName)
		}
		sc, err := resolveScope(f)
		if err != nil {
			return err
		}
		storeRoot, err := store.Root(f.strs["store"])
		if err != nil {
			return err
		}
		pc, err := project.Load(sc.rootDir)
		if err != nil {
			return err
		}
		run := pc.RemoteCommand(sub)
		if run == "" {
			if pc.Remote != nil && pc.Remote.Empty() {
				return fmt.Errorf("legacy remote config (v0.3 URL form) — transports are scripts now: declare {\"remote\": {\"%s\": \"<shell command>\"}} in %s (see .ctxoptimize/remote.example.md)", sub, project.FileName)
			}
			return fmt.Errorf("no %s command — declare it in %s: {\"remote\": {\"%s\": \"<shell command>\"}} (recipes + samples: .ctxoptimize/remote.example.md, written by init)", sub, project.FileName, sub)
		}
		return runSyncCommand(sub, run, sc, storeRoot, stdout)
	default:
		return fmt.Errorf("unknown remote subcommand %q (push|pull)", sub)
	}
}

// runSyncCommand executes the declared transport command (cwd = the repo
// root, shell line — same trust model as adapters and npm scripts). The
// command OWNS the transport; the store context arrives in env:
//
//	CTX_STORE_DIR     local store tree (push: source / pull: destination, pre-created)
//	CTX_STORE_KEY     the store's key under the store root
//	CTX_SCOPE_PREFIX  module store-key segment when invoked inside a module, else ""
//	CTX_DIRECTION     "push" or "pull" — one script can serve both
//
// Exit != 0 fails the verb; the command's output streams through.
func runSyncCommand(sub, run string, sc *scope, storeRoot string, stdout io.Writer) error {
	dir := filepath.Join(storeRoot, filepath.FromSlash(sc.rootKey))
	if sub == "pull" { // give the command a place to land the tree
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		// The command is the user's script (cp, rsync --inplace, tar -x): it may
		// write files in place, and a file seeded from another checkout's store
		// is a hardlink to it. Give it private copies first.
		if _, err := store.BreakLinks(dir); err != nil {
			return fmt.Errorf("pull: could not unlink seeded files: %w", err)
		}
	}
	prefix := ""
	if sc.kind == scopeModule {
		prefix = sc.syncPrefix() // store-key segment under the root
	}
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/c", run)
	} else {
		cmd = exec.Command("sh", "-c", run)
	}
	cmd.Dir = sc.rootDir
	cmd.Env = append(os.Environ(),
		"CTX_STORE_DIR="+dir,
		"CTX_STORE_KEY="+sc.rootKey,
		"CTX_SCOPE_PREFIX="+prefix,
		"CTX_DIRECTION="+sub,
	)
	cmd.Stdout, cmd.Stderr = stdout, stdout
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s (%s): %w", sub, run, err)
	}
	if sub == "pull" {
		if err := indexPulled(storeRoot, dir); err != nil {
			fmt.Fprintf(stdout, "note: could not build the lookup index (%v) — answers are right but slower; `ctx-optimize sync` rebuilds it\n", err)
		}
	}
	fmt.Fprintf(stdout, "%s done (%s)\n", sub, run)
	return nil
}

// indexPulled builds the lookup index of every store in a pulled tree. An index
// is tied to its graph file's size and time on one machine, so the one a
// transport brings along (if any) is never current here.
func indexPulled(storeRoot, dir string) error {
	var failed []error // one bad module must not leave the others without an index
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() || e.Name() != "nodes.ndjson" || filepath.Base(filepath.Dir(p)) != "graph" {
			return nil
		}
		key, err := filepath.Rel(storeRoot, filepath.Dir(filepath.Dir(p)))
		if err != nil {
			return err
		}
		if s := store.Handle(storeRoot, filepath.ToSlash(key)); !s.IndexCurrent() {
			if err := s.BuildIndex(); err != nil {
				failed = append(failed, fmt.Errorf("%s: %w", key, err))
			}
		}
		return nil
	})
	return errors.Join(append(failed, err)...)
}

// cmdLanguages manages language packs. add: a known name ("kotlin"), any
// tree-sitter grammar dir, or a github URL → <name>.wasm + suggested
// <name>.json in the grammars dir — no shell script, no preinstalled
// toolchain (zig auto-downloads once, sha256-verified). list: embedded
// languages + discovered packs. remove: delete a pack.
func cmdLanguages(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: ctx-optimize languages <add <name|dir|github-url> [--name N] [--ref R] [--out DIR] | list | remove <name>>")
	}
	sub, rest := args[0], args[1:]
	f := parseFlags(rest)
	switch sub {
	case "add", "build": // build = the original verb, same thing
		if len(f.args) != 1 {
			return fmt.Errorf("usage: ctx-optimize languages add <name | grammar-dir | https://github.com/owner/repo> [--name N] [--ref R] [--out DIR]")
		}
		wasmPath, cfgPath, err := grammar.Build(grammar.Options{
			Source: f.args[0], Name: f.strs["name"], OutDir: f.strs["out"], Ref: f.strs["ref"],
		}, stdout)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "pack ready: %s + %s — next `ctx-optimize add` picks it up\n", wasmPath, cfgPath)
		return nil
	case "remove":
		if len(f.args) != 1 {
			return fmt.Errorf("usage: ctx-optimize languages remove <name> [--out DIR]")
		}
		dir := f.strs["out"]
		if dir == "" {
			var err error
			if dir, err = grammar.DefaultGrammarsDir(); err != nil {
				return err
			}
		}
		name := f.args[0]
		removed := false
		for _, file := range []string{name + ".wasm", name + ".json"} {
			p := filepath.Join(dir, file)
			if err := os.Remove(p); err == nil {
				fmt.Fprintf(stdout, "removed %s\n", p)
				removed = true
			}
		}
		if !removed {
			return fmt.Errorf("no pack %q in %s", name, dir)
		}
		return nil
	case "list":
		path, err := resolvePath(f)
		if err != nil {
			return err
		}
		packs, err := code.LoadPacks(path)
		if err != nil {
			return err
		}
		if f.bools["json"] {
			names := []string{}
			for _, l := range code.Languages {
				names = append(names, l.Name)
			}
			pnames := []map[string]string{}
			for _, p := range packs {
				pnames = append(pnames, map[string]string{"name": p.Lang.Name, "wasm": p.WasmPath})
			}
			return emit(stdout, map[string]any{"embedded": names, "packs": pnames})
		}
		fmt.Fprint(stdout, "embedded: ")
		for i, l := range code.Languages {
			if i > 0 {
				fmt.Fprint(stdout, ", ")
			}
			fmt.Fprint(stdout, l.Name)
		}
		fmt.Fprintln(stdout)
		for _, p := range packs {
			fmt.Fprintf(stdout, "pack:     %s (%s)\n", p.Lang.Name, p.WasmPath)
		}
		if len(packs) == 0 {
			fmt.Fprintln(stdout, "packs:    (none)")
		}
		known := make([]string, 0, len(grammar.KnownGrammars))
		for name := range grammar.KnownGrammars {
			known = append(known, name)
		}
		sort.Strings(known)
		fmt.Fprintf(stdout, "addable by name (`ctx-optimize languages add <name>`): %s\n", strings.Join(known, ", "))
		fmt.Fprintln(stdout, "anything else: `ctx-optimize languages add <github-url-of-tree-sitter-grammar>`")
		return nil
	default:
		return fmt.Errorf("unknown languages subcommand %q (add | list | remove)", sub)
	}
}

// cmdInstall: graphify-style per-platform installs with a per-platform
// report. `install` alone = every platform detected on PATH (claude always);
// `--claude/--codex/--copilot/--devin` select platforms; `--skills`/`--hooks`
// narrow what gets installed. Skills land in the two standard dirs
// (~/.claude/skills for claude; ~/.agents/skills shared by codex/copilot/
// devin). The hook exists only for claude — the one supported CLI with a
// hook API; everyone else's trigger is the repo pointer `init` writes.
func cmdInstall(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	if handled, err := installEnableAll(f, args, stdout); handled {
		return err
	}
	return installSurfaces(f, installPlatforms(f), stdout)
}

// installPlatforms is the agents an install acts on: the named ones, else those found.
func installPlatforms(f *flags) []string {
	plats := []string{}
	for _, p := range []string{"claude", "codex", "copilot", "devin", "karya", "opencode", "agy"} {
		if f.bools[p] {
			plats = append(plats, p)
		}
	}
	if len(plats) == 0 { // nothing named: everything detected
		plats = append(plats, "claude")
		for _, p := range []string{"codex", "copilot", "devin", "karya"} {
			if skills.OnPath(p) {
				plats = append(plats, p)
			}
		}
		if skills.OpenCodeFound() { // its binary is often off PATH (~/.opencode/bin)
			plats = append(plats, "opencode")
		}
	}
	return plats
}

// installSurfaces writes the skill, the hook and the global rule for plats.
func installSurfaces(f *flags, plats []string, stdout io.Writer) error {
	recordSeenClients() // ADR 46: explicit install handles every detected client
	ensureShortAlias(stdout)
	doSkills := f.bools["skills"] || !f.bools["hooks"]
	doHooks := f.bools["hooks"] || !f.bools["skills"]

	claudeDir, err := skills.ClaudeOwnSkillDir()
	if err != nil {
		return err
	}
	homeClaudeDir, err := skills.ClaudeSkillDir()
	if err != nil {
		return err
	}
	agentsDir, err := skills.AgentsSkillDir()
	if err != nil {
		return err
	}
	// `skills` and `hooks` settings narrow what we may write — project
	// config first (committed, team-pinned), then machine-global.
	storeRoot, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	gcfg, err := store.LoadGlobalConfig(storeRoot)
	if err != nil {
		return err
	}
	skillsChoice, hooksChoice := gcfg.Skills, gcfg.Hooks
	if sc, err := resolveScope(f); err == nil && sc.cfg != nil {
		if sc.cfg.Skills != "" {
			skillsChoice = sc.cfg.Skills
		}
		if sc.cfg.Hooks != "" {
			hooksChoice = sc.cfg.Hooks
		}
	}
	allowedDirs, err := skills.SkillTargets(skillsChoice)
	if err != nil {
		return err
	}
	allowed := map[string]bool{}
	for _, d := range allowedDirs {
		allowed[d] = true
	}
	allowedHooks, err := skills.HookPlatforms(hooksChoice)
	if err != nil {
		return err
	}
	installed := map[string]bool{}
	skillFor := func(dir string) (string, error) {
		if !allowed[dir] {
			return "", nil
		}
		if installed[dir] {
			return dir, nil
		}
		if err := skills.InstallDir(dir); err != nil {
			return "", err
		}
		installed[dir] = true
		return dir, nil
	}

	for _, plat := range plats {
		skillNote, hookNote := "—", "—"
		dir := agentsDir
		if d, err := skills.SkillDirFor(plat); err == nil {
			dir = d // one copy per client: claude/devin/copilot -> .claude, codex -> .agents (ADR 42)
		}
		if doSkills {
			d, err := skillFor(dir)
			if err != nil {
				return err
			}
			// CLAUDE_CONFIG_DIR: a copy an earlier version left in ~/.claude stays current.
			if plat == "claude" && dir != homeClaudeDir {
				if _, serr := os.Stat(filepath.Join(homeClaudeDir, "SKILL.md")); serr == nil {
					if _, err := skillFor(homeClaudeDir); err != nil {
						return err
					}
				}
			}
			if d == "" {
				skillNote = fmt.Sprintf("skipped (config skills = %s)", strings.ToUpper(orAll(skillsChoice)))
			} else {
				skillNote = "✓ " + d
			}
		}
		if doHooks {
			var p string
			var changed bool
			var err error
			note := ""
			switch {
			case plat == "devin":
				// Devin writes no hook file: it reads the Claude hook AND
				// AGENTS.md natively — say which lane covers it here.
				if len(allowedHooks) > 0 {
					if dp, changed, derr := skills.InstallDevinHooks(); derr != nil {
						note = " · devin post-compaction hooks skipped (" + derr.Error() + ")"
					} else if changed {
						note = " · post-compaction pointer hooks → " + dp
					} else {
						note = " · post-compaction pointer hooks already in " + dp
					}
				}
				switch {
				case allowedHooks["claude"]:
					hookNote = "✓ covered — devin reads the Claude hook in ~/.claude/settings.json natively" + note
				case len(allowedHooks) > 0:
					hookNote = "✓ covered — devin reads AGENTS.md + ~/.agents/skills natively" + note
				default:
					hookNote = "covered by AGENTS.md alone (global config hooks = NONE)"
				}
			case plat == "karya":
				// Karya has no prompt/session hook of ours: it reads AGENTS.md and
				// ~/.agents/skills natively, and the opt-in --compress lane below
				// writes ~/.karya/karya.json (hooks = ALL only).
				hookNote = "✓ covered — reads AGENTS.md + ~/.agents/skills natively"
			case plat == "agy":
				// AGY (EXPERIMENTAL) reads AGENTS.md natively; the opt-in --compress lane
				// below writes its owner entry in ~/.gemini/config/hooks.json (hooks = ALL).
				hookNote = "✓ covered — reads AGENTS.md natively"
			case plat == "opencode":
				// OpenCode has no prompt/session hook of ours either: it reads AGENTS.md
				// and ~/.claude/skills natively, and the opt-in --compress lane below
				// writes its plugin (hooks = ALL only; ADR 2026-12-06-opencode-host).
				hookNote = "✓ covered — reads AGENTS.md + ~/.claude/skills natively"
			case !allowedHooks[plat]:
				hookNote = fmt.Sprintf("skipped (config hooks = %s)", strings.ToUpper(orAll(hooksChoice)))
			case plat == "claude":
				p, changed, err = skills.InstallClaudeHook()
			case plat == "codex":
				p, changed, err = skills.InstallCodexHook()
				note = " · trust it once: run `/hooks` inside codex"
			case plat == "copilot":
				p, changed, err = skills.InstallCopilotHook()
				note = " · sessionStart (its prompt event can't inject context)"
			}
			if plat != "devin" && plat != "karya" && plat != "opencode" && plat != "agy" && allowedHooks[plat] {
				switch {
				case err != nil:
					hookNote = fmt.Sprintf("skipped (%v)", err)
				case changed:
					hookNote = "✓ → `ctx-optimize hook-context` (" + p + ")" + note
				default:
					hookNote = "✓ already installed (" + p + ")" + note
				}
			}
		}
		label := plat
		if plat == "karya" {
			label = "host"
		}
		fmt.Fprintf(stdout, "%-9s skill %s\n%-9s hook  %s\n", label, skillNote, "", hookNote)
		// Opt-in lifecycle hooks (ADR 40). Never part of the default install.
		if f.bools["compress"] || f.bools["session-check"] {
			for _, line := range installLifecycle(plat, f.bools["compress"], f.bools["session-check"]) {
				if plat == "karya" {
					if kp, err := skills.KaryaConfigPath(); err == nil {
						line = strings.ReplaceAll(line, kp, "host config")
					}
				}
				fmt.Fprintf(stdout, "%-9s %s\n", "", line)
			}
		}
	}
	if f.bools["compress"] {
		if root, rerr := store.Root(f.strs["store"]); rerr == nil {
			cwd, _ := os.Getwd()
			st := switches.Load(root, cwd)
			if !st.Effective(switches.InputCompression).On || !st.Effective(switches.ImageCompression).On {
				fmt.Fprintln(stdout, "\ncompression is installed but OFF — run: ctx-optimize config input-compress on  (or input-compress text on / input-compress image on; add --project for this repo only)")
			}
		}
	}
	// GLOBAL always-on rule — the standing instruction across every repo:
	// use the store before grep where one exists, and OFFER to create the
	// config where none does. Written to the user's global agent-instruction
	// files for the installed platforms (claude→~/.claude/CLAUDE.md,
	// codex→~/.codex/AGENTS.md), mirroring how the skill installs globally.
	if doSkills {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		var gtargets []string
		for _, plat := range plats {
			switch plat {
			case "claude":
				if allowed[claudeDir] {
					own := filepath.Join(filepath.Dir(skills.ClaudeSettingsPath(home)), "CLAUDE.md")
					gtargets = append(gtargets, own)
					// A rule an earlier version wrote in ~/.claude is refreshed, never added.
					if old := filepath.Join(home, ".claude", "CLAUDE.md"); old != own && project.HasGlobalPointer(old) {
						gtargets = append(gtargets, old)
					}
				}
			case "codex":
				if allowed[agentsDir] {
					gtargets = append(gtargets, filepath.Join(home, ".codex", "AGENTS.md"))
				}
			}
		}
		if len(gtargets) > 0 {
			written, err := project.EnsureGlobalPointer(gtargets)
			if err != nil {
				return err
			}
			if len(written) > 0 {
				fmt.Fprintf(stdout, "\nglobal rule: added the always-on \"knowledge graph before grep\" block to %s\n", strings.Join(written, ", "))
			} else {
				fmt.Fprintf(stdout, "\nglobal rule: already present (%s)\n", strings.Join(gtargets, ", "))
			}
		}
	}
	fmt.Fprintf(stdout, "\nper-repo trigger: run `ctx-optimize init` in each repo — writes the CLAUDE.md + AGENTS.md pointer block (commit them; the whole team's agents inherit it)\n")
	return nil
}

// cmdUpdate: binary first, then surfaces. The binary lane is the one
// sanctioned network moment besides `grammar build`'s zig download — it runs
// ONLY because the user invoked `update`, never in the background. Channel
// picks the mechanism: npm installs delegate to `npm install -g` (keeps the
// wrapper's optionalDependencies in sync), goreleaser standalone binaries
// self-swap from GitHub Releases (sha256-verified), dev builds and anything
// unrecognized are left alone. Surfaces (skills + hooks + global rule) then
// refresh from whichever binary is current — via a subprocess when the
// binary just changed, so the NEW bundle lands, else in-process.
// `--check` reports without touching anything.
func cmdUpdate(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	apiBase := envOr("CTX_OPTIMIZE_UPDATE_API", "https://api.github.com")
	dlBase := envOr("CTX_OPTIMIZE_UPDATE_DL", "https://github.com")

	exe, err := os.Executable()
	if err == nil {
		if r, err := filepath.EvalSymlinks(exe); err == nil {
			exe = r
		}
	}

	updated := false
	switch {
	case version.Version == "0.0.0-dev":
		fmt.Fprintln(stdout, "binary: dev build — self-update skipped (rebuild from source)")
	default:
		latest, err := selfupdate.Latest(apiBase)
		switch {
		case err != nil:
			fmt.Fprintf(stdout, "binary: update check failed (%v) — continuing with the surfaces\n", err)
		case !selfupdate.Newer(version.Version, latest):
			fmt.Fprintf(stdout, "binary: up to date (ctx-optimize %s)\n", version.Version)
		case f.bools["check"]:
			fmt.Fprintf(stdout, "binary: %s available (current %s) — run `ctx-optimize update` to apply\n", latest, version.Version)
		case selfupdate.Channel(exe) == "npm":
			fmt.Fprintf(stdout, "binary: %s available — npm-managed install, running `npm install -g @muthuishere/ctx-optimize@latest`\n", latest)
			cmd := exec.Command("npm", "install", "-g", "@muthuishere/ctx-optimize@latest")
			cmd.Stdout, cmd.Stderr = stdout, stdout
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("npm install -g: %w", err)
			}
			updated = true
		default:
			fmt.Fprintf(stdout, "binary: %s available (current %s)\n", latest, version.Version)
			if err := selfupdate.Apply(dlBase, latest, exe, stdout); err != nil {
				return err
			}
			updated = true
		}
	}
	if f.bools["check"] {
		return nil
	}

	// Surfaces from the binary that is NOW current.
	if updated {
		bin := exe
		if p, err := exec.LookPath("ctx-optimize"); err == nil {
			bin = p // npm may have moved the platform package; the launcher knows
		}
		sub := []string{"install"}
		for _, p := range []string{"claude", "codex", "copilot", "devin", "karya", "opencode", "agy", "skills", "hooks"} {
			if f.bools[p] {
				sub = append(sub, "--"+p)
			}
		}
		cmd := exec.Command(bin, sub...)
		cmd.Stdout, cmd.Stderr = stdout, stdout
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("refresh surfaces from updated binary: %w", err)
		}
		fmt.Fprintln(stdout, "\nupdated — skills + hooks now match the new binary")
		return nil
	}
	if err := cmdInstall(args, stdout); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "\nskills + hooks now match this binary (ctx-optimize %s)\n", version.Version)
	return nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// cmdUninstall removes everything `install` wrote: the skill dirs, the
// hook files, and the global always-on rule. `--skills` is accepted for
// back-compat but no longer required. Stores and per-repo pointer blocks
// are deliberately untouched — stores are data, and committed pointer
// blocks self-gate on `command -v ctx-optimize`, going inert on machines
// without the binary.
func cmdUninstall(args []string, stdout io.Writer) error {
	recordSeenClients() // ADR 46: a removal must outlive a client the stamp had not seen
	parseFlags(args)    // tolerate --skills and friends
	removed, err := skills.Uninstall()
	if err != nil {
		return err
	}
	for _, t := range removed {
		fmt.Fprintf(stdout, "removed skill: %s\n", t)
	}
	hookFiles, err := skills.RemoveHooks()
	if err != nil {
		return err
	}
	for _, t := range hookFiles {
		fmt.Fprintf(stdout, "removed hook:  %s\n", t)
	}
	// Strip the global always-on rule that install wrote (marker-fenced, so
	// content outside it is preserved; a no-op when it was never installed).
	if home, err := os.UserHomeDir(); err == nil {
		targets := []string{filepath.Join(home, ".claude", "CLAUDE.md"), filepath.Join(home, ".codex", "AGENTS.md")}
		if own := filepath.Join(filepath.Dir(skills.ClaudeSettingsPath(home)), "CLAUDE.md"); own != targets[0] {
			targets = append(targets, own)
		}
		gremoved, err := project.RemoveGlobalPointer(targets)
		if err != nil {
			return err
		}
		for _, t := range gremoved {
			fmt.Fprintf(stdout, "removed global rule from: %s\n", t)
		}
	}
	// The first-run stamp deliberately SURVIVES uninstall — it is the record
	// that says "we already did this once", and the next verb reads it before
	// deciding whether to auto-install. Deleting it here would make the very
	// next command put back what the user just removed: an undo that undoes
	// itself. Say so out loud rather than leaving an unexplained file behind
	// (firstrun.go, ADR 2026-08-15-skills-on-by-default D1).
	if stamp, err := firstRunStampPath(); err == nil {
		if _, err := os.Stat(stamp); err == nil {
			fmt.Fprintf(stdout, "kept:          %s — the first-run record. It is what stops the next command reinstalling; delete it to opt back into auto-install\n", stamp)
		}
	}
	fmt.Fprintln(stdout, "stores at ~/ctxoptimize untouched (delete manually if wanted); committed repo pointer blocks go inert without the binary")
	return nil
}

// ---- helpers ----

func emit(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

func usage(w io.Writer) { fmt.Fprint(w, usageText()) }

// usageText is the one command list. `<verb> --help` slices its own block out
// of this text (flagcheck.go: usageBlock), so the two can never disagree.
func usageText() string {
	return strings.ReplaceAll(strings.ReplaceAll(usageTextRaw(), "{{INPUT_COMPRESS_HELP}}", inputCompressHelp()), "{{STORE_HELP}}", storeHelp())
}

func usageTextRaw() string {
	return `ctx-optimize — gather once, refresh cheaply, answer from the store.

usage: ctx-optimize <command> [flags]

commands:
  init                        scaffold .ctxoptimize/ + prepare the store (--path, default: cwd)
    --instructions CLAUDE|AGENTS|ALL|NONE
                              which agent files get the pointer block (accepts
                              claude.md/agents.md too); persists to the project
                              config. Re-init never rewrites identical content.
    --scan [--yes] [--depth N] [--modules "globs"]
                              multi-module: scan, confirm, write the FULL found
                              list to config.json modules[] (generated once,
                              yours to edit after)
  scan [--depth N] [--json]   READ-ONLY module discovery: prints every project
                              found + the exact config.json init --scan writes
  config [<key> [<value>]] [--project]
                              settings, git-style two levels: machine-global
                              (~/ctxoptimize/config.json) or --project
                              (.ctxoptimize/config.json, committable);
                              project overrides global
                              instructions CLAUDE|AGENTS|ALL|NONE — files init
                              writes the pointer block into (default ALL)
                              skills CLAUDE|AGENTS|ALL — dirs install --skills
                              writes (default ALL)
                              hooks CLAUDE|AGENTS|ALL|NONE — platform hook
                              files install writes (devin needs none: it reads
                              the Claude hook and AGENTS.md natively)
{{INPUT_COMPRESS_HELP}}
{{STORE_HELP}}
                              output-delegate [on|off] [--claude --devin
                              --opencode --copilot --agy --all] [--dry-run]
                              [--json] — helper agents (subagents), machine-wide.
                              No value = status. No agent flag = every
                              installed agent. Same as delegate <host> on|off
                              external-worker|all on|off — more switches
                              (absent = OFF; all off wins). external-worker is
                              delegate run, stored as output_delegation (that
                              name still works); it is not output-delegate
                              <switch> on|off|unset|inherit [--project|--global]
                              — every switch (input-compress text|image|audit,
                              external-worker, shunt, graph-injection, all);
                              unset removes the key from that ONE file. A read
                              prints the value (stdout) and its source (stderr).
                              A global off on shunt, audit or external-worker
                              is a machine veto a project cannot override.
                              A --project setting never installs hooks (they
                              are machine-wide); it prints the command that does
                              autosync off|lazy|block|unset, wiki on|off|unset
                              (wiki is --project only)
  model <status|test decision|completion>
  delegate <status|run --task-file F [--workspace D] [--resume ID]|cancel ID>
                              OPTIONAL ToolNexus decision/completion models,
                              configured in ONE global file
                              (~/ctxoptimize/config.yaml, sample:
                              config.example.yaml). status = what is
                              configured (credential names only, no dial);
                              test = ONE explicit call via the companion. No
                              other verb calls a model; unconfigured = nothing
                              happens
  up                          THE command — from any state to a store that
                              answers: bare repo → bootstrap (init, monorepos
                              via scan) + gather · fresh clone → pull the
                              team's store (gather fallback) · stale → fast
                              re-gather · fresh → no-op. Idempotent, run it
                              whenever. Recorded sources re-capture after the
                              gather (24h TTL; --sources=always|never ·
                              --strict fails on unset vars · --prune-sources
                              removes undeclared source producers)
  add <ENV_NAME>              native source: the env var's value is a URL, its
                              scheme picks the connector (postgres, mysql,
                              mongodb, redis, kafka, nats, s3, http(s) openapi,
                              or a file path). Resolves env → root .env →
                              ~/.config/ctx-optimize/.env, dials, captures,
                              merges, and records
                              the name in config sources (refreshed on up).
                              Names only on argv — never a raw URL
  add [<path>] [--rebuild]    gather built-ins + every adapter script in
                              .ctxoptimize/adapters/; re-gather prunes stale nodes
                              (--force to allow >50%% shrink); --no-adapters skips
                              scripts; --json door upserts
                              multi-module root: fans out one worker per module
                              [--jobs N] + refreshes the navigator (no auto-merge)
                              --rebuild drops the store(s) first and gathers into
                              an empty one: the guaranteed resync. Needed because
                              Replace is producer-SCOPED, so a RETIRED producer
                              (deleted adapter, removed grammar pack) is never
                              replaced and its nodes survive every incremental
                              gather. A normal add now REPORTS those; a complete
                              --force run prunes them; --rebuild is the certain
                              path. Nested module stores are kept (each module is
                              rebuilt by its own task). Audited
  sync                        fast re-gather of the repo you're in: "add ." minus
                              adapter scripts (code/docs/manifests/git only)
  capture <ENV_NAME>          one source connector → Batch JSON on stdout, no
                              store write (the composition/debug primitive;
                              adapter scripts call it back with their own env)
  adapters <list|run [name]>  the slow lane sync skips: run adapter scripts
                              (DB, docs, queues) on demand — all, or one by
                              name; list also shows recorded sources + schemes
  adapters help <scheme>      setup card: value format, credential/cert params
                              (percent-encoding hints), export example, and the
                              paste-ready add command
  query|ask "<question>"      answer from the local store  [--budget N] [--json]
                              scope = where you ask: module dir → that module,
                              zero hits escalate; root → navigator-ranked
                              federation  [--modules all|a,b] [--root]
  path "A" "B"                shortest path between two nodes  [--json]
  explain "X"                 plain-language node + neighborhood  [--json]
  card "X"                    symbol card: signature, doc, location, callers,
                              callees — cite without opening the file  [--json]
  affected "X"                reverse impact: what breaks if X changes
                              [--depth N] [--relation R] [--json]
  change-plan "X"             ONE composed answer for "I'm about to change X":
                              signature + callers + blast radius + WHICH TESTS
                              TO RUN + co-change history + confidence footer
                              (extracted vs inferred). Replaces a query/card/
                              affected/grep chain  [--depth N] [--json]
  code <run|operations|...>   ONE program chains the read-only verbs in one
                              process (query -> card x N -> change-plan) and
                              returns only what you filter. Ops: ctx.query
                              card change_plan affected path hubs. See: code help
  verify "<claim>" ...        citation check before acting on one: node exists
                              (exact id/label — never fuzzy), file exists, line
                              range in bounds, drift vs gather-time git HEAD.
                              A label naming several definitions is "ambiguous".
                              Claims: node-id | exact-label | file:L10-L20.
                              Exit 0 only when ALL claims hold  [--json]
  hubs                        most-connected nodes (god nodes)  [--top N] [--json]
  drift                       where the boundary surface disagrees: dead
                              contracts (provided, never consumed), env keys
                              read but declared nowhere. FINDINGS only when
                              every leg is EXTRACTED; softer evidence and
                              spelling near-joins are OBSERVED — listed, never
                              accused  [--json] [--strict exits 1 on findings]
  report                      ONE artifact for "explain this repo": subsystems,
                              hubs, the seams BETWEEN subsystems, and — uniquely —
                              what the graph could NOT resolve (unattributed call
                              sites, with the grep that settles them). Facts only:
                              structure never counts an AMBIGUOUS edge  [--json]

  Name resolution on card/explain/affected/path/change-plan is honest by
  default: a bare member name finds its one Type.member definition, and any
  answer about a name you did not type literally says so ([resolved via …]).
  Several definitions, or an identifier that does not exist, print candidates
  and exit 1 (card/explain/affected/change-plan --fuzzy takes the first).
  Only a phrase with spaces is matched by words.

  --include-ambiguous  on card/explain/affected/path/hubs/change-plan: also
  walk AMBIGUOUS edges — the call sites the store REFUSED to attribute
  (a name defined more than once, or a method whose receiver type it could
  not establish). Off by default, so those verbs answer with facts only; a
  method's blast radius is therefore a FLOOR. Turn it on to see the
  shortlist: every widened row is marked '?' and the maybes are listed
  under their own MAYBE heading — they are candidates to verify, never
  facts. edges --relation calls --confidence AMBIGUOUS --to/--from <id>
  lists the same shortlist on its own. (report stays facts-only by
  design: it has a dedicated section for what could not be resolved.)
  wiki                        build the markdown wiki in the store's wiki/ dir
                              (deterministic, from nodes+edges only). OPT-IN
                              since v0.12: gathers skip it — it was 89% of a
                              linux gather and no verb reads it. Turn it on per
                              run with 'add --wiki', or per repo with
                              "wiki": true in .ctxoptimize/config.json.
                              --delete   remove the wiki; the graph is untouched
                                         and this verb rebuilds it
  status                      store facts + freshness vs git HEAD  [--json]
  store gc                    list the stores of linked worktrees whose checkout is
                              gone (dry run); --yes deletes them, audited. Scans the
                              whole store root; never touches a main store or a
                              live worktree's. 'up' prints a one-line note when
                              this repo has any
  store [--json]              what everything we write takes, by kind, the limit and
                              what would go next
  store prune                 apply the limit (config store-max: a percentage of the
                              disk or a size; default 5%, at most 3 GB): dry run
                              lists what would go, --yes deletes, audited. Order: old
                              temp files, saved outputs, build tool and caches, old
                              log lines, stores of deleted worktrees, then least
                              recently used stores; never this repo's store,
                              settings, sign-ins, grammars or a team server's data.
                              up, add, sync and session start clean in the
                              background by themselves (store-auto-prune off stops)
  store delete                delete THIS REPO's stores (the derived graph) — the
                              root store AND every module store, always the whole
                              repo, whichever dir you run it from. A sibling repo
                              is never in scope. Prints the full blast radius,
                              then ASKS [y/N]; off a terminal (pipe, CI) nothing
                              is asked and nothing is deleted — pass --yes to opt
                              in explicitly. .ctxoptimize/ is never touched
                              (committed config, not a cache) — re-gather with
                              'add .', it takes seconds. Audited
  fresh                       is the store current with git HEAD? one-line
                              verdict; exit 0 fresh / 1 stale / 2 unknown /
                              3 PARTIAL (the last gather had producer lanes fail,
                              so the store is INCOMPLETE — a different fix from
                              stale: look at why, don't just re-gather)
                              (agent/hook gate before trusting an answer)  [--json]
  save-result --question Q    record how a store answer worked out
                              [--answer A] [--type query|path|explain|affected]
                              [--nodes "id1,id2"] [--outcome useful|dead_end|corrected]
                              [--correction C]
  reflect                     aggregate saved results (half-life decay) into
                              reflections/LESSONS.md  [--half-life-days N]
                              [--min-corroboration N] [--json]
  merge <module>... --into N  combine module stores into one merged view
  nodes [--kind K] [--file-type FT] [--id-prefix P] [--label S] [--scope S]
        [--where k=v,k~v] [--select f1,f2] [--json|--ndjson]
                              list/filter graph NODES natively — no jq. Table
                              by default; federates across all modules at root.
                              e.g. nodes --kind service --where namespace=prod
  edges [--relation R] [--confidence C] [--from ID] [--to ID] [--id-prefix P]
        [--where k=v] [--select f1,f2] [--json|--ndjson]
                              list/filter graph EDGES natively — no jq.
                              e.g. edges --relation resolves_to
  search <regex>              literal sweep of the SOURCE TREE (not the graph):
        [--ext .go,.ts] [--path dir/] [--count] [--files] [--json]
                              cross-OS (no rg/grep assumed), Go RE2, and the
                              SAME file set as the extractor — gitignore +
                              skip-dirs + size cap — so counts line up with
                              what gather saw. file:line:text by default
  compress [--command C] [--exit-code N] [--file F|stdin]
           [--lines N] [--bytes N]
                              deterministic, RECOVERABLE compression of a large
                              tool output (no model): a small one passes through;
                              a large one is saved byte-for-byte as an artifact and
                              replaced by the first/middle/last three lines, every
                              error/warning/verdict line, original line numbers and
                              "..." between omitted regions. ctx-optimize's own
                              commands (--command) always pass through unchanged
  run [--out FILE] [--append] -- <cmd> [args...]
                              compression at the source: runs the command, keeps its
                              FULL output (saved artifact; --out FILE also gets it,
                              live), prints the same preview the post-tool hook would
                              (failures, verdict lines, exit status, read-lines
                              pointer), exits with the command's own status. One
                              argument is a shell line. Only acts when input
                              compression is on; off = plain pass-through, nothing
                              rewritten. Use it instead of: cmd > log 2>&1; tail log
  read-lines <artifact> --from N [--to M]
                              exact original lines (with their numbers) of a
                              compressed output; never recompressed
  usage --compress [--json] [--session ID]
                              compression numbers: bytes shown/out/saved, est
                              tokens (bytes/4), recoveries, passthrough reasons,
                              top commands, per-session rows (compress.ndjson)
  image shrink <file> [--edge N] [--json]
                              print the path of a copy whose long edge is at most N
                              (default compress.image_max_edge = 1024); a small, odd or
                              unreadable file is printed back unchanged. PNG/JPEG only
  image card <file> [--host claude|devin] [--json]
                              print the OCR card the hook would give the model for this
                              image (ADR 56): OCR text first, then a menu of pixel copies;
                              needs image-mode ocr's engine (see: config input-compress
                              image ocr-check)
  hook post-tool|session-start|user-prompt|pre-tool
                              thin host adapter for lifecycle hooks, run by the host,
                              not by you: post-tool compresses any large tool
                              result (Claude Code, Devin; ADR 54); session-start says so when a repo
                              needs "up"; pre-tool shrinks an image the agent reads (ADR 55). Opt in with
                              install --claude --compress [--session-check]
  services [list] [--json]     effective services registry (SDK-mediated egress:
                              embedded defaults + machine + repo overrides)
  services add <file|url>     validate + install a registry file into
                              ~/ctxoptimize/services/ (network only on this
                              explicit command)
  boundaries [--direction consumes|provides] [--transport T] [--external]
             [--sensitive] [--all] [--json]
                              the system-context answer: what this codebase
                              CALLS OUT TO and what it EXPOSES, grouped by
                              transport, with scope (internal partners live in
                              this workspace), the SECRET flag, tier and a
                              file:line on every line. Dynamic identifiers
                              (os.Getenv(varName)) are counted, not listed —
                              --all lists them. Env var NAMES only, never a
                              value. Replaces: nodes --kind port
  boundaries verify [--json] [--strict] [--record]
                              hold every boundary rule to its own evidence:
                              re-runs each rule's recorded ground truth against
                              THIS repo and reports local recall vs the floor in
                              .ctxoptimize/boundaries-baseline.json (--record
                              writes it). A rule with no sites here is reported
                              unexercised, never passed. --strict exits nonzero
                              on a drop, so CI holds the surface still
  deps [--scope runtime|dev|peer|...] [--importers] [--json|--ndjson]
                              dependencies with scope; --importers adds the
                              files that import each (one command, no jq join)
  export [--format json|dot|graphml|csv|obsidian|all] [--ndjson]
         [--kind K] [--relation R] [--where k=v]
                              dump the graph  [--out FILE|DIR]; filter flags
                              narrow both streams (bare export unchanged)
                              csv: --out DIR → nodes.csv + edges.csv (stdout
                              sections without); obsidian + all REQUIRE --out DIR
                              (all → graph.{json,dot,graphml} + csvs + obsidian/)
  serve|dashboard             local dashboard over the whole store: repos,
                              onboarding, graph viewer, query, settings,
                              change log  [--port 4747] [--host 127.0.0.1]
                              (mutations stay loopback-only even with --host)
                              With ~/ctxoptimize/server.yaml, or CTX_SERVER_DATA=
                              s3://bucket/folder, it is a server for a team
  profile                     where query, card, affected and change-plan ask:
                              local (default) or a team server; lists them
    login NAME URL [--no-browser]
                              sign this machine in to a server, in the browser
    add NAME URL --token '${env:NAME}' [--timeout 3s]
                              define a server; also ${sec:NAME}, ${file:PATH}
    use NAME                  this repo asks NAME from now on (use local: back)
    remove NAME               forget it; one command only: --profile NAME
  server repos                the repos of the team server in the profile
    sync [REPO] [--branch B]  update it now; no REPO = this checkout's branch
    onboard HOST/OWNER/REPO [--branch B] | remove REPO [--branch B]
                              admin token only
  log                         print the mutation audit (<store>/audit.ndjson):
                              ts, actor, action, target, hashes  [--json]
  languages add <name|url>    add a language: known name (kotlin, ruby, lua…)
                              or any tree-sitter grammar dir/github url —
                              compiles a drop-in pack, no toolchain to install
  languages list              embedded + packs + names addable by name
  languages remove <name>     delete a pack
  routes add <name|url>       route pack: scaffold <name>.json in
                              .ctxoptimize/routes/ (--global: ~/ctxoptimize/routes),
                              or install from a github repo / pack-.json url
  routes list                 core route recognizers + discovered packs
  routes remove <name>        delete a route pack (repo first, then global)
  manifests add <name|url>    manifest pack: scaffold <name>.json in
                              .ctxoptimize/manifests/ (--global: ~/ctxoptimize/manifests),
                              or install from a github repo / pack-.json url
  manifests list              core manifest recognizers (npm, maven, csproj/sln,
                              go.mod, gradle, k8s) + discovered packs
  manifests remove <name>     delete a manifest pack (repo first, then global)
  remote push|pull            run the transport COMMAND declared in
                              .ctxoptimize/config.json — the remote IS your
                              script; the binary ships no transport. Env handed
                              to it: CTX_STORE_DIR, CTX_STORE_KEY,
                              CTX_SCOPE_PREFIX (module scope), CTX_DIRECTION.
                              cwd = repo root; non-zero exit fails the verb
  install                     skills + hooks for every agent CLI detected; report per platform
    --claude|--codex|--copilot|--devin|--opencode|--agy   select platforms · --skills / --hooks narrow scope
    --enable-all              also turn on everything optional: compression (text and
                              images), helper agents, large-read gate; --dry-run
                              shows the changes first. Without it they stay off
                              ALSO writes the global always-on rule into
                              ~/.claude/CLAUDE.md + ~/.codex/AGENTS.md. The
                              FIRST run of any verb on a terminal installs the
                              skill + hook alone (never the global rule, never a
                              repo), names every path, and records it; suppressed
                              in CI, off a TTY, or with
                              CTX_OPTIMIZE_NO_AUTO_INSTALL=1
  update                      update EVERYTHING: the binary itself (npm installs
                              via npm, standalone via GitHub Releases, sha256-
                              verified; dev builds left alone), then skills +
                              hooks + global rule from the new binary (exact
                              replace). --check reports without touching anything
  uninstall                   remove skills, hooks, and the global rule
                              (stores + committed repo pointers untouched)
  version                     print version

flags:  --path DIR   module the store is keyed by (default: cwd)
        --store DIR  store root (default: $CTX_OPTIMIZE_STORE or ~/ctxoptimize)

The store lives at ~/ctxoptimize/<repo-name>/ ("name" in config.json overrides).

.ctxoptimize/ (in the repo, commit it):
  config.json    {"name": "my-module", "wiki": true,
                  "remote": {"push": "node .ctxoptimize/push.js",
                             "pull": "node .ctxoptimize/pull.js"}}
                 push/pull are ANY shell line (js, py, sh, or inline)
                 "wiki": true builds the markdown wiki on add/up. Absent =
                 FALSE since v0.12 — the graph is the query source, and the
                 wiki was 89% of a linux gather. The 'wiki' verb builds a
                 complete one on demand; 'add --wiki' forces one per run
  push.js/…      your transport scripts (init writes inert *.sample pair +
                 remote.example.md with git/s3/custom recipes)
  adapters/      drop scripts here — every .js/.py/.sh runs on add and must
                 print batch JSON to stdout (template: example.js.sample)
Secrets stay env-var NAMES in commands and scripts; the shell expands them
at run time (values are never written or printed).

The binary is deterministic: no LLM, no DB, and network ONLY when you ask —
your remote (push/pull), a team server you chose, update (releases), grammar build (zig, once), "model test" and "delegate run" (only if you configured a model, never automatically).
`
}

// neighborsFor returns the store as query's neighbour source ONLY when the
// graph reaching query is the whole graph.
//
// `--where`/`--kind`/scope filters narrow nodes and edges before ranking, and a
// narrowed query must see neighbours from the NARROWED graph. The index knows
// only the complete one, so serving it after a filter would attach edges the
// caller explicitly excluded — a wrong answer, not a slow one. Cheap to get
// right, silent to get wrong.
func neighborsFor(s *store.Store, edgesBefore, edgesAfter int) query.Neighbors {
	if edgesBefore != edgesAfter {
		return nil // narrowed: the scan is the only correct lane
	}
	return s
}
