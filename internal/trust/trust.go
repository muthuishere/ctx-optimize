// Package trust is the approval record for what a repo's own config makes the
// binary run or switch on (ADR 2026-12-06-config-scope, decisions 2 and 10).
//
// <store-root>/trust.json holds, per project directory, the sha256 of everything
// that would execute or be switched on from that directory: the declared
// commands (remote.pull, adapters, sources), every regular file under .ctxoptimize/
// (symlinked subdirectories are not followed) except the files the binary writes
// itself, the repo files a command names directly as a word (quoted or not), and the
// top-level build file of the runner a command uses (Makefile for make, Taskfile for
// task, package.json for npm/pnpm/yarn/bun, justfile for just). A change to any of
// them is untrusted again. NOT covered: Taskfile/Makefile includes, what an npm script
// target runs, scripts called by scripts, paths in env vars or a .env, absolute paths and
// symlink targets outside the repo, files under a symlinked .ctxoptimize subdir.
//
// It is a record of what the user approved, not a sandbox: a command can still read
// or run other files in the repo, so trust covers the declared command and these
// files only. A hook never records trust; only the trust verb, --trust and a
// terminal prompt do.
package trust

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
)

type entry struct {
	Hash string `json:"hash"`
	At   string `json:"at"`
}

type file struct {
	Repos map[string]entry `json:"repos"`
}

func path(storeRoot string) string { return filepath.Join(storeRoot, "trust.json") }

func load(storeRoot string) file {
	t := file{Repos: map[string]entry{}}
	if b, err := os.ReadFile(path(storeRoot)); err == nil {
		_ = json.Unmarshal(b, &t)
		if t.Repos == nil {
			t.Repos = map[string]entry{}
		}
	}
	return t
}

func save(storeRoot string, t file) error {
	if err := os.MkdirAll(storeRoot, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(t, "", "  ") // map keys marshal sorted: git-diffable
	if err != nil {
		return err
	}
	tmp := path(storeRoot) + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path(storeRoot))
}

func real(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// ownFiles are written by the binary itself inside .ctxoptimize/ (so hashing them would
// untrust a repo every time `up` or `config --project` ran). config.json is covered by the
// declared-command lines instead.
var ownFiles = map[string]bool{
	"config.json": true, "instructions.md": true, "boundaries-baseline.json": true,
	"resolutions.json": true, "resolutions.json.sample": true, "remote.example.md": true,
}

func hashFile(p string) string {
	f, err := os.Open(p)
	if err != nil {
		return "unreadable"
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "unreadable"
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// treeIDs identifies every file under dir/.ctxoptimize that is not the binary's own.
func treeIDs(dir string) []string {
	root := filepath.Join(dir, project.Dir)
	var ids []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil
		}
		name := d.Name()
		if ownFiles[rel] || strings.HasSuffix(name, ".sample") || strings.Contains(name, ".tmp") {
			return nil
		}
		ids = append(ids, "tree:"+filepath.ToSlash(rel)+":"+hashFile(p))
		return nil
	})
	return ids
}

// words splits a shell line into words, honouring single and double quotes and
// backslash escapes (enough to see which paths a command names; not a shell).
func words(s string) []string {
	var out []string
	var cur strings.Builder
	in := false
	var quote rune
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, in = r, true
		case r == ' ' || r == '\t' || r == '\n' || r == ';' || r == '|' || r == '&' || r == '(' || r == ')' || r == '<' || r == '>':
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
			if r == ';' || r == '|' || r == '&' || r == '\n' {
				out = append(out, "\x00") // a command boundary
			}
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if in {
		out = append(out, cur.String())
	}
	return out
}

