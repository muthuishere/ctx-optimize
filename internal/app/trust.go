package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/audit"
	"github.com/muthuishere/ctx-optimize/internal/project"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// Trust for repo-declared commands (ADR 2026-12-06-config-scope, 10).
//
// A repo's .ctxoptimize/config.json can declare remote.pull, adapter scripts and
// native sources. `up`/`add` run them. They run only for a directory the user
// has approved: <store-root>/trust.json holds, per directory, the sha256 of
// everything declared there (the commands and the content of the scripts they
// name), so a changed command set is untrusted again. A hook never runs a repo
// command; explicit `remote push|pull` typed by the user are untouched.

type trustEntry struct {
	Hash string `json:"hash"`
	At   string `json:"at"`
}

type trustFile struct {
	Repos map[string]trustEntry `json:"repos"`
}

func trustPath(storeRoot string) string { return filepath.Join(storeRoot, "trust.json") }

func loadTrust(storeRoot string) trustFile {
	t := trustFile{Repos: map[string]trustEntry{}}
	if b, err := os.ReadFile(trustPath(storeRoot)); err == nil {
		_ = json.Unmarshal(b, &t)
		if t.Repos == nil {
			t.Repos = map[string]trustEntry{}
		}
	}
	return t
}

func saveTrust(storeRoot string, t trustFile) error {
	if err := os.MkdirAll(storeRoot, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(t, "", "  ") // map keys marshal sorted: git-diffable
	if err != nil {
		return err
	}
	tmp := trustPath(storeRoot) + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, trustPath(storeRoot))
}

// scriptHashes returns "path:sha256" for every word of a shell line that is a
// regular file inside dir (the script a command would run).
func scriptHashes(dir, line string) []string {
	var out []string
	for _, w := range strings.Fields(line) {
		if filepath.IsAbs(w) || strings.Contains(w, "..") || strings.HasPrefix(w, "-") {
			continue
		}
		p := filepath.Join(dir, filepath.FromSlash(w))
		if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
			continue
		}
		if b, err := os.ReadFile(p); err == nil {
			h := sha256.Sum256(b)
			out = append(out, w+":"+hex.EncodeToString(h[:8]))
		}
	}
	return out
}

// declaredCommands lists what a project directory would have the binary run
// (one display line each) and the hash that identifies exactly that set.
func declaredCommands(dir string) (lines []string, hash string) {
	pc, err := project.Load(dir)
	if err != nil || pc == nil {
		return nil, ""
	}
	var id []string
	if pull := pc.RemoteCommand("pull"); pull != "" {
		lines = append(lines, "remote.pull: "+pull)
		id = append(id, "pull:"+pull)
		for _, s := range scriptHashes(dir, pull) {
			id = append(id, "pullfile:"+s)
		}
	}
	if ads, err := repoAdapters(dir); err == nil {
		for _, a := range ads {
			lines = append(lines, fmt.Sprintf("adapter %s: %s", a.Name, a.Run))
			id = append(id, "adapter:"+a.Name+":"+a.Run)
			for _, s := range scriptHashes(dir, a.Run) {
				id = append(id, "adapterfile:"+s)
			}
		}
	}
	for _, s := range pc.Sources {
		lines = append(lines, "source: "+s)
		id = append(id, "source:"+s)
	}
	if len(lines) == 0 {
		return nil, ""
	}
	sort.Strings(id)
	h := sha256.Sum256([]byte(strings.Join(id, "\n")))
	return lines, hex.EncodeToString(h[:])
}

// trustBypass is set ONLY by this package's TestMain, so the many gather tests that
// are about something else keep running their fixtures' adapters and pulls; the trust
// tests turn it off. No production path, flag or environment variable sets it.
var trustBypass bool

// dirTrusted: nothing declared there, or an approval whose hash still matches.
func dirTrusted(storeRoot, dir string) bool {
	if trustBypass {
		return true
	}
	lines, hash := declaredCommands(dir)
	if len(lines) == 0 {
		return true
	}
	e, ok := loadTrust(storeRoot).Repos[realPath(dir)]
	return ok && e.Hash == hash
}

