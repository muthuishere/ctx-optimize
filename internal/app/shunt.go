package app

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/audit"
	"github.com/muthuishere/ctx-optimize/internal/compress"
	"github.com/muthuishere/ctx-optimize/internal/compressstats"
	"github.com/muthuishere/ctx-optimize/internal/imgshrink"
	"github.com/muthuishere/ctx-optimize/internal/skills"
	"github.com/muthuishere/ctx-optimize/internal/store"
	"github.com/muthuishere/ctx-optimize/internal/switches"
)

// The shunt gate (ADR 2026-12-06-shunt-gate): an OPTIONAL PreToolUse hook that
// denies a whole Read, or a cat/less-style dump, of a LARGE file and points the
// lead model at the cheap read-only ctx-scout subagent (the role
// "delegate claude on" installs). Off unless compress.shunt_mode is "route".
//
// The gate never calls a model and never dials anything. Every doubt is a
// silent pass-through (no output: the host runs the original call): an unreadable
// config, a host other than Claude Code or Devin, a call made by a subagent, no ctx-scout
// installed, a file we cannot stat, a repeat read of a file already denied in
// this session, any panic. Devin (ADR 2026-12-06-devin-routing-shunt) runs this same code: its
// payload has no agent_id, so a subagent is recognised by the run_subagent window instead
// (shunt_devin.go), and every doubt there also points toward allowing the call.

const (
	shuntDefaultLines = 350   // Spotify's shunt threshold, kept so comparisons are like for like
	shuntDefaultBytes = 65536 // about 16k tokens; what catches a minified one-liner
	shuntWorkerRole   = "ctx-scout"
	shuntStateDir     = "shunt"
)

// shuntCfg is every compress.shunt_* setting after the global and repo layers.
type shuntCfg struct {
	mode         string
	lines, bytes int
}

// shuntSettings resolves the three settings with their defaults. An unreadable
// config means mode off.
func shuntSettings(root string) shuntCfg {
	c := shuntCfg{mode: "off", lines: shuntDefaultLines, bytes: shuntDefaultBytes}
	g, err := store.LoadGlobalConfig(root)
	if err != nil {
		return c
	}
	cc := withProject(g.Compress)
	if cc == nil {
		return c
	}
	// The mode is the shunt SWITCH: all=off and the machine veto reach it (ADR 2026-12-06-config-scope, 4).
	dir := hookCwd
	if dir == "" {
		dir, _ = os.Getwd()
	}
	if switches.Load(root, dir).Effective(switches.Shunt).On {
		c.mode = "route"
	}
	if cc.ShuntLines > 0 {
		c.lines = cc.ShuntLines
	}
	if cc.ShuntBytes > 0 {
		c.bytes = cc.ShuntBytes
	}
	return c
}

// shuntStat is one gate decision's numbers: enums and numbers only, never a
// path or a command.
type shuntStat struct {
	tool, reason string
	lines, bytes int
}