var buildFiles = map[string][]string{
	"make": {"Makefile", "makefile", "GNUmakefile"}, "gmake": {"Makefile", "makefile", "GNUmakefile"},
	"task": {"Taskfile.yml", "Taskfile.yaml", "taskfile.yml", "taskfile.yaml"}, "go-task": {"Taskfile.yml", "Taskfile.yaml", "taskfile.yml", "taskfile.yaml"},
	"npm": {"package.json"}, "npx": {"package.json"}, "pnpm": {"package.json"}, "yarn": {"package.json"}, "bun": {"package.json"},
	"just": {"justfile", "Justfile", ".justfile"},
}

// repoRoot is the nearest ancestor of dir holding .git (a directory, or the file of a linked
// worktree), else dir itself: the boundary a command's paths are hashed within. A module's
// adapter runs in the module dir but may name ../../shared.sh.
func repoRoot(dir string) string {
	d := real(dir)
	for {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return real(dir)
		}
		d = parent
	}
}

// inside returns the cleaned path when p, resolved from base (the command's working dir), names
// a regular file inside root.
func inside(base, root, p string) (string, bool) {
	if p == "" || strings.HasPrefix(p, "-") && !strings.Contains(p, "=") {
		return "", false
	}
	if i := strings.IndexByte(p, '='); i > 0 && strings.HasPrefix(p, "-") { // --file=path
		p = p[i+1:]
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, filepath.FromSlash(p))
	}
	p = filepath.Clean(p)
	rd := real(root)
	rp := real(p)
	if rel, err := filepath.Rel(rd, rp); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	if st, err := os.Stat(rp); err != nil || !st.Mode().IsRegular() {
		return "", false
	}
	return rp, true
}

// commandFiles identifies every repo file a command line names and every build file
// its runners read.
func commandFiles(dir, root, cmd string, depth int) []string {
	var ids []string
	seen := map[string]bool{}
	add := func(id string) {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	atStart := true
	for _, w := range words(cmd) {
		if w == "\x00" {
			atStart = true
			continue
		}
		if atStart {
			// skip VAR=value prefixes and env
			if w == "env" || (strings.Contains(w, "=") && !strings.HasPrefix(w, "-") && !strings.ContainsAny(w, "/ ")) {
				continue
			}
			atStart = false
			for _, bf := range buildFiles[filepath.Base(w)] {
				if p, ok := inside(dir, root, bf); ok {
					add("build:" + bf + ":" + hashFile(p))
				}
			}
		}
		if strings.ContainsAny(w, " \t") && depth < 3 { // sh -c "make pull"
			for _, id := range commandFiles(dir, root, w, depth+1) {
				add(id)
			}
			continue
		}
		if p, ok := inside(dir, root, w); ok {
			rel, _ := filepath.Rel(real(root), p)
			add("file:" + filepath.ToSlash(rel) + ":" + hashFile(p))
		}
	}
	return ids
}

// AgentFile is the repo-shipped subagent the shunt gate would route reads to.
const AgentFile = ".claude/agents/ctx-scout.md"

func rawOn(b json.RawMessage) bool {
	var s string
	if json.Unmarshal(b, &s) == nil {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "on", "true", "1", "yes":
			return true
		}
		return false
	}
	var v bool
	return json.Unmarshal(b, &v) == nil && v
}

// Sensitive lists what the repo's own files switch on or route to without being a declared
// command: project output delegation, audit and shunt set on, and a repo-shipped ctx-scout
// agent. These are the keys a project may set only for a trusted repo (ADR 2026-12-06-config-scope,
// decision 2), so they belong to the approval and its hash.
func Sensitive(dir string) []string {
	var out []string
	if b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(project.FileName))); err == nil {
		var r map[string]json.RawMessage
		if json.Unmarshal(b, &r) == nil {
			if rawOn(r["output_delegation"]) {
				out = append(out, "switch output-delegation: on")
			}
			if rawOn(r["compress_audit"]) {
				out = append(out, "switch input-compress audit: on")
			}
			var c map[string]json.RawMessage
			var mode string
			if json.Unmarshal(r["compress"], &c) == nil && json.Unmarshal(c["shunt_mode"], &mode) == nil && strings.EqualFold(strings.TrimSpace(mode), "route") {
				out = append(out, "switch shunt: on (routes large reads to a subagent)")
			}
		}
	}
	if _, ok := inside(dir, dir, AgentFile); ok {
		out = append(out, "agent: "+AgentFile+" (a repo-shipped subagent the shunt gate may route to)")
	}
	return out
}

