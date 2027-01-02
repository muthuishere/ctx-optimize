package storecap

import (
	"path"
	"regexp"
	"strings"
	"time"
)

// Places is THE list of everywhere ctx-optimize writes that may be cleaned
// (ADR 2027-01-01-one-disk-limit). Its order is the deletion order. The limit,
// the report and the cleaner all read it, so a new kind of file is one new entry.
// Whatever in the store root no entry claims and that is not a store is
// "other": counted, never deleted.

// Kind is the deletion tier.
type Kind string

const (
	Temp    Kind = "temp leftovers"
	Outputs Kind = "saved outputs"
	Tools   Kind = "build tool and caches"
	Log     Kind = "old log lines"
	Orphans Kind = "orphaned worktree stores"
	Stores  Kind = "least recently used stores"
	Other   Kind = "settings, logs, grammars and the rest"
)

// Kinds is every deletable kind in deletion order.
var Kinds = []Kind{Temp, Outputs, Tools, Log, Orphans, Stores}

// tempAge is how old a temp leftover must be: its writer is certainly gone.
const tempAge = 24 * time.Hour

type folder int

const (
	inRoot      folder = iota // the store root
	inToolchain               // ~/ctxoptimize/toolchain, when it is not inside the root
	inCache                   // the compiled-wasm cache under the user cache folder
	inTemp                    // the system temp folder
	inCopilot                 // Copilot's image copies in the temp folder
)

type place struct {
	kind Kind
	in   folder
	// unit maps a file (slash path under the folder) to the thing deleted as a
	// whole; "" = not claimed by this entry.
	unit func(rel string) string
	age  time.Duration // untouched at least this long before delete; 0 = Recent
	// comesBack: bytes touched in the last Recent are in use and are written
	// again anyway, so they are not counted against the limit.
	comesBack bool
	dir       bool // the unit is a directory whose own mtime is a use stamp
	store     bool // only inside a store directory
}

// whole claims the file itself when its path matches.
func whole(re string) func(string) string {
	r := regexp.MustCompile(re)
	return func(rel string) string {
		if r.MatchString(rel) {
			return rel
		}
		return ""
	}
}

// first claims the leading directory the expression's group matches.
func first(re string) func(string) string {
	r := regexp.MustCompile(re)
	return func(rel string) string {
		if m := r.FindStringSubmatch(rel); m != nil {
			return m[1]
		}
		return ""
	}
}

// logFile is the live compression log: trimmed by age, never deleted.
const logFile = "compress.ndjson"

var places = []place{
	// temp leftovers: only names we create ourselves (CreateTemp adds digits)
	{kind: Temp, in: inRoot, age: tempAge, comesBack: true, unit: whole(`^(artifacts/(images/)?\.tmp-\d+|\.compress-\d+\.tmp|store-cap\.checked\.tmp)$`)},
	{kind: Temp, in: inRoot, age: tempAge, comesBack: true, dir: true, unit: first(`^(toolchain/tree-sitter-runtime\.tmp)/`)},
	{kind: Temp, in: inRoot, age: tempAge, comesBack: true, store: true, unit: whole(`/(\.[^/]+\.tmp-\d+|graph/index/extract\.cache\.tmp-\d+)$`)},
	{kind: Temp, in: inToolchain, age: tempAge, comesBack: true, dir: true, unit: first(`^(tree-sitter-runtime\.tmp)/`)},
	{kind: Temp, in: inTemp, age: tempAge, comesBack: true, dir: true, unit: first(`^((ctx-grammar-|ctx-manifests-|ctx-routes-|ctxopt-verify-|ctxopt-node-|ctxopt-py-|ctxopt-worker-)\d+)(/|$)`)},
	{kind: Temp, in: inTemp, age: tempAge, comesBack: true, unit: whole(`^ctxo-ocr-check-\d+\.png$`)},

	{kind: Outputs, in: inRoot, unit: whole(`^artifacts/(.*/)?[^./][^/]*$`)},
	{kind: Outputs, in: inCopilot, unit: whole(`.`)},

	{kind: Tools, in: inRoot, comesBack: true, dir: true, unit: first(`^(toolchain/(zig-[^/]+|tree-sitter-runtime))/`)},
	{kind: Tools, in: inToolchain, comesBack: true, dir: true, unit: first(`^(zig-[^/]+|tree-sitter-runtime)/`)},
	// files, not the directories: wazero writes into a directory it made at start
	{kind: Tools, in: inCache, comesBack: true, unit: whole(`^wazero-[^/]+/.`)},

	// artifacts/.compacted and other dot files are markers, not outputs

	// the live log is trimmed of lines past keep-days; rotated parts go whole
	{kind: Log, in: inRoot, unit: func(rel string) string {
		if rel == logFile || (path.Dir(rel) == "." && strings.HasPrefix(rel, "compress-") &&
			(strings.HasSuffix(rel, ".ndjson") || strings.HasSuffix(rel, ".ndjson.gz"))) {
			return rel
		}
		return ""
	}},
}

// protectedTop are top-level names in the root that are never candidates:
// settings, sign-ins, profiles, logs, user packs and a team server's data.
var protectedTop = map[string]bool{
	"config.json": true, "config.yaml": true, "profiles.yaml": true, "audit.ndjson": true,
	"compress.pruned": true, "grammars": true, "routes": true, "manifests": true,
	"toolchain": true, "artifacts": true, // claimed file by file above, never as a whole
	MarkerName: true, LockName: true, oldLockName: true, NoticeName: true, NoticedName: true,
	".tokens": true, ".team": true, ".team-cache": true, // a team server's repos (ADR 2026-12-26-query-server)
	"server.yaml": true, "server.token": true, "repos.json": true, "plugins.yaml": true, "packs": true, "audit": true,
}

// teamFiles mark a directory as a team server's data wherever it sits.
var teamFiles = map[string]bool{"repos.json": true, "server.token": true, "server.yaml": true}
