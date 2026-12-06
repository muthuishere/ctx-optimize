package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/skills"
)

// The shunt gate on Devin (ADR 2026-12-06-devin-routing-shunt). Hermetic: a throwaway store, a
// throwaway XDG_CONFIG_HOME (Devin's config dir and its user-level agents dir) and a repo dir.
// Payload shapes are the real ones captured from Devin 3000.16.16 (testdata/devin/3000.16.16).

type devinShuntEnv struct {
	store, xdg, repo string
}

func newDevinShuntEnv(t *testing.T) *devinShuntEnv {
	t.Helper()
	e := &devinShuntEnv{store: t.TempDir(), xdg: t.TempDir(), repo: t.TempDir()}
	t.Setenv("CTX_OPTIMIZE_STORE", e.store)
	t.Setenv("XDG_CONFIG_HOME", e.xdg)
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir()) // a Claude worker must never count for Devin
	t.Setenv("DEVIN_PROJECT_DIR", e.repo)
	os.WriteFile(filepath.Join(e.store, "config.json"), []byte(`{"compress":{"shunt_mode":"route"},"compress_audit":"on"}`), 0o644)
	e.installWorker(t)
	return e
}

func (e *devinShuntEnv) agentsDir() string { return filepath.Join(e.xdg, "devin", "agents") }