// hookShunt answers PreToolUse for Read and Bash. Anything unexpected is a
// silent pass-through.
func hookShunt(args []string, stdout io.Writer, stdin io.Reader) {
	raw, err := io.ReadAll(stdin)
	if err != nil {
		return
	}
	var p struct {
		ToolName     string         `json:"tool_name"`
		ToolInput    map[string]any `json:"tool_input"`
		ToolResponse any            `json:"tool_response"`
		ToolUseID    string         `json:"tool_use_id"`
		Event        string         `json:"hook_event_name"`
		Cwd          string         `json:"cwd"`
		Transcript   string         `json:"transcript_path"`
		SessionID    string         `json:"session_id"`
		AgentID      string         `json:"agent_id"`
	}
	if json.Unmarshal(raw, &p) != nil || p.ToolInput == nil {
		return
	}
	f := parseFlags(args)
	host := hookHost(f, p.Transcript)
	tool := p.ToolName
	switch host {
	case "claude":
		if tool != "Read" && tool != "Bash" {
			return
		}
	case "devin":
		if devinRunsItsOwn(args, p.Transcript, p.Event, skills.DevinShuntCommand) {
			return // Devin runs its own flagged entry for this event; this unflagged copy steps aside
		}
		if p.Cwd == "" {
			p.Cwd = os.Getenv("DEVIN_PROJECT_DIR") // Devin's payload carries no cwd
		}
		switch tool {
		case "read":
			tool = "Read"
		case "exec":
			tool = "Bash"
		case devinRunSubagent, devinReadSubagent:
		default:
			return
		}
	case "opencode":
		var ok bool
		if tool, p.ToolInput, p.Cwd, ok = openCodeShuntInput(tool, p.ToolInput, p.Cwd); !ok {
			return
		}
	default:
		return // Karya, Copilot: unchanged
	}
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return
	}
	hookCwd = p.Cwd
	defer func() { hookCwd = "" }()
	hookOrigin = toolCallOrigin(host, raw)
	defer func() { hookOrigin = originUnknown }()
	cfg := shuntSettings(root)
	if cfg.mode != "route" {
		return
	}
	if tool == devinRunSubagent || tool == devinReadSubagent {
		devinSubagentEvent(root, p.SessionID, p.Event, tool, p.ToolUseID, p.ToolInput, p.ToolResponse)
		return // bookkeeping only: it never prints
	}
	if p.Event == "PostToolUse" {
		return
	}
	var cands []shuntCand
	if tool == "Read" {
		cands = shuntReadCands(p.ToolInput, p.Cwd, cfg)
	} else {
		cands = shuntBashCands(p.ToolInput, p.Cwd, cfg)
	}
	if len(cands) == 0 {
		return // targeted, small, not a file, not a dump: the common case, and silent
	}
	big := cands[0]
	for _, c := range cands {
		if c.size > big.size {
			big = c
		}
	}
	if insideStoreRoot(root, big.path) {
		return // a deliberate recovery read of one of our own artifacts
	}
	st := shuntStat{tool: tool, lines: big.lines, bytes: int(big.size)}
	switch {
	case hookOrigin == originScript:
		st.reason = "script-internal" // a program reads it: nothing to protect, and a denial would break the script
	case p.AgentID != "":
		st.reason = "subagent" // the worker's own read: never block the worker
	case host == "devin" && devinSubagentActive(root, p.SessionID):
		st.reason = "subagent" // Devin names no agent_id: a run_subagent window or a live background id says a subagent may be reading
	case !shuntWorkerAvailableFor(host):
		st.reason = "no-worker" // nothing to route to: the original call runs
	case p.SessionID == "":
		st.reason = "no-session" // cannot remember a denial, so cannot promise the repeat escape
	default:
		// ONE atomic check-and-remember over every file the call would dump: two parallel
		// calls on the same file cannot both be the "first" read.
		var paths []string
		for _, c := range cands {
			if !insideStoreRoot(root, c.path) {
				paths = append(paths, c.path)
			}
		}
		switch shuntClaim(root, p.SessionID, paths) {
		case shuntFirst:
			st.reason = "denied"
		case shuntRepeat:
			st.reason = "allowed-repeat"
		default:
			st.reason = "no-state" // a denial we cannot remember is a possible loop: allow
		}
	}
	recordShunt(args, p.SessionID, p.Transcript, st)
	if st.reason != "denied" {
		return
	}
	writeHookJSON(stdout, map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName":            "PreToolUse",
		"permissionDecision":       "deny",
		"permissionDecisionReason": shuntReason(host, tool, big),
	}})
}

// shuntCand is one file a call would dump whole.
type shuntCand struct {
	path        string
	size        int64
	lines       int  // 0 when the size alone decided
	byBytes     bool // over shunt_bytes (lines then not counted)
	displayPath string
}