func recordTrust(storeRoot, dir string) error {
	_, hash := declaredCommands(dir)
	if hash == "" {
		return nil
	}
	file := trustPath(storeRoot)
	before := audit.FileHash(file)
	t := loadTrust(storeRoot)
	t.Repos[realPath(dir)] = trustEntry{Hash: hash, At: time.Now().UTC().Format(time.RFC3339)}
	if err := saveTrust(storeRoot, t); err != nil {
		return err
	}
	audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "trust " + realPath(dir), Target: file, BeforeHash: before, AfterHash: audit.FileHash(file)})
	return nil
}

// trustPrompt asks once on a terminal; a var so tests can drive it.
var trustPrompt = func(stdout io.Writer, dir string, lines []string) bool {
	st, err := os.Stdin.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	fmt.Fprintf(stdout, "%s declares commands ctx-optimize would run:\n", dir)
	for _, l := range lines {
		fmt.Fprintf(stdout, "  %s\n", l)
	}
	fmt.Fprint(stdout, "trust this repo and run them? [y/N] ")
	var ans string
	fmt.Fscanln(os.Stdin, &ans)
	return strings.EqualFold(strings.TrimSpace(ans), "y") || strings.EqualFold(strings.TrimSpace(ans), "yes")
}

const untrustedHint = "run: ctx-optimize trust   (reviews and approves them; or pass --trust to up/add)"

// trustGate runs at the start of `up` and `add`: for each directory that declares
// commands and is not approved, --trust approves it, a terminal is asked once,
// anything else leaves it untrusted with one notice (the code and markdown graph
// still builds). It never blocks and never fails the verb.
func trustGate(f *flags, storeRoot string, dirs []string, stdout io.Writer) {
	seen := map[string]bool{}
	for _, dir := range dirs {
		rp := realPath(dir)
		if seen[rp] {
			continue
		}
		seen[rp] = true
		lines, _ := declaredCommands(dir)
		if len(lines) == 0 || dirTrusted(storeRoot, dir) {
			continue
		}
		switch {
		case f.bools["trust"] || f.strs["trust"] != "":
			if err := recordTrust(storeRoot, dir); err != nil {
				fmt.Fprintf(stdout, "warning: could not record trust for %s: %v\n", dir, err)
			}
		case trustPrompt(stdout, dir, lines):
			if err := recordTrust(storeRoot, dir); err != nil {
				fmt.Fprintf(stdout, "warning: could not record trust for %s: %v\n", dir, err)
			}
		default:
			fmt.Fprintf(stdout, "skipped (untrusted repo commands in %s): %s\n  %s\n", dir, strings.Join(lines, "; "), untrustedHint)
		}
	}
}

// cmdTrust is `ctx-optimize trust [--path P] [--status|--revoke]`: approve (the act
// of typing it is the consent), inspect or withdraw the approval for the repo at P.
func cmdTrust(args []string, stdout io.Writer) error {
	f := parseFlags(args)
	storeRoot, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	sc, err := resolveScope(f)
	if err != nil {
		return err
	}
	dir := sc.rootDir
	lines, _ := declaredCommands(dir)
	if len(lines) == 0 {
		fmt.Fprintf(stdout, "%s declares no commands (remote.pull, adapters, sources): nothing to trust\n", dir)
		return nil
	}
	switch {
	case f.bools["revoke"]:
		file := trustPath(storeRoot)
		before := audit.FileHash(file)
		t := loadTrust(storeRoot)
		delete(t.Repos, realPath(dir))
		if err := saveTrust(storeRoot, t); err != nil {
			return err
		}
		audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "trust.revoke " + realPath(dir), Target: file, BeforeHash: before, AfterHash: audit.FileHash(file)})
		fmt.Fprintf(stdout, "trust revoked for %s\n", dir)
		return nil
	case f.bools["status"]:
		state := "untrusted"
		if dirTrusted(storeRoot, dir) {
			state = "trusted"
		} else if _, ok := loadTrust(storeRoot).Repos[realPath(dir)]; ok {
			state = "untrusted (the declared commands changed since you approved them)"
		}
		fmt.Fprintf(stdout, "%s: %s\n", dir, state)
		for _, l := range lines {
			fmt.Fprintf(stdout, "  %s\n", l)
		}
		return nil
	}
	if err := recordTrust(storeRoot, dir); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "trusted %s — up/add may now run:\n", dir)
	for _, l := range lines {
		fmt.Fprintf(stdout, "  %s\n", l)
	}
	return nil
}
