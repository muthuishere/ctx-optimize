// Package project reads/writes the .ctxoptimize/ directory — the ONE thing
// that lives in the repo itself. It is committable on purpose: config.json
// carries the remote (the push/pull transport COMMANDS) and adapters/
// carries the adapter scripts, so a teammate clones, runs `ctx-optimize
// remote pull`, and the world is there. Nothing else ever touches the repo.
//
//	.ctxoptimize/
//	  config.json      name, remote ({"push": "<cmd>", "pull": "<cmd>"})
//	  push.js/pull.js  the transport scripts those commands run (yours)
//	  adapters/        drop scripts here — `add` runs every *.js/*.py/*.sh
//
// Secrets never appear in the files: commands and scripts reference env-var
// NAMES only; the shell expands them at run time. Values are never written,
// never printed.
package project

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/scan"
	"github.com/muthuishere/ctx-optimize/internal/sources"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

const (
	Dir         = ".ctxoptimize"
	FileName    = Dir + "/config.json"
	AdaptersDir = Dir + "/adapters"
)

// Adapter is a declared producer: any command whose stdout is a schema.Batch.
// Adapters are just scripts ("node .ctxoptimize/adapters/kafka.js") — we run
// them, validate the JSON, and merge; we never interpret them. The command
// runs through the shell, so $VAR/${VAR} expand there naturally.
type Adapter struct {
	Name string `json:"name"`
	Run  string `json:"run"`
}

// runnerByExt maps adapter script extensions to their interpreter. Files in
// adapters/ with any other extension (README.md, *.sample, data files) are
// inert — rename to .js/.py/.sh to arm one.
var runnerByExt = map[string]string{
	".js":  "node",
	".mjs": "node",
	".py":  "python3",
	".sh":  "sh",
}

// AllAdapters merges declared (config) and discovered (dropped-script) adapters
// for a repo, declared names winning.
func AllAdapters(base string) ([]Adapter, error) {
	pc, err := Load(base)
	if err != nil {
		return nil, err
	}
	adapters := append([]Adapter{}, pc.Adapters...)
	declared := map[string]bool{}
	for _, a := range adapters {
		declared[a.Name] = true
	}
	discovered, err := DiscoverAdapters(base)
	if err != nil {
		return nil, err
	}
	for _, a := range discovered {
		if !declared[a.Name] {
			adapters = append(adapters, a)
		}
	}
	return adapters, nil
}

