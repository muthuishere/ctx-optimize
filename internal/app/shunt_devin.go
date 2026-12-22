package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/audit"
	"github.com/muthuishere/ctx-optimize/internal/compressstats"
	"github.com/muthuishere/ctx-optimize/internal/skills"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// The Devin half of the shunt gate (ADR 2026-12-06-devin-routing-shunt). The decision code in
// shunt.go is shared; what is host-specific lives here: where the worker lives, how a subagent's
// own read is recognised, and the deny text.
//
// Devin's hook payload carries NO agent_id: a subagent's read has the lead's keys, session_id,
// prompt_id and env (verified on 3000.16.16, internal/app/testdata/devin/3000.16.16), and a deny
// WOULD block the subagent's own read. So the gate keeps a small per-session record next to the
// deny-once state: a foreground window from run_subagent PreToolUse to its PostToolUse (the lead
// is paused inside it), and a background id from the dispatch until read_subagent says it
// completed. SubagentStop never fires on Devin and is not used. Every record expires after
// shuntSubTTL, and every failure of this bookkeeping points the same way: toward allowing.

const (
	devinRunSubagent  = "run_subagent"
	devinReadSubagent = "read_subagent"
	shuntSubTTL       = 30 * time.Minute
)

// devinWorkerAvailable: is ctx-scout installed in Devin's OWN user-level agents dir
// (<devin config dir>/agents/ctx-scout.md, or .../ctx-scout/AGENT.md)? A repo's .devin/agents is
// never used (a fresh clone must not point the gate at an agent it brought along: config-scope
// decision 2), and ~/.claude/agents/ctx-scout.md is Claude's role with Claude model names, so it
// does not count either.
func devinWorkerAvailable() bool {
	cfg, err := skills.DevinConfigPath()
	if err != nil {
		return false
	}
	dir := filepath.Join(filepath.Dir(cfg), "agents")
	for _, rel := range []string{shuntWorkerRole + ".md", filepath.Join(shuntWorkerRole, "AGENT.md")} {
		if st, err := os.Stat(filepath.Join(dir, rel)); err == nil && st.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// shuntWorkerAvailableFor routes the worker lookup by host.
func shuntWorkerAvailableFor(host string) bool {
	switch host {
	case "devin":
		return devinWorkerAvailable()
	case "opencode":
		return openCodeWorkerAvailable()
	}
	return shuntWorkerAvailable()
}

// devinShuntReason is what Devin's lead reads: the same facts as the Claude text, in Devin's
// tool names, and an explicit ask for a FOREGROUND subagent (the window logic needs the lead to
// wait, and the lead needs the brief before it can go on).
func devinShuntReason(size, how string, c shuntCand) string {
	how = strings.Replace(how, "Read with offset and limit", "the read tool with offset and limit", 1)
	return fmt.Sprintf("ctx-optimize shunt: %s is %s, too large to load whole into your context. "+
		"Delegate the read: call the run_subagent tool with profile %q and is_background false, giving it this file path and your specific question; "+
		"it returns a short file:line brief and the file never enters your context. "+
		"For exact content to edit, read a range instead (%s: never gated). Reading this same file whole again in this session is allowed.",
		c.displayPath, size, shuntWorkerRole, how)
}

// ---- the subagent record: <store>/shunt/<session>.sub, one "kind id unix" line per record ----

type shuntSubRec struct {
	kind, id string // kind "fg" (id = the run_subagent tool_use_id) or "bg" (id = the agent_id)
	ts       int64
}

func shuntSubPath(root, session string) string {
	return filepath.Join(root, shuntStateDir, compressstats.SessionID(session)+".sub")
}

func shuntSubRead(file string) []shuntSubRec {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var out []shuntSubRec
	for _, l := range strings.Split(string(data), "\n") {
		f := strings.Fields(l)
		if len(f) != 3 || (f[0] != "fg" && f[0] != "bg") {
			continue
		}
		if ts, err := strconv.ParseInt(f[2], 10, 64); err == nil {
			out = append(out, shuntSubRec{f[0], f[1], ts})
		}
	}
	return out
}

// devinSubagentActive: is a foreground window open or a background subagent recorded and still
// inside its TTL for this session? An unreadable record is false (no record, no window).
func devinSubagentActive(root, session string) bool {
	if session == "" {
		return false
	}
	cut := time.Now().Add(-shuntSubTTL).Unix()
	for _, r := range shuntSubRead(shuntSubPath(root, session)) {
		if r.ts >= cut {
			return true
		}
	}
	return false
}

// shuntSubUpdate applies mutate to the live records under the per-session lock and rewrites the
// file atomically. It never creates the store root (a hook never creates a store) and drops every
// error: bookkeeping must never fail a hook.
func shuntSubUpdate(root, session string, mutate func([]shuntSubRec) []shuntSubRec) {
	if session == "" {
		return
	}
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return
	}
	file := shuntSubPath(root, session)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return
	}
	unlock, ok := shuntLock(file + ".lock")
	if !ok {
		return
	}
	defer unlock()
	cut := time.Now().Add(-shuntSubTTL).Unix()
	var live []shuntSubRec
	for _, r := range shuntSubRead(file) {
		if r.ts >= cut {
			live = append(live, r)
		}
	}
	live = mutate(live)
	if len(live) == 0 {
		_ = os.Remove(file)
		return
	}
	var b strings.Builder
	for _, r := range live {
		fmt.Fprintf(&b, "%s %s %d\n", r.kind, r.id, r.ts)
	}
	tmp := file + ".tmp"
	if os.WriteFile(tmp, []byte(b.String()), 0o600) == nil {
		_ = os.Rename(tmp, file)
	}
}