// shuntReason is what the lead model reads. It names the route and the escape
// (a ranged read is never gated; a repeat is allowed).
func shuntReason(host, tool string, c shuntCand) string {
	size := fmt.Sprintf("at least %d lines", c.lines)
	if c.byBytes {
		size = fmt.Sprintf("%d KB", (c.size+1023)/1024)
	}
	how := "Read with offset and limit"
	if tool == "Bash" {
		how = "sed -n 'A,Bp', head -n N, or grep"
	}
	if host == "devin" {
		return devinShuntReason(size, how, c)
	}
	if host == "opencode" {
		return openCodeShuntReason(size, how, c)
	}
	return fmt.Sprintf("ctx-optimize shunt: %s is %s, too large to load whole into your context. "+
		"Delegate the read: start the %s subagent (Agent tool, subagent_type %q) with this file path and your specific question; it returns a short file:line brief and the file never enters your context. "+
		"For exact content to edit, read a range instead (%s: never gated). Reading this same file whole again in this session is allowed.",
		c.displayPath, size, shuntWorkerRole, shuntWorkerRole, how)
}

// shuntReadCands is the Read gate. A Read with offset, limit or pages is
// targeted; an image, pdf or notebook has its own handling; only a regular file
// over the threshold is a candidate.
func shuntReadCands(in map[string]any, cwd string, cfg shuntCfg) []shuntCand {
	for _, k := range []string{"offset", "limit", "pages"} {
		if v, ok := in[k]; ok && v != nil && v != "" {
			return nil
		}
	}
	path, _ := in["file_path"].(string)
	if c, ok := shuntFile(path, cwd, cfg); ok {
		return []shuntCand{c}
	}
	return nil
}

// shuntFile stats one path and decides whether it is over the threshold.
func shuntFile(path, cwd string, cfg shuntCfg) (shuntCand, bool) {
	if path == "" || strings.HasPrefix(path, "~") || shuntSkipExt(path) {
		return shuntCand{}, false
	}
	abs := path
	if !filepath.IsAbs(abs) {
		if cwd == "" {
			return shuntCand{}, false
		}
		abs = filepath.Join(cwd, abs)
	}
	st, err := os.Stat(abs)
	if err != nil || !st.Mode().IsRegular() {
		return shuntCand{}, false
	}
	c := shuntCand{path: abs, size: st.Size(), displayPath: path}
	if c.size > int64(cfg.bytes) {
		c.byBytes = true
		return c, true
	}
	n, over := shuntCountLines(abs, cfg.lines)
	if !over {
		return shuntCand{}, false
	}
	c.lines = n
	return c, true
}

// shuntSkipExt: files the gate never touches (the image hook owns images; a pdf
// or a notebook is not a line-oriented dump).
func shuntSkipExt(p string) bool {
	if imgshrink.IsImagePath(p) || unsupportedImagePath(p) {
		return true
	}
	switch strings.ToLower(filepath.Ext(p)) {
	case ".pdf", ".ipynb":
		return true
	}
	return false
}

// shuntCountLines counts lines (newlines, plus a final unterminated line) and
// stops as soon as the count passes limit, so a big file is never read whole.
func shuntCountLines(path string, limit int) (int, bool) {
	fh, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer fh.Close()
	r := bufio.NewReaderSize(fh, 32*1024)
	n, last := 0, byte('\n')
	buf := make([]byte, 32*1024)
	for {
		k, err := r.Read(buf)
		for _, b := range buf[:k] {
			if b == '\n' {
				n++
			}
			last = b
		}
		if n > limit {
			return n, true
		}
		if err != nil {
			break
		}
	}
	if last != '\n' {
		n++
	}
	return n, n > limit
}

// shuntQuotedMark stands in for the one quoted path while the line is tokenised. It holds a NUL,
// which can never be in a real command line.
const shuntQuotedMark = "\x00Q"