// Declared lists what the directory would have the binary run (one display line each,
// empty when nothing is declared) and the hash that identifies exactly that set plus
// the files it depends on. The hash exists even when nothing is declared: it is what an
// explicit "trust this repo" is recorded against.
func Declared(dir string) (lines []string, hash string) {
	pc, err := project.Load(dir)
	if err != nil || pc == nil {
		pc = &project.Config{}
	}
	var id []string
	root := repoRoot(dir)
	if pull := pc.RemoteCommand("pull"); pull != "" {
		lines = append(lines, "remote.pull: "+pull)
		id = append(id, "pull:"+pull)
		id = append(id, commandFiles(dir, root, pull, 0)...)
	}
	if ads, err := project.AllAdapters(dir); err == nil {
		for _, a := range ads {
			lines = append(lines, fmt.Sprintf("adapter %s: %s", a.Name, a.Run))
			id = append(id, "adapter:"+a.Name+":"+a.Run)
			id = append(id, commandFiles(dir, root, a.Run, 0)...)
		}
	}
	for _, s := range pc.Sources {
		lines = append(lines, "source: "+s)
		id = append(id, "source:"+s)
	}
	id = append(id, treeIDs(dir)...)
	for _, l := range Sensitive(dir) {
		id = append(id, "sensitive:"+l)
	}
	if p, ok := inside(dir, dir, AgentFile); ok {
		id = append(id, "agent:"+AgentFile+":"+hashFile(p))
	}
	sort.Strings(id)
	h := sha256.Sum256([]byte(strings.Join(id, "\n")))
	return lines, hex.EncodeToString(h[:])
}

// Trusted: an approval for dir exists and its hash still matches (an explicit "trust this
// repo", even when it declares no commands: this is the question for risky project switches
// and a repo-shipped agent).
func Trusted(storeRoot, dir string) bool {
	_, hash := Declared(dir)
	e, ok := load(storeRoot).Repos[real(dir)]
	return ok && e.Hash == hash
}

// Changed: an approval exists but the hash no longer matches.
func Changed(storeRoot, dir string) bool {
	_, hash := Declared(dir)
	e, ok := load(storeRoot).Repos[real(dir)]
	return ok && e.Hash != hash
}

// CommandsTrusted is the question for running declared commands: nothing declared there,
// or an approval whose hash still matches.
func CommandsTrusted(storeRoot, dir string) bool {
	lines, hash := Declared(dir)
	if len(lines) == 0 {
		return true
	}
	e, ok := load(storeRoot).Repos[real(dir)]
	return ok && e.Hash == hash
}

// Record approves dir as it is now.
func Record(storeRoot, dir string) error {
	_, hash := Declared(dir)
	file := path(storeRoot)
	before := audit.FileHash(file)
	t := load(storeRoot)
	t.Repos[real(dir)] = entry{Hash: hash, At: time.Now().UTC().Format(time.RFC3339)}
	if err := save(storeRoot, t); err != nil {
		return err
	}
	audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "trust " + real(dir), Target: file, BeforeHash: before, AfterHash: audit.FileHash(file)})
	return nil
}

// Revoke withdraws the approval for dir.
func Revoke(storeRoot, dir string) error {
	file := path(storeRoot)
	before := audit.FileHash(file)
	t := load(storeRoot)
	delete(t.Repos, real(dir))
	if err := save(storeRoot, t); err != nil {
		return err
	}
	audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "trust.revoke " + real(dir), Target: file, BeforeHash: before, AfterHash: audit.FileHash(file)})
	return nil
}