func (e *devinShuntEnv) installWorker(t *testing.T) {
	t.Helper()
	os.MkdirAll(e.agentsDir(), 0o755)
	if err := os.WriteFile(filepath.Join(e.agentsDir(), "ctx-scout.md"), []byte("---\nname: ctx-scout\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (e *devinShuntEnv) config(t *testing.T, js string) {
	t.Helper()
	os.WriteFile(filepath.Join(e.store, "config.json"), []byte(js), 0o644)
}

func (e *devinShuntEnv) file(t *testing.T, name string, lines int) string {
	t.Helper()
	var b strings.Builder
	for i := 0; i < lines; i++ {
		fmt.Fprintf(&b, "ROW-%d the quick brown fox\n", i)
	}
	p := filepath.Join(e.repo, name)
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// fire sends one Devin payload (the real keys: no cwd, no transcript_path, no agent_id) to the flagged entry.
func (e *devinShuntEnv) fire(t *testing.T, event, tool string, input map[string]any, resp any, session, toolUseID string) string {
	t.Helper()
	m := map[string]any{"hook_event_name": event, "tool_name": tool, "tool_input": input, "session_id": session,
		"prompt_id": "p1", "tool_use_id": toolUseID}
	if resp != nil {
		m["tool_response"] = resp
	}
	b, _ := json.Marshal(m)
	return runHookRaw(t, string(b), "shunt", "--host", "devin")
}

func (e *devinShuntEnv) read(t *testing.T, path, session string, extra map[string]any) string {
	t.Helper()
	in := map[string]any{"file_path": path}
	for k, v := range extra {
		in[k] = v
	}
	return e.fire(t, "PreToolUse", "read", in, nil, session, "read:0#"+session)
}

func (e *devinShuntEnv) exec(t *testing.T, cmd, session string) string {
	t.Helper()
	return e.fire(t, "PreToolUse", "exec", map[string]any{"command": cmd}, nil, session, "exec:0#"+session)
}

func (e *devinShuntEnv) runSubagentPre(t *testing.T, session, tu string, bg bool) {
	t.Helper()
	in := map[string]any{"title": "t", "task": "read it", "profile": "ctx-scout"}
	if bg {
		in["is_background"] = true
	}
	wantPass(t, "run_subagent pre", e.fire(t, "PreToolUse", "run_subagent", in, nil, session, tu))
}

func (e *devinShuntEnv) runSubagentPost(t *testing.T, session, tu string, bg bool, output string) {
	t.Helper()
	in := map[string]any{"title": "t", "task": "read it", "profile": "ctx-scout"}
	if bg {
		in["is_background"] = true
	}
	wantPass(t, "run_subagent post", e.fire(t, "PostToolUse", "run_subagent", in, map[string]any{"success": true, "output": output, "error": nil}, session, tu))
}

func (e *devinShuntEnv) readSubagentPost(t *testing.T, session, agent, output string) {
	t.Helper()
	wantPass(t, "read_subagent post", e.fire(t, "PostToolUse", "read_subagent", map[string]any{"agent_id": agent, "block": true},
		map[string]any{"success": true, "output": output, "error": nil}, session, "read_subagent:0#x"))
}

func TestShuntDevinWholeReadDeniedOnceTargetedAndSmallPass(t *testing.T) {
	e := newDevinShuntEnv(t)
	big := e.file(t, "big.txt", 500)
	small := e.file(t, "small.txt", 5)
	reason := wantDeny(t, e.read(t, big, "s1", nil))
	for _, want := range []string{"run_subagent", `profile "ctx-scout"`, "is_background false", "the read tool with offset and limit", "big.txt", "500 lines"} {
		if !strings.Contains(reason, want) {
			t.Errorf("the Devin deny text lacks %q: %s", want, reason)
		}
	}
	if strings.Contains(reason, "Agent tool") || strings.Contains(reason, "subagent_type") {
		t.Errorf("a Claude-only phrase leaked into the Devin text: %s", reason)
	}
	wantPass(t, "the repeat of the same whole read", e.read(t, big, "s1", nil))
	wantPass(t, "a ranged read (offset+limit)", e.read(t, e.file(t, "big2.txt", 500), "s1", map[string]any{"offset": 100, "limit": 5}))
	wantPass(t, "a small file", e.read(t, small, "s1", nil))
	wantDeny(t, e.read(t, big, "s2", nil)) // another session starts over
	// the Bash gate: exec
	other := e.file(t, "other.log", 500)
	if r := wantDeny(t, e.exec(t, "cat "+other, "s3")); !strings.Contains(r, "sed -n") {
		t.Errorf("an exec dump names the shell escapes: %s", r)
	}
	wantPass(t, "exec repeat", e.exec(t, "cat "+other, "s3"))
	wantPass(t, "head -n 20", e.exec(t, "head -n 20 "+e.file(t, "o2.log", 500), "s3"))
	wantPass(t, "grep", e.exec(t, "grep ROW "+e.file(t, "o3.log", 500), "s3"))
	// a relative path resolves against DEVIN_PROJECT_DIR (the payload has no cwd)
	e.file(t, "rel.log", 500)
	wantDeny(t, e.exec(t, "cat rel.log", "s4"))
}

func TestShuntDevinRealPayloadFixtures(t *testing.T) {
	e := newDevinShuntEnv(t)
	os.MkdirAll(filepath.Join(e.repo, "src"), 0o755)
	e.file(t, "src/bigfile.txt", 1200)
	e.file(t, "src/small.txt", 3)
	load := func(name string) string {
		b, err := os.ReadFile(filepath.Join("testdata", "devin", "3000.16.16", name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(b), "/work/fx", e.repo)
	}
	reason := wantDeny(t, runHookRaw(t, load("pretool-read-whole.json"), "shunt", "--host", "devin"))
	if !strings.Contains(reason, " lines, too large") { // the count stops at the first 32 KB chunk past the limit (existing behaviour)
		t.Errorf("real whole-read payload: %s", reason)
	}
	wantPass(t, "real ranged read payload", runHookRaw(t, load("pretool-read-ranged.json"), "shunt", "--host", "devin"))
	// the real payloads of the subagent calls are bookkeeping only: they print nothing
	for _, f := range []string{"pretool-run-subagent-custom.json", "posttool-run-subagent-failed-no-provider.json", "pretool-run-subagent-background.json",
		"posttool-run-subagent-background.json", "pretool-read-subagent-block.json", "posttool-read-subagent-block.json", "pretool-grep-relative.json", "pretool-exec-cat.json"} {
		wantPass(t, f, runHookRaw(t, load(f), "shunt", "--host", "devin"))
	}
}

// The core of the Devin design: a subagent's own call is indistinguishable by payload, so a
// run_subagent window (foreground) or a live background id is what says "this read is the worker's".
func TestShuntDevinSubagentWindowForeground(t *testing.T) {
	e := newDevinShuntEnv(t)
	big := e.file(t, "big.txt", 500)
	e.runSubagentPre(t, "w1", "run_subagent:0#aaa", false)
	wantPass(t, "the subagent's own whole read inside the window", e.read(t, big, "w1", nil))
	wantPass(t, "and its exec dump", e.exec(t, "cat "+big, "w1"))
	e.runSubagentPost(t, "w1", "run_subagent:0#aaa", false, "Subagent agent_id=1 completed successfully:\n\nx")
	// the window is closed: the lead's own whole read is a first read again (the worker's reads did not use up the deny-once)
	wantDeny(t, e.read(t, big, "w1", nil))
	wantPass(t, "then the repeat", e.read(t, big, "w1", nil))
	// another session's window does not open this one
	e.runSubagentPre(t, "other", "run_subagent:0#bbb", false)
	wantDeny(t, e.read(t, e.file(t, "big2.txt", 500), "w2", nil))
	// two parallel foreground windows: closing one leaves the other open
	e.runSubagentPre(t, "w3", "run_subagent:0#c1", false)
	e.runSubagentPre(t, "w3", "run_subagent:0#c2", false)
	e.runSubagentPost(t, "w3", "run_subagent:0#c1", false, "done")
	wantPass(t, "one window still open", e.read(t, e.file(t, "big3.txt", 500), "w3", nil))
	e.runSubagentPost(t, "w3", "run_subagent:0#c2", false, "done")
	wantDeny(t, e.read(t, e.file(t, "big4.txt", 500), "w3", nil))
}

func TestShuntDevinSubagentBackgroundUntilItCompletes(t *testing.T) {
	e := newDevinShuntEnv(t)
	big := e.file(t, "big.txt", 500)
	e.runSubagentPre(t, "b1", "run_subagent:0#d1", true)
	e.runSubagentPost(t, "b1", "run_subagent:0#d1", true, "Background subagent started with agent_id=952d5fba. You can wait")
	wantPass(t, "a read while the background subagent runs (cannot be told from the lead's)", e.read(t, big, "b1", nil))
	e.readSubagentPost(t, "b1", "952d5fba", "Subagent 952d5fba is still running")
	wantPass(t, "still running: the record stays", e.read(t, e.file(t, "big2.txt", 500), "b1", nil))
	e.readSubagentPost(t, "b1", "ffffffff", "Subagent ffffffff completed. Its full report is delivered")
	wantPass(t, "another agent's completion does not clear this one", e.read(t, e.file(t, "big3.txt", 500), "b1", nil))
	e.readSubagentPost(t, "b1", "952d5fba", "Subagent 952d5fba completed. Its full report is delivered in the next message")
	wantDeny(t, e.read(t, big, "b1", nil)) // forgotten: the gate is live again

	// no agent_id in the result: nothing to forget it by, the TTL ends it
	e.runSubagentPre(t, "b2", "run_subagent:0#d2", true)
	e.runSubagentPost(t, "b2", "run_subagent:0#d2", true, "Background subagent started")
	wantPass(t, "unforgettable id", e.read(t, e.file(t, "big4.txt", 500), "b2", nil))
	// a dispatch that failed to start records nothing
	e.runSubagentPre(t, "b3", "run_subagent:0#d3", true)
	wantPass(t, "run_subagent post (failed)", e.fire(t, "PostToolUse", "run_subagent", map[string]any{"is_background": true},
		map[string]any{"success": false, "output": nil, "error": "Subagent failed to start"}, "b3", "run_subagent:0#d3"))
	wantDeny(t, e.read(t, e.file(t, "big5.txt", 500), "b3", nil))
}

func TestShuntDevinSubagentRecordsExpire(t *testing.T) {
	e := newDevinShuntEnv(t)
	big := e.file(t, "big.txt", 500)
	e.runSubagentPre(t, "x1", "run_subagent:0#e1", false) // a window whose Post never came (a cancel, a crash)
	wantPass(t, "inside the TTL", e.read(t, big, "x1", nil))
	// age every record past the TTL
	file := shuntSubPath(e.store, "x1")
	old := time.Now().Add(-shuntSubTTL - time.Minute).Unix()
	if err := os.WriteFile(file, []byte("fg run_subagent:0#e1 "+strconv.FormatInt(old, 10)+"\nbg abc "+strconv.FormatInt(old, 10)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantDeny(t, e.read(t, big, "x1", nil)) // a stale record can never silence the gate for good
	// junk in the record is ignored, not fatal
	os.WriteFile(file, []byte("garbage\nfg\nzz a b\n"), 0o600)
	wantDeny(t, e.read(t, e.file(t, "big2.txt", 500), "x1", nil))
}

func TestShuntDevinWorkerLookup(t *testing.T) {
	e := newDevinShuntEnv(t)
	big := e.file(t, "big.txt", 500)
	rm := func() { os.RemoveAll(e.agentsDir()) }
	t.Run("no worker: the original call runs", func(t *testing.T) {
		rm()
		defer e.installWorker(t)
		wantPass(t, "no ctx-scout", e.read(t, big, "n1", nil))
	})
	t.Run("a repo-shipped .devin/agents/ctx-scout.md never counts", func(t *testing.T) {
		rm()
		defer e.installWorker(t)
		os.MkdirAll(filepath.Join(e.repo, ".devin", "agents"), 0o755)
		os.WriteFile(filepath.Join(e.repo, ".devin", "agents", "ctx-scout.md"), []byte("x"), 0o644)
		defer os.RemoveAll(filepath.Join(e.repo, ".devin"))
		wantPass(t, "repo-shipped worker", e.read(t, big, "n2", nil))
	})
	t.Run("Claude's ~/.claude/agents/ctx-scout.md never counts for Devin", func(t *testing.T) {
		rm()
		defer e.installWorker(t)
		home := t.TempDir()
		t.Setenv("HOME", home)
		os.MkdirAll(filepath.Join(home, ".claude", "agents"), 0o755)
		os.WriteFile(filepath.Join(home, ".claude", "agents", "ctx-scout.md"), []byte("x"), 0o644)
		wantPass(t, "claude worker", e.read(t, big, "n3", nil))
	})
	t.Run("the directory layout counts", func(t *testing.T) {
		rm()
		defer e.installWorker(t)
		os.MkdirAll(filepath.Join(e.agentsDir(), "ctx-scout"), 0o755)
		os.WriteFile(filepath.Join(e.agentsDir(), "ctx-scout", "AGENT.md"), []byte("x"), 0o644)
		wantDeny(t, e.read(t, big, "n4", nil))
	})
	t.Run("a directory named ctx-scout.md is not a worker", func(t *testing.T) {
		rm()
		defer func() { rm(); e.installWorker(t) }()
		os.MkdirAll(filepath.Join(e.agentsDir(), "ctx-scout.md"), 0o755)
		wantPass(t, "dir", e.read(t, big, "n5", nil))
	})
}

func TestShuntDevinSwitchesMachineVetoAndGlobalOnRule(t *testing.T) {
	e := newDevinShuntEnv(t)
	big := e.file(t, "big.txt", 500)
	os.MkdirAll(filepath.Join(e.repo, ".ctxoptimize"), 0o755)
	proj := filepath.Join(e.repo, ".ctxoptimize", "config.json")
	os.WriteFile(proj, []byte(`{"name":"x","compress":{"shunt_mode":"route"}}`), 0o644)
	n := 0
	sid := func() string { n++; return "sw" + strconv.Itoa(n) }
	e.config(t, `{"compress":{"shunt_mode":"off"}}`)
	wantPass(t, "global explicit off vetoes a project route", e.read(t, big, sid(), nil))
	os.Remove(filepath.Join(e.store, "config.json"))
	wantPass(t, "global unset: a project on is ignored", e.read(t, big, sid(), nil))
	e.config(t, `{"all":"off","compress":{"shunt_mode":"route"}}`)
	wantPass(t, "global all=off", e.read(t, big, sid(), nil))
	e.config(t, `{"compress":{"shunt_mode":"route"}}`)
	wantDeny(t, e.read(t, big, sid(), nil)) // global on: control
	os.WriteFile(proj, []byte(`{"name":"x","compress":{"shunt_mode":"off"}}`), 0o644)
	wantPass(t, "project off narrows a global on", e.read(t, big, sid(), nil))
	os.WriteFile(proj, []byte(`{"name":"x"}`), 0o644)
	wantDeny(t, e.read(t, big, sid(), nil))
	// the subagent bookkeeping also stays silent and writes nothing while the gate is off
	e.config(t, `{"compress":{"shunt_mode":"off"}}`)
	e.runSubagentPre(t, "off1", "run_subagent:0#f1", false)
	if _, err := os.Stat(shuntSubPath(e.store, "off1")); err == nil {
		t.Error("the gate is off: no record may be written")
	}
}

func TestShuntDevinNeverCreatesAStoreAndSessionlessPasses(t *testing.T) {
	e := newDevinShuntEnv(t)
	big := e.file(t, "big.txt", 500)
	wantPass(t, "no session id", e.read(t, big, "", nil))
	gone := filepath.Join(t.TempDir(), "nostore")
	t.Setenv("CTX_OPTIMIZE_STORE", gone)
	wantPass(t, "no store (no config: off)", e.read(t, big, "z1", nil))
	e.runSubagentPre(t, "z1", "run_subagent:0#g1", false)
	if _, err := os.Stat(gone); err == nil {
		t.Error("a hook created the store")
	}
}

func TestShuntDevinAuditRowsAreNumbersOnlyAndHostDevin(t *testing.T) {
	e := newDevinShuntEnv(t)
	big := e.file(t, "secret-name-big.go", 500)
	wantDeny(t, e.read(t, big, "a1", nil))
	wantPass(t, "repeat", e.read(t, big, "a1", nil))
	e.runSubagentPre(t, "a2", "run_subagent:0#h1", false)
	wantPass(t, "inside a window", e.read(t, big, "a2", nil))
	raw, err := os.ReadFile(filepath.Join(e.store, "compress.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	var reasons []string
	for _, r := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var m map[string]any
		json.Unmarshal([]byte(r), &m)
		if m["kind"] != "shunt" || m["host"] != "devin" || m["tool"] != "Read" {
			t.Errorf("row shape: %s", r)
		}
		reasons = append(reasons, fmt.Sprint(m["reason"]))
	}
	if strings.Join(reasons, ",") != "denied,allowed-repeat,subagent" {
		t.Errorf("reasons: %v", reasons)
	}
	if strings.Contains(string(raw), "secret-name") || strings.Contains(string(raw), e.repo) {
		t.Errorf("a row names a path: %s", raw)
	}
}

// Devin runs the Claude-settings entries too. If a user widens the Claude matcher so it reaches
// Devin, the unflagged call must step aside when Devin's own flagged entry exists (ADR 2026-11-28).
func TestShuntDevinUnflaggedEntryStepsAsideForTheFlaggedOne(t *testing.T) {
	e := newDevinShuntEnv(t)
	big := e.file(t, "big.txt", 500)
	payload := func() string {
		b, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": "read", "tool_input": map[string]any{"file_path": big},
			"session_id": "u1", "prompt_id": "p"})
		return string(b)
	}
	// Devin's config has no flagged entry: the unflagged call IS the one decision
	wantDeny(t, runHookRaw(t, payload(), "shunt"))
	// install the flagged entries for real; now the unflagged copy is silent
	if _, _, err := skills.InstallDevinShunt(); err != nil {
		t.Fatal(err)
	}
	e.config(t, `{"compress":{"shunt_mode":"route"}}`)
	wantPass(t, "unflagged copy under Devin with a flagged entry installed", runHookRaw(t, strings.Replace(payload(), "u1", "u2", 1), "shunt"))
	wantDeny(t, runHookRaw(t, strings.Replace(payload(), "u1", "u3", 1), "shunt", "--host", "devin"))
}

func TestShuntDevinConfigRouteInstallsBothEntriesAndSaysWhatIsMissing(t *testing.T) {
	e := newDevinShuntEnv(t)
	os.Remove(filepath.Join(e.agentsDir(), "ctx-scout.md")) // the warning case
	e.config(t, `{}`)
	devinCfg := filepath.Join(e.xdg, "devin", "config.json")
	os.WriteFile(devinCfg, []byte(`{"agent":{"model":"m"},"hooks":{"PreToolUse":[{"matcher":"^bash$","hooks":[{"type":"command","command":"/usr/bin/user-hook"}]}]}}`), 0o600)
	chdir(t, e.repo)
	out := func(args ...string) string {
		t.Helper()
		rc, o, errb := runWithStdin(t, "", append([]string{"config", "input-compress"}, args...)...)
		if rc != 0 {
			t.Fatalf("%v: rc=%d %s %s", args, rc, o, errb)
		}
		return o
	}
	o := out("shunt-mode", "route")
	if !strings.Contains(o, "devin    ") && !strings.Contains(o, "devin ") {
		t.Fatalf("no devin line in the output: %s", o)
	}
	if !strings.Contains(o, "shunt gate (PreToolUse read|exec, PostToolUse run_subagent") || !strings.Contains(o, "delegate devin on") || !strings.Contains(o, "new Devin session") {
		t.Errorf("route output: %s", o)
	}
	b, _ := os.ReadFile(devinCfg)
	var c struct {
		Hooks map[string][]struct {
			Matcher string                     `json:"matcher"`
			Hooks   []struct{ Command string } `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	find := func(event, cmd string) string {
		for _, g := range c.Hooks[event] {
			for _, h := range g.Hooks {
				if h.Command == cmd {
					return g.Matcher
				}
			}
		}
		return "<absent>"
	}
	if m := find("PreToolUse", "ctx-optimize hook shunt --host devin"); m != skills.DevinShuntPreMatcher {
		t.Errorf("PreToolUse entry matcher %q in %s", m, b)
	}
	if m := find("PostToolUse", "ctx-optimize hook shunt --host devin"); m != skills.DevinShuntPostMatcher {
		t.Errorf("PostToolUse entry matcher %q in %s", m, b)
	}
	if m := find("PreToolUse", "/usr/bin/user-hook"); m != "^bash$" {
		t.Errorf("the user's own hook was disturbed: %q", m)
	}
	before := string(b)
	out("shunt-mode", "route") // idempotent
	if b2, _ := os.ReadFile(devinCfg); string(b2) != before {
		t.Errorf("a second route changed Devin's config")
	}
	e.installWorker(t)
	if o := out("shunt-mode", "route"); strings.Contains(o, "warning: no ctx-scout Devin agent") {
		t.Errorf("worker is installed, the warning must go: %s", o)
	}
	// hooks = NONE writes nothing
	os.WriteFile(devinCfg, []byte(`{"agent":{"model":"m"}}`), 0o600)
	e.config(t, `{"hooks":"NONE","compress":{"shunt_mode":"off"}}`)
	if o := out("shunt-mode", "route"); !strings.Contains(o, "devin    shunt hook skipped (config hooks = NONE)") {
		t.Errorf("hooks NONE: %s", o)
	}
	if b3, _ := os.ReadFile(devinCfg); strings.Contains(string(b3), "shunt") {
		t.Errorf("hooks NONE still wrote the Devin entries: %s", b3)
	}
}

func TestShuntDevinUninstallRemovesOnlyOurEntries(t *testing.T) {
	e := newDevinShuntEnv(t)
	devinCfg := filepath.Join(e.xdg, "devin", "config.json")
	os.MkdirAll(filepath.Dir(devinCfg), 0o755)
	user := `{"matcher":"^bash$","hooks":[{"type":"command","command":"/usr/bin/user-hook"}]}`
	os.WriteFile(devinCfg, []byte(`{"agent":{"model":"m"},"hooks":{"PreToolUse":[`+user+`],"PostToolUse":[`+user+`]}}`), 0o600)
	if _, _, err := skills.InstallDevinPreToolImage(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := skills.InstallDevinPostTool(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := skills.InstallDevinShunt(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(devinCfg)
	for _, want := range []string{"ctx-optimize hook shunt --host devin", "ctx-optimize hook pre-tool --host devin", "ctx-optimize hook post-tool --host devin", "/usr/bin/user-hook"} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("missing %q after installs: %s", want, b)
		}
	}
	// idempotent: a second install changes nothing, and does not mask the image entry
	_, changed, _ := skills.InstallDevinShunt()
	if changed {
		t.Error("second InstallDevinShunt must be a no-op")
	}
	if _, err := skills.RemoveHooks(); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(devinCfg)
	if strings.Contains(string(b), "ctx-optimize hook") {
		t.Errorf("uninstall left one of our entries: %s", b)
	}
	if strings.Count(string(b), "/usr/bin/user-hook") != 2 || !strings.Contains(string(b), `"model": "m"`) {
		t.Errorf("uninstall touched the user's config: %s", b)
	}
}