// shuntQuotedRE: a command, then ONE double-quoted word (no $ backtick backslash or ! inside) or
// one single-quoted word (anything but a quote), and nothing after it.
var shuntQuotedRE = regexp.MustCompile("^([^'\"]+?)\\s+(?:\"([^\"$`\\\\!]*)\"|'([^']*)')$")

// shuntBashCands is the Bash gate: ONE simple command that dumps files whole.
// Anything with a pipe, redirect, chain, substitution, quote, glob or newline is
// not parsed and passes (a conservative gate, never a clever one).
func shuntBashCands(in map[string]any, cwd string, cfg shuntCfg) []shuntCand {
	cmd, _ := in["command"].(string)
	cmd = strings.TrimSpace(cmd)
	// ONE plainly quoted path as the last word ('cat "big file.log"', cat 'a b.log') is accepted; nothing
	// else about quotes is parsed. The quoted text is lifted out and swapped for a placeholder, the
	// rest of the line must still pass the strict metacharacter check below.
	quoted := ""
	if m := shuntQuotedRE.FindStringSubmatch(cmd); m != nil {
		quoted = m[2] + m[3]
		if quoted == "" || strings.HasPrefix(quoted, "-") {
			return nil
		}
		cmd = m[1] + " " + shuntQuotedMark
	}
	if cmd == "" || strings.ContainsAny(cmd, "|&;<>`$(){}\\\"'*?[]~\n\r") {
		return nil
	}
	toks := strings.Fields(cmd)
	switch toks[0] {
	case "cat", "less", "more", "bat", "nl", "head", "tail":
	default:
		return nil
	}
	headTail := toks[0] == "head" || toks[0] == "tail"
	var files []string
	count := 10 // head/tail default
	endFlags := false
	for i := 1; i < len(toks); i++ {
		t := toks[i]
		if endFlags || !strings.HasPrefix(t, "-") || t == "-" {
			if t == "-" {
				return nil // stdin
			}
			files = append(files, t)
			continue
		}
		if t == "--" {
			endFlags = true
			continue
		}
		if !headTail {
			continue // cat -n, less -S ...: flags that do not narrow the output
		}
		switch {
		case t == "-f" || t == "-F" || t == "--follow" || strings.HasPrefix(t, "--follow="):
			return nil // tail -f is a live view, not a dump
		case t == "-c" || strings.HasPrefix(t, "-c") && len(t) > 2 && isDigits(t[2:]) || t == "--bytes" || strings.HasPrefix(t, "--bytes="):
			return nil // a byte window is targeted
		case t == "-n" || t == "--lines":
			if i+1 >= len(toks) {
				return nil
			}
			i++
			n, ok := shuntCountArg(toks[i])
			if !ok {
				return nil
			}
			count = n
		case strings.HasPrefix(t, "--lines="):
			n, ok := shuntCountArg(strings.TrimPrefix(t, "--lines="))
			if !ok {
				return nil
			}
			count = n
		case strings.HasPrefix(t, "-n") && len(t) > 2:
			n, ok := shuntCountArg(t[2:])
			if !ok {
				return nil
			}
			count = n
		case isDigits(t[1:]):
			n, _ := strconv.Atoi(t[1:])
			count = n
		default:
			return nil // a flag we do not know: do not guess
		}
	}
	if len(files) == 0 {
		return nil
	}
	for i, fp := range files {
		if fp == shuntQuotedMark {
			files[i] = quoted
		}
	}
	if headTail && count <= cfg.lines {
		return nil // head -n 20 f, tail f, tail -n 100 f: a targeted read
	}
	var out []shuntCand
	for _, fp := range files {
		if c, ok := shuntFile(fp, cwd, cfg); ok {
			out = append(out, c)
		}
	}
	return out
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// shuntCountArg reads a head/tail count: "20", "+500" (tail from line 500 to the
// end is a dump: treated as huge), "-5" (head: all but the last 5 lines: huge).
func shuntCountArg(s string) (int, bool) {
	if strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-") {
		if !isDigits(s[1:]) {
			return 0, false
		}
		return 1 << 30, true
	}
	if !isDigits(s) {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// insideStoreRoot reports whether p is under the ctx-optimize store root
// (saved outputs, image cards): a recovery read, never routed.
func insideStoreRoot(root, p string) bool {
	dir, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return false
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		dir, real = strings.ToLower(dir), strings.ToLower(real)
	}
	rel, err := filepath.Rel(dir, real)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// shuntWorkerAvailable: is the cheap read-only worker role installed for Claude
// Code at USER level? A ctx-scout agent file under $CLAUDE_CONFIG_DIR/agents or
// ~/.claude/agents. No file, nothing to route to.
//
// A repo's own .claude/agents/ctx-scout.md is never used: a fresh clone must not be
// able to point the gate at an agent it brought along (ADR 2026-12-06-config-scope,
// decision 2). Only the worker the user installed counts.
func shuntWorkerAvailable() bool {
	name := shuntWorkerRole + ".md"
	var dirs []string
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		dirs = append(dirs, d)
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".claude"))
	}
	for _, dir := range dirs {
		if st, err := os.Stat(filepath.Join(dir, "agents", name)); err == nil && st.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// The deny-once memory: one small file per session under <store>/shunt, one
// short hash per denied path. Never a path, never content. It exists only when
// the store root does (a hook never creates a store) and is pruned with the
// artifact retention.

func shuntKey(path string) string {
	h := sha256.Sum256([]byte(path))
	return hex.EncodeToString(h[:8])
}

func shuntStatePath(root, session string) string {
	return filepath.Join(root, shuntStateDir, compressstats.SessionID(session)+".txt")
}

type shuntClaimResult int

const (
	shuntNoState shuntClaimResult = iota // state unavailable (no store, unwritable, lock timeout): allow
	shuntFirst                           // at least one file was not seen: deny, and every file is now remembered
	shuntRepeat                          // every file was already denied in this session: allow
)

// shuntClaim is the atomic check-and-remember. Under a per-session O_EXCL lock
// file (portable, no flock) it reads the session's hashes; if every path is
// already there the call is a repeat, otherwise ALL the paths are appended
// (a multi-file dump remembers every file, not just the largest) and the call
// is the first. A lock that cannot be taken within about a second, or any I/O
// failure, is shuntNoState: the original call runs.
func shuntClaim(root, session string, paths []string) shuntClaimResult {
	if len(paths) == 0 {
		return shuntNoState
	}
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return shuntNoState
	}
	file := shuntStatePath(root, session)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return shuntNoState
	}
	unlock, ok := shuntLock(file + ".lock")
	if !ok {
		return shuntNoState
	}
	defer unlock()
	seen := map[string]bool{}
	if data, err := os.ReadFile(file); err == nil {
		for _, l := range strings.Fields(string(data)) {
			seen[l] = true
		}
	}
	var fresh []string
	for _, p := range paths {
		if k := shuntKey(p); !seen[k] {
			seen[k] = true
			fresh = append(fresh, k)
		}
	}
	if len(fresh) == 0 {
		return shuntRepeat
	}
	shuntPrune(filepath.Dir(file), compress.DefaultKeepDays)
	fh, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return shuntNoState
	}
	defer fh.Close()
	if _, err := fh.WriteString(strings.Join(fresh, "\n") + "\n"); err != nil {
		return shuntNoState
	}
	return shuntFirst
}