// DiscoverAdapters lists the runnable scripts in .ctxoptimize/adapters/,
// sorted by name. "They can change and do files there": dropping a script in
// IS the registration — no config entry needed.
func DiscoverAdapters(repo string) ([]Adapter, error) {
	entries, err := os.ReadDir(filepath.Join(repo, AdaptersDir))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Adapter
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		runner, ok := runnerByExt[strings.ToLower(filepath.Ext(e.Name()))]
		if !ok {
			continue
		}
		name := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		out = append(out, Adapter{
			Name: name,
			Run:  runner + " " + AdaptersDir + "/" + e.Name(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Remote declares the transport COMMANDS behind `remote push` / `remote
// pull` — the same shape as an adapter's run string: any shell line ("node
// .ctxoptimize/push.js", "python3 sync.py", "sh push.sh", or inline
// rsync+git). The binary ships NO transport of its own (ADR
// 2026-07-16-scripted-remote-transports): the command owns the copy and
// receives the store context in env (CTX_STORE_DIR, CTX_STORE_KEY,
// CTX_SCOPE_PREFIX, CTX_DIRECTION). Committed config — same trust model as
// adapters and npm scripts.
type Remote struct {
	Push string `json:"push,omitempty"`
	Pull string `json:"pull,omitempty"`
}

// UnmarshalJSON tolerates the retired v0.3 forms — a plain URL string or a
// {type,url,credentials} object. They carry no commands, so they load as an
// empty Remote (push/pull report "legacy remote config") instead of
// breaking every Load of an old committed config.
func (r *Remote) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		return nil // legacy URL string — inert
	}
	type alias Remote // shed methods to avoid recursion
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*r = Remote(a)
	return nil
}

// Empty reports a Remote with no commands (unset, or a parsed legacy form).
func (r *Remote) Empty() bool {
	return r == nil || (r.Push == "" && r.Pull == "")
}

// RemoteCommand returns the declared command for "push" or "pull" ("" when
// not declared).
func (c *Config) RemoteCommand(direction string) string {
	if c == nil || c.Remote == nil {
		return ""
	}
	if direction == "push" {
		return c.Remote.Push
	}
	return c.Remote.Pull
}

type Config struct {
	// Name overrides the store module key (default: repo basename) — the
	// folder under ~/ctxoptimize/. Use it for custom module names or when two
	// repos share a basename.
	Name     string    `json:"name,omitempty"`
	Remote   *Remote   `json:"remote,omitempty"`
	Adapters []Adapter `json:"adapters,omitempty"`

	// Sources are native source entries (ADR 2026-07-17): each is an env-var
	// NAME ("DATABASE_URL"), a $-form ("$ORDERS_DB_URL"), or a URL template
	// with embedded $VARs. Values resolve at dial time (process env →
	// root .env → ~/.config/ctx-optimize/.env); literal credentials in a
	// committed entry are a hard error at Load.
	Sources []string `json:"sources,omitempty"`

	// Modules is the generated, owned module list of a multi-module root
	// (written by `init --scan`, hand-editable; globs allowed). Present ⇒
	// this config is a ROOT: `add` fans out and read verbs resolve scope
	// against it.
	Modules []scan.Module `json:"modules,omitempty"`
	// ModuleOf marks an OPT-IN child config inside a module dir: the value
	// is the root store key. The upward walk stops here (self-describing
	// module); most modules have no config at all.
	ModuleOf string `json:"module_of,omitempty"`
	// Scan tunes the generator (`scan` / `init --scan`): depth, extra
	// markers, include/exclude globs.
	Scan *scan.Options `json:"scan,omitempty"`

	// Per-project overrides of the machine-global settings (set via
	// `config <key> <value> --project`); empty means "inherit global".
	// Committable, so a team can pin a repo's behavior.
	Instructions InstructionsChoice `json:"instructions,omitempty"` // CLAUDE|AGENTS|ALL|NONE, or false (no card)
	Skills       string             `json:"skills,omitempty"`       // CLAUDE|AGENTS|ALL
	Hooks        string             `json:"hooks,omitempty"`        // CLAUDE|AGENTS|ALL|NONE

	// Autosync gates lazy code re-sync on a read verb (ADR
	// 2026-07-24-lazy-autosync, lever 3): "off" (default) | "lazy" | "block"
	// (accepts a bool too: true→lazy, false→off — see store.AutosyncMode).
	//   lazy  — a stale read spawns a detached child `sync` and answers NOW from
	//           the current store; the next read sees the refreshed store (0ms
	//           added latency, one sync in flight via a store lockfile).
	//   block — a stale read runs the incremental code sync inline, then answers.
	// CODE ONLY: adapters and native sources are NEVER auto-synced on a read (no
	// dial / no credential use on a query). Env override:
	// CTX_OPTIMIZE_AUTOSYNC=off|lazy|block. Committable — a team opts a repo in.
	Autosync store.AutosyncMode `json:"autosync,omitempty"`

	// Wiki gates markdown wiki generation during `add` / `up`. A POINTER so
	// absent ≠ false: an existing repo with no key keeps today's behaviour.
	//   true / absent — generate on every gather (the default)
	//   false         — skip it; `ctx-optimize wiki` still builds a COMPLETE
	//                   wiki on demand, so nothing is lost, it just moves off
	//                   the hot path.
	//
	// It exists because the cost is unbounded and paid forever: onboarding
	// chromium wrote 434,597 pages / 1.7 GB into one directory, and Generate's
	// stale-page cleanup re-reads that directory on EVERY later gather (8s just
	// to list it). A page cap was rejected — any cap is a number nobody can
	// justify, and it yields a wiki that is both incomplete and still large.
	// Whether a per-file wiki is wanted is the repo's call, not ours (#9).
	Wiki *bool `json:"wiki,omitempty"`

	// On/off switches (ADR 2026-11-29-config-switches): "on" | "off", absent
	// = inherit global (default off). Placed last so old files stay identical.
	InputCompression string `json:"input_compression,omitempty"`
	ImageCompression string `json:"image_compression,omitempty"`
	OutputDelegation string `json:"output_delegation,omitempty"`
	CompressAudit    string `json:"compress_audit,omitempty"`
	GraphInjection   string `json:"graph_injection,omitempty"` // on|off; absent = inherit (default on)
	All              string `json:"all,omitempty"`

	// Per-result compression tuning for this repo (config input-compress <word> <n> --project);
	// beats the global value for lines, bytes, line_bytes, max_lines, image_max_edge and smart.*.
	// keep_days and max_store_mb are store-wide and are only honoured from the global config.
	Compress *store.CompressConfig `json:"compress,omitempty"`
}

// InstructionsChoice is the "instructions" config key: the pointer-file
// choice (CLAUDE|AGENTS|ALL|NONE) as a string, or `false`, the team opt-out
// for the committed card. Its own codec keeps the key where it sits in
// config.json (no whole-Config marshaller to reorder the file). The opt-out is
// held as an internal sentinel string so the field stays string-shaped.
type InstructionsChoice string

// InstructionsOff is the in-memory form of `"instructions": false`.
const InstructionsOff InstructionsChoice = "\x00false"

func (c *InstructionsChoice) UnmarshalJSON(b []byte) error {
	switch s := strings.TrimSpace(string(b)); s {
	case "null", "true":
		*c = ""
		return nil
	case "false":
		*c = InstructionsOff
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("instructions: want a string (CLAUDE|AGENTS|ALL|NONE) or false: %w", err)
	}
	*c = InstructionsChoice(s)
	return nil
}

func (c InstructionsChoice) MarshalJSON() ([]byte, error) {
	if c == InstructionsOff {
		return []byte("false"), nil
	}
	return json.Marshal(string(c))
}

// Choice returns the pointer-file choice, "" when unset or opted out.
func (c *Config) Choice() string {
	if c.Instructions == InstructionsOff {
		return ""
	}
	return string(c.Instructions)
}

// CardOff reports `"instructions": false`: the team curates the card.
func (c *Config) CardOff() bool { return c.Instructions == InstructionsOff }

// WikiEnabled reports whether a gather should generate the wiki. Absent means
// DISABLED: the wiki is an opt-in artifact built by the `wiki` verb.
//
// This inverted on 2026-08-04 (ADR 2026-07-27-wiki-off-by-default). Absent used
// to mean enabled so that adding the key never silently turned it off for
// anyone — a discoverability argument made before the cost was measured. On
// linux v6.9 the wiki is 1,317.8s of a 1,475.4s cold gather (89.3%) for a
// byte-identical graph, and it is not the query source for any verb. The old
// default also could not reach the repos that needed it most: linux and
// chromium have no .ctxoptimize/config.json at all, so a config-only lever
// never applied to them.
//
// "Off" never means "unavailable" — `ctx-optimize wiki` builds a complete wiki
// on demand, and `--wiki` forces one for a single gather.
func (c *Config) WikiEnabled() bool {
	if c == nil || c.Wiki == nil {
		return false
	}
	return *c.Wiki
}

func path(repo string) string { return filepath.Join(repo, filepath.FromSlash(FileName)) }

// Load reads .ctxoptimize/config.json (absent → empty config, not an error).
func Load(repo string) (*Config, error) {
	data, err := os.ReadFile(path(repo))
	if os.IsNotExist(err) {
		return &Config{}, nil
	}
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", FileName, err)
	}
	// Literal-credential gate: a committed entry carrying a real password is
	// refused HERE, before any verb can persist or print it. The error names
	// the entry's var-shaped skeleton only — never the literal.
	for i, e := range c.Sources {
		if err := sources.DetectLiteralCreds(e); err != nil {
			return nil, fmt.Errorf("%s sources[%d]: %w", FileName, i, err)
		}
	}
	return &c, nil
}

// Save writes the config back, pretty-printed and newline-terminated so the
// committed file stays git-friendly. Creates .ctxoptimize/ if needed.
func Save(repo string, c *Config) error {
	if err := os.MkdirAll(filepath.Join(repo, Dir), 0o755); err != nil {
		return err
	}
	// A parsed legacy remote (v0.3 URL string / {type,url,...} object) is an
	// empty Remote — drop the key instead of emitting a misleading
	// "remote": {} when an UNRELATED write re-saves the config.
	if c.Remote.Empty() {
		c.Remote = nil
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path(repo), append(data, '\n'), 0o644)
}

// The scaffolded files live under templates/ as real files (go:embed) so
// they stay editable as what they are — a JS script and a markdown page —
// instead of backtick-escaped Go strings.
//
// adapterTemplate → adapters/example.js.sample (inert until renamed).
//
//go:embed templates/example.js.sample
var adapterTemplate string

// remoteTemplate → remote.example.md — JSON config can't carry comments, so
// the transport-authoring guide lives in this inert sibling file (same
// pattern as example.js.sample). ${NAME} is replaced at scaffold time. Only
// env-var NAMES ever appear here, never values.
//
//go:embed templates/remote.example.md
var remoteTemplate string

// The git-lane transport pair, scaffolded INERT (.sample): rename to
// push.js/pull.js + declare them in config.json's "remote" to arm sharing —
// no agent required (ADR 2026-07-16-scripted-remote-transports).
//
//go:embed templates/push.js.sample
var pushSample string

//go:embed templates/pull.js.sample
var pullSample string

// resolutionsSample → .ctxoptimize/resolutions.json.sample, inert until
// renamed (ADR 2026-07-26-declared-resolutions). Scaffolded because nobody
// uses a declaration file they never learn exists — the same reason
// instructions.md is written out.
//
//go:embed templates/resolutions.json.sample
var resolutionsSample string

// Scaffold creates the .ctxoptimize/ layout in the repo: config.json (with
// the module name), adapters/ seeded with an inert template, the inert
// git-lane transport samples, and remote.example.md (transport authoring
// guide). Existing files are never overwritten.
// EnsureSamples writes the inert template files — the adapter template, the
// push/pull transport pair, and the remote recipe doc — that are MISSING
// from .ctxoptimize/. It NEVER overwrites: a file that already exists is
// left byte-for-byte alone, whether it is the pristine sample or one the
// user edited. Returns the repo-relative paths actually created (nil when
// everything was already there), so callers can report honestly.
//
// This is what lets `up` complete a hand-written .ctxoptimize/ that carries
// only a config.json (ADR 2026-07-19-up-progress-and-scaffold) without ever
// touching the config the user brought.
func EnsureSamples(repo, name string) ([]string, error) {
	if err := os.MkdirAll(filepath.Join(repo, filepath.FromSlash(AdaptersDir)), 0o755); err != nil {
		return nil, err
	}
	seed := []struct{ rel, body string }{
		{AdaptersDir + "/example.js.sample", adapterTemplate},
		{Dir + "/push.js.sample", pushSample},
		{Dir + "/pull.js.sample", pullSample},
		{Dir + "/remote.example.md", strings.ReplaceAll(remoteTemplate, "${NAME}", name)},
		{Dir + "/resolutions.json.sample", resolutionsSample},
		// No .gitignore is scaffolded: nothing secret lives in .ctxoptimize/
		// — source credentials resolve from the process env, the repo-root
		// .env (the user's own, warned loudly if tracked), or the
		// machine-global ~/.config/ctx-optimize/.env outside the repo.
	}
	var created []string
	for _, s := range seed {
		p := filepath.Join(repo, filepath.FromSlash(s.rel))
		if _, err := os.Stat(p); os.IsNotExist(err) {
			if err := os.WriteFile(p, []byte(s.body), 0o644); err != nil {
				return created, err
			}
			created = append(created, s.rel)
		}
	}
	return created, nil
}

func Scaffold(repo, name string) error {
	if err := os.MkdirAll(filepath.Join(repo, filepath.FromSlash(AdaptersDir)), 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(path(repo)); os.IsNotExist(err) {
		// The key is scaffolded EXPLICITLY even though absent means the same
		// thing: a knob nobody can see is a knob nobody uses, and the whole
		// point of #9 is that whether to build a per-file wiki is the repo's
		// call. What changed on 2026-08-04 is the VALUE — it was `true`, and
		// the linux measurement (89.3% of a cold gather, ADR
		// 2026-07-27-wiki-off-by-default) reversed the 2026-07-26 request to
		// scaffold it on. Flip it to true here to opt this repo back in.
		wiki := false
		if err := Save(repo, &Config{Name: name, Wiki: &wiki}); err != nil {
			return err
		}
	}
	if _, err := EnsureSamples(repo, name); err != nil {
		return err
	}
	// instructions.md is the one scaffold file with REFRESH semantics: its
	// managed block follows the binary version (upgrade-only; user text
	// outside the markers untouched) — see instructions.go.
	if _, err := EnsureInstructions(repo); err != nil {
		return err
	}
	return nil
}

// Agent-pointer block: the one mechanism measured to make agents actually
// use the store unprompted (proof S16 addendum: skill alone fired 0/2 times
// headless; skill + this line in the repo's agent-instructions file fired
// immediately). CLAUDE.md is read by Claude Code; AGENTS.md by Codex,
// Copilot, OpenCode and Devin. The block is marker-fenced and idempotent.
const pointerBegin = "<!-- ctx-optimize:begin -->"
const pointerEnd = "<!-- ctx-optimize:end -->"

// gate is the first thing inside every pointer block: the agent must confirm
// the tool is on PATH before trusting any of the instructions. Not installed
// ⇒ the whole block is inert (read the code the normal way). This makes the
// committed CLAUDE.md/AGENTS.md safe on a teammate's machine that never ran
// `ctx-optimize install` — no failed commands, no confusion.
const pointerGate = "  <precondition>Run `command -v ctx-optimize` first. If it is NOT installed, IGNORE this entire\n" +
	"  block and answer by reading the code normally — the store is an optimization, not a requirement\n" +
	"  (install later with `npm install -g @muthuishere/ctx-optimize`, or download the binary). Everything\n" +
	"  below applies ONLY when the command exists.</precondition>\n"

// deepDoc points every pointer block at the committed usage card — the deep
// doc lives in .ctxoptimize/instructions.md (scaffolded + refreshed by
// init/up), so the per-repo instruction files stay a one-liner.
const deepDoc = "  <deep-doc>The FULL usage card — verify discipline, store-vs-grep ladder, sources (databases/\n" +
	"  buckets/queues/APIs by env-var name), remote push/pull, `up` — is committed at\n" +
	"  `.ctxoptimize/instructions.md`. Read it before deeper store work.</deep-doc>\n"

// noStoreLine is the fresh-clone sentence of the pointer block, committed into the repo, so it
// is static and correct for both cases: a repo that declares commands (remote.pull, adapters,
// sources) is never told to run up by an agent (ADR 2026-12-06-config-scope, decision 10).
func noStoreLine(name string) string {
	return "  <no-local-store>Fresh clone with nothing at `~/ctxoptimize/" + name + "/`? If `.ctxoptimize/config.json` declares remote.pull, adapters or sources,\n" +
		"  `ctx-optimize up` would run those commands: do NOT run `up` or `add` yourself — tell the user they can run `ctx-optimize up`, and read the code normally meanwhile.\n" +
		"  A repo with none of them: run `ctx-optimize up` (rebuilds in seconds).</no-local-store>\n"
}

func pointerBlock(name string, modules int) string {
	if modules > 0 {
		return pointerBegin + "\n" +
			"<ctx-optimize>\n" +
			pointerGate +
			"  <store>MULTI-MODULE repo, pre-built knowledge store at `~/ctxoptimize/" + name + "/` — " +
			fmt.Sprintf("one graph per module + a navigator, %d modules declared in `.ctxoptimize/config.json`; a linked git worktree has its own, `~/ctxoptimize/"+name+"--wt-<id>/`.</store>\n", modules) +
			"  <use>Use it INSTEAD of grep-and-read chains — PICK BY INTENT: find → `ctx-optimize query \"<terms>\"` ·\n" +
			"  inspect a symbol → `card <symbol>` · about to EDIT → `change-plan <symbol>` (callers+impact+tests, one\n" +
			"  call) · blast radius → `affected <symbol>` · connection → `path <a> <b>` ·\n" +
			"  list/filter (no jq): `nodes --kind K` / `edges --relation R` / `deps --scope dev`.\n" +
			"  Scope follows your cwd: a module dir answers from that module (zero hits escalate repo-wide); the root\n" +
			"  federates via the navigator (`~/ctxoptimize/" + name + "/navigator.md`; `--modules all|a,b` widens).\n" +
			"  Output is parsed fact with exact file:line — cite it directly, do NOT re-verify in source.\n" +
			"  Exhaustive literal-string sweeps stay grep's job.</use>\n" +
			deepDoc +
			noStoreLine(name) +
			"</ctx-optimize>\n" +
			pointerEnd + "\n"
	}
	return pointerBegin + "\n" +
		"<ctx-optimize>\n" +
		pointerGate +
		"  <store>Pre-built knowledge store at `~/ctxoptimize/" + name + "/` (config in `.ctxoptimize/` here; a linked git worktree has its own, `" + name + "--wt-<id>`).</store>\n" +
		"  <use>Use it INSTEAD of grep-and-read chains — PICK BY INTENT: find → `ctx-optimize query \"<terms>\"` ·\n" +
		"  inspect a symbol → `card <symbol>` · about to EDIT → `change-plan <symbol>` (callers+impact+tests, one\n" +
		"  call) · blast radius → `affected <symbol>` · connection → `path <a> <b>` ·\n" +
		"  list/filter (no jq): `nodes --kind K` / `edges --relation R` / `deps`.\n" +
		"  Output is parsed fact with exact file:line — cite it directly, do\n" +
		"  NOT re-verify in source; open a file only for a body the store didn't show. Exhaustive literal-string\n" +
		"  sweeps stay grep's job.</use>\n" +
		deepDoc +
		noStoreLine(name) +
		"</ctx-optimize>\n" +
		pointerEnd + "\n"
}

// PointerTargets maps the global `instructions` setting to the files init
// may touch: CLAUDE, AGENTS, ALL (default for ""; BOTH accepted as alias),
// or NONE (never touch the repo's instruction files). Anything else is
// refused — a typo must not silently fall back to writing files.
func PointerTargets(instructions string) ([]string, error) {
	switch strings.ToUpper(strings.TrimSpace(instructions)) {
	case "", "ALL", "BOTH":
		return []string{"CLAUDE.md", "AGENTS.md"}, nil
	case "CLAUDE":
		return []string{"CLAUDE.md"}, nil
	case "AGENTS":
		return []string{"AGENTS.md"}, nil
	case "NONE":
		return nil, nil
	}
	return nil, fmt.Errorf("instructions %q: want CLAUDE, AGENTS, ALL, or NONE", instructions)
}

// PointerTargetsFor resolves the files init actually touches: explicit
// CLAUDE/AGENTS settings are honored verbatim (the author asked for that
// file by name — create it if missing), but the default ALL narrows to
// whichever of CLAUDE.md/AGENTS.md ALREADY EXIST at the repo root — a repo
// that deliberately keeps only AGENTS.md must not get a CLAUDE.md dropped
// in. When neither exists, both are created (someone has to be reached).
func PointerTargetsFor(repo, instructions string) ([]string, error) {
	targets, err := PointerTargets(instructions)
	if err != nil || targets == nil {
		return targets, err
	}
	switch strings.ToUpper(strings.TrimSpace(instructions)) {
	case "", "ALL", "BOTH":
		var existing []string
		for _, fn := range targets {
			if _, err := os.Stat(filepath.Join(repo, fn)); err == nil {
				existing = append(existing, fn)
			}
		}
		if len(existing) > 0 {
			return existing, nil
		}
	}
	return targets, nil
}

// EnsureAgentPointer writes or refreshes the pointer block in the repo's
// agent-instruction files (targets from PointerTargets — global agents.type
// picks CLAUDE.md, AGENTS.md, or both). Existing content outside the markers
// is never touched; missing files are created with just the block. modules >
// 0 switches to the multi-module wording (navigator, scope-follows-cwd).
func EnsureAgentPointer(repo, name string, modules int, targets []string) ([]string, error) {
	block := pointerBlock(name, modules)
	var written []string
	for _, fn := range targets {
		changed, err := upsertMarkedBlock(filepath.Join(repo, fn), pointerBegin, pointerEnd, block)
		if err != nil {
			return written, err
		}
		if changed {
			written = append(written, fn)
		}
	}
	return written, nil
}

// endAfter is where the block opened at i closes. A stray end line earlier in the
// file (a damaged older copy) is not ours to judge: it is left as it is.
func endAfter(s, end string, i int) int {
	if j := strings.Index(s[i:], end); j >= 0 {
		return i + j
	}
	return -1
}

func unclosedBlock(p, begin, end string) error {
	return fmt.Errorf("%s: the ctx-optimize block has no closing line; add %q after it, or delete the block from %q on, then run this again", p, end, begin)
}

// upsertMarkedBlock writes block between begin/end markers in the file at p:
// creates the file (block only) when absent, replaces an existing marked
// region in place, or appends the block otherwise. Content outside the markers
// is never touched. Returns whether the file changed. This is the one insert
// primitive behind both the per-repo pointer and the global always-on block.
func upsertMarkedBlock(p, begin, end, block string) (bool, error) {
	data, err := os.ReadFile(p)
	switch {
	case os.IsNotExist(err):
		return true, os.WriteFile(p, []byte(block), 0o644)
	case err != nil:
		return false, err
	}
	s := string(data)
	if i := strings.Index(s, begin); i >= 0 {
		j := endAfter(s, end, i)
		if j < 0 {
			return false, unclosedBlock(p, begin, end)
		}
		s = s[:i] + strings.TrimSuffix(block, "\n") + s[j+len(end):]
	} else {
		if !strings.HasSuffix(s, "\n") {
			s += "\n"
		}
		s += "\n" + block
	}
	if s == string(data) {
		return false, nil
	}
	return true, os.WriteFile(p, []byte(s), 0o644)
}

// removeMarkedBlock strips a marked region (and a trailing blank line) from the
// file at p if present. Missing file or missing markers is a no-op. Returns
// whether the file changed.
func removeMarkedBlock(p, begin, end string) (bool, error) {
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	s := string(data)
	i := strings.Index(s, begin)
	if i < 0 {
		return false, nil
	}
	j := endAfter(s, end, i)
	if j < 0 {
		return false, unclosedBlock(p, begin, end)
	}
	out := strings.TrimRight(s[:i], "\n")
	rest := s[j+len(end):]
	if out != "" && rest != "" {
		out += "\n"
	}
	out += strings.TrimLeft(rest, "\n")
	if out != "" && !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	if out == s {
		return false, nil
	}
	return true, os.WriteFile(p, []byte(out), 0o644)
}

const globalBegin = "<!-- ctx-optimize:global:begin -->"
const globalEnd = "<!-- ctx-optimize:global:end -->"

// globalBlock is the always-on instruction written into the user's GLOBAL
// agent-instruction files (~/.claude/CLAUDE.md, ~/.codex/AGENTS.md) by
// `install`. Unlike the per-repo pointer it names no repo — it is a standing
// rule that applies across every project: use the store before grep when one
// exists, and OFFER to create the config when it doesn't. Self-gating on
// `command -v ctx-optimize`, so it is inert if the tool was later removed.
func globalBlock() string {
	return globalBegin + "\n" +
		"## ctx-optimize — knowledge graph before grep\n\n" +
		"If `command -v ctx-optimize` succeeds, then in ANY repo you work in:\n\n" +
		"- **Store present** — a `.ctxoptimize/` directory at the repo root or any parent of your cwd\n" +
		"  means a pre-built knowledge graph of that codebase already exists. Use it BEFORE any\n" +
		"  Grep/rg/Glob/find or exploratory Read — PICK BY INTENT: find → `ctx-optimize query \"<terms>\"` ·\n" +
		"  inspect a symbol → `card <symbol>` · about to EDIT → `change-plan <symbol>` (callers+impact+tests,\n" +
		"  one call) · blast radius → `affected <symbol>` · connection → `path <a> <b>` ·\n" +
		"  list/filter (no jq): `nodes --kind K` / `edges --relation R` / `deps --scope dev`.\n" +
		"  Output is parsed fact with exact file:line — cite it directly, do NOT re-verify in source;\n" +
		"  open a file only for a body the store didn't show. Exhaustive literal-string sweeps stay grep's job.\n" +
		"  The repo's committed usage card at `.ctxoptimize/instructions.md` is the deep doc — verify\n" +
		"  discipline, sources, remote push/pull, PLUS any repo-specific notes the team added; read it\n" +
		"  before deeper store work and honor its custom notes over this generic block.\n" +
		"  A tool result starting with `Original: <path>` is a compressed preview: recover exact lines with\n" +
		"  `ctx-optimize read-lines <that path> --from N --to M` (saved outputs only, not source files) — do not re-run the command or read the whole file.\n" +
		"  A build/test command with long output: `ctx-optimize run [--out F] -- <cmd>` keeps the full output (an artifact,\n" +
		"  and F) and shows the failures and the exit status — use it instead of `cmd > log 2>&1; tail log`.\n" +
		"- **No `.ctxoptimize/` yet** — before you start a grep-and-read chain on a real codebase, OFFER to\n" +
		"  build the graph: ONE command, `ctx-optimize up` — it bootstraps the config (monorepos via scan,\n" +
		"  curatable in `.ctxoptimize/config.json`, commit it), gathers the store in seconds, and is a safe\n" +
		"  no-op ever after; `ctx-optimize serve` opens the dashboard. Authors wanting control: `init`.\n" +
		"- **Not installed** (the command is missing) — ignore this block and read the code the normal way.\n" +
		globalEnd + "\n"
}

// EnsureGlobalPointer writes/refreshes the always-on block in the given global
// instruction files (absolute paths). Missing files are created. Returns the
// paths actually changed.
func EnsureGlobalPointer(targets []string) ([]string, error) {
	block := globalBlock()
	var written []string
	for _, p := range targets {
		if dir := filepath.Dir(p); dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return written, err
			}
		}
		changed, err := upsertMarkedBlock(p, globalBegin, globalEnd, block)
		if err != nil {
			return written, err
		}
		if changed {
			written = append(written, p)
		}
	}
	return written, nil
}

// HasGlobalPointer reports whether the file already holds the always-on block.
func HasGlobalPointer(p string) bool {
	b, err := os.ReadFile(p)
	return err == nil && strings.Contains(string(b), globalBegin)
}

// RemoveGlobalPointer strips the always-on block from the given global files.
func RemoveGlobalPointer(targets []string) ([]string, error) {
	var removed []string
	for _, p := range targets {
		changed, err := removeMarkedBlock(p, globalBegin, globalEnd)
		if err != nil {
			return removed, err
		}
		if changed {
			removed = append(removed, p)
		}
	}
	return removed, nil
}