func shuntSubDrop(recs []shuntSubRec, kind, id string) []shuntSubRec {
	var out []shuntSubRec
	for _, r := range recs {
		if !(r.kind == kind && r.id == id) {
			out = append(out, r)
		}
	}
	return out
}

var devinAgentIDRE = regexp.MustCompile(`agent_id=([A-Za-z0-9_-]+)`)

// safeSubID keeps the record one-token-per-field: only [A-Za-z0-9_#:.-], else a placeholder.
func safeSubID(s string) string {
	if s == "" {
		return "-"
	}
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '#', r == ':', r == '.', r == '-':
			return r
		}
		return '_'
	}, s)
}

// toolOutputText reads a Devin tool_response (an object with success/output/error) as text.
func toolOutputText(resp any) (text string, success bool) {
	m, ok := resp.(map[string]any)
	if !ok {
		s, _ := resp.(string)
		return s, true
	}
	text, _ = m["output"].(string)
	success = true
	if v, ok := m["success"].(bool); ok {
		success = v
	}
	return text, success
}

// devinSubagentEvent is the bookkeeping for run_subagent and read_subagent events. It prints
// nothing and records at most one line.
func devinSubagentEvent(root, session, event, tool, toolUseID string, input map[string]any, resp any) {
	id := safeSubID(toolUseID)
	now := time.Now().Unix()
	switch {
	case tool == devinRunSubagent && event == "PreToolUse":
		// A window for EVERY dispatch, background too: a background subagent may start reading
		// before the dispatch's own PostToolUse is delivered.
		shuntSubUpdate(root, session, func(r []shuntSubRec) []shuntSubRec {
			return append(shuntSubDrop(r, "fg", id), shuntSubRec{"fg", id, now})
		})
	case tool == devinRunSubagent && event == "PostToolUse":
		bg, _ := input["is_background"].(bool)
		text, ok := toolOutputText(resp)
		agent := ""
		if m := devinAgentIDRE.FindStringSubmatch(text); m != nil {
			agent = m[1]
		}
		shuntSubUpdate(root, session, func(r []shuntSubRec) []shuntSubRec {
			r = shuntSubDrop(r, "fg", id)
			if bg && ok {
				if agent == "" {
					agent = "tu:" + id // no id to forget it by: the TTL ends it
				}
				r = append(shuntSubDrop(r, "bg", agent), shuntSubRec{"bg", agent, now})
			}
			return r
		})
	case tool == devinReadSubagent && event == "PostToolUse":
		agent, _ := input["agent_id"].(string)
		text, ok := toolOutputText(resp)
		low := strings.ToLower(text)
		if agent == "" || !ok || !(strings.Contains(low, "completed") || strings.Contains(low, "failed") || strings.Contains(low, "cancel")) {
			return // still running (or unreadable): the record stays until its TTL
		}
		shuntSubUpdate(root, session, func(r []shuntSubRec) []shuntSubRec {
			return shuntSubDrop(r, "bg", safeSubID(agent))
		})
	}
}

// ensureShuntHookDevin installs Devin's copy of the gate (PreToolUse + PostToolUse entries in
// Devin's config.json), the way ensureCompressionHooks treats Devin: every host found, and hooks =
// NONE writes nothing. It warns when the worker is missing (until then the gate allows everything).
func ensureShuntHookDevin(f *flags, storeRoot string, stdout io.Writer) error {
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
	settings, _ := skills.DevinConfigPath()
	found := skills.OnPath("devin")
	if !found && settings != "" {
		_, derr := os.Stat(filepath.Dir(settings))
		found = derr == nil
	}
	if !found {
		fmt.Fprintln(stdout, "devin    host not found — shunt hook skipped")
		return nil
	}
	if len(allowed) == 0 {
		fmt.Fprintf(stdout, "devin    shunt hook skipped (config hooks = NONE) — add it yourself: ctx-optimize hook shunt --host devin as PreToolUse (matcher %s) and PostToolUse (matcher %s)\n", skills.DevinShuntPreMatcher, skills.DevinShuntPostMatcher)
		return nil
	}
	before := audit.FileHash(settings)
	p, changed, ierr := skills.InstallDevinShunt()
	fmt.Fprintf(stdout, "devin    %s\n", lifecycleNote("shunt gate (PreToolUse read|exec, PostToolUse run_subagent bookkeeping)", p, changed, ierr))
	audit.Append(storeRoot, audit.Line{Actor: "cli", Action: "config.hooks shunt devin", Target: settings,
		BeforeHash: before, AfterHash: audit.FileHash(settings)})
	if !devinWorkerAvailable() {
		fmt.Fprintf(stdout, "warning: no %s Devin agent is installed, so the gate allows every Devin read until one exists — run: ctx-optimize delegate devin on\n", shuntWorkerRole)
	}
	fmt.Fprintln(stdout, "start a new Devin session to load the new hook entries")
	return nil
}