// shuntLock takes an exclusive lock by creating a file with O_EXCL. A lock
// older than a few seconds is a dead holder's and is removed.
func shuntLock(path string) (func(), bool) {
	for i := 0; i < 200; i++ {
		fh, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			fh.Close()
			return func() { _ = os.Remove(path) }, true
		}
		if !os.IsExist(err) {
			return nil, false
		}
		if info, serr := os.Stat(path); serr == nil && time.Since(info.ModTime()) > 5*time.Second {
			_ = os.Remove(path)
			continue
		}
		time.Sleep(5 * time.Millisecond)
	}
	return nil, false
}

func shuntPrune(dir string, keepDays int) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cut := time.Now().Add(-time.Duration(keepDays) * 24 * time.Hour)
	for _, e := range ents {
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() && info.ModTime().Before(cut) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// recordShunt appends one numbers-only "shunt" row to compress.ndjson, behind
// the audit switch. tokens_before is the lead's cost the denied read avoided
// (bytes/4, an estimate); it is not a saving until the worker's brief is
// subtracted, so usage never counts it as saved.
func recordShunt(args []string, session, transcript string, s shuntStat) {
	f := parseFlags(args)
	root, err := store.Root(f.strs["store"])
	if err != nil || !auditOn(root) {
		return
	}
	_, keep := compressOptions(f, root)
	compressstats.Record(root, keep, compressstats.Event{Kind: "shunt", Origin: string(hookOrigin), Host: hookHost(f, transcript),
		Session: compressstats.SessionID(session), Tool: s.tool, Reason: s.reason,
		Lines: s.lines, BytesIn: s.bytes, TokensBefore: s.bytes / 4})
}

// ensureShuntHook installs the gate on Claude Code and on Devin, honouring
// the "hooks" config key like the compression hooks do, and warns when the
// worker role it routes to is missing (until then the gate allows everything).
func ensureShuntHook(f *flags, storeRoot string, stdout io.Writer) error {
	if f.hostWanted("claude") {
		if err := ensureShuntHookClaude(f, storeRoot, stdout); err != nil {
			return err
		}
	}
	if f.hostWanted("devin") {
		if err := ensureShuntHookDevin(f, storeRoot, stdout); err != nil {
			return err
		}
	}
	if !f.hostWanted("opencode") {
		return nil
	}
	return ensureShuntHookOpenCode(f, storeRoot, stdout)
}

func ensureShuntHookClaude(f *flags, storeRoot string, stdout io.Writer) error {
	gcfg, err := store.LoadGlobalConfig(storeRoot)
	if err != nil {
		return err
	}
	choice := gcfg.Hooks
	if sc, err := resolveScope(f); err == nil && sc.cfg != nil && sc.cfg.Hooks != "" {
		choice = sc.cfg.Hooks
	}
	allowed, err := skills.HookPlatforms(choice)
	if err != nil {
		return err
	}
	manual := "ctx-optimize hook shunt as a PreToolUse hook, matcher " + skills.ClaudeShuntMatcher
	if !allowed["claude"] {
		fmt.Fprintf(stdout, "claude   shunt hook skipped (config hooks = %s) — add it yourself: %s\n", strings.ToUpper(orAll(choice)), manual)
		return nil
	}
	home, _ := os.UserHomeDir()
	settings := skills.ClaudeSettingsPath(home)
	if _, derr := os.Stat(filepath.Dir(settings)); derr != nil && !skills.OnPath("claude") {
		fmt.Fprintln(stdout, "claude   host not found — shunt hook skipped")
		return nil
	}
	before := audit.FileHash(settings)
	p, changed, ierr := skills.InstallClaudePreToolShunt()
	fmt.Fprintf(stdout, "claude   %s\n", lifecycleNote("shunt gate (PreToolUse, Read|Bash)", p, changed, ierr))
	audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "config.hooks shunt", Target: settings,
		BeforeHash: before, AfterHash: audit.FileHash(settings)})
	if !shuntWorkerAvailable() {
		fmt.Fprintf(stdout, "warning: no %s subagent is installed, so the gate allows every read until one exists — run: ctx-optimize delegate claude on\n", shuntWorkerRole)
	}
	fmt.Fprintln(stdout, "restart Claude Code to load the new hook entry")
	return nil
}
