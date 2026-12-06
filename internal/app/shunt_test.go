package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/delegatehost"
	"github.com/muthuishere/ctx-optimize/internal/trust"
)

// The shunt gate (ADR 2026-12-06-shunt-gate). Hermetic: TestMain pins HOME,
// XDG_CONFIG_HOME, CLAUDE_CONFIG_DIR and the store; each test makes its own
// store, Claude dir and repo under t.TempDir().

type shuntEnv struct {
	store, claude, repo string
}

// newShuntEnv builds a store with the gate ROUTING and audit on, a Claude dir
// with the ctx-scout agent installed, and an empty repo dir.
func newShuntEnv(t *testing.T) *shuntEnv {
	t.Helper()
	e := &shuntEnv{store: t.TempDir(), claude: t.TempDir(), repo: t.TempDir()}
	t.Setenv("CTX_OPTIMIZE_STORE", e.store)
	t.Setenv("CLAUDE_CONFIG_DIR", e.claude)
	t.Setenv("DEVIN_PROJECT_DIR", "")
	e.config(t, `{"compress":{"shunt_mode":"route"},"compress_audit":"on"}`)
	e.installWorker(t)
	return e
}

func (e *shuntEnv) config(t *testing.T, js string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.store, "config.json"), []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (e *shuntEnv) installWorker(t *testing.T) {
	t.Helper()
	os.MkdirAll(filepath.Join(e.claude, "agents"), 0o755)
	if err := os.WriteFile(filepath.Join(e.claude, "agents", "ctx-scout.md"), []byte("---\nname: ctx-scout\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (e *shuntEnv) file(t *testing.T, name string, lines int) string {
	t.Helper()
	var b strings.Builder
	for i := 0; i < lines; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	p := filepath.Join(e.repo, name)
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func (e *shuntEnv) call(t *testing.T, tool string, input map[string]any, extra map[string]any) string {
	t.Helper()
	m := map[string]any{"session_id": "sess1", "cwd": e.repo, "hook_event_name": "PreToolUse",
		"transcript_path": "/x/t.jsonl", "tool_name": tool, "tool_input": input}
	for k, v := range extra {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	return runHookRaw(t, string(b), "shunt")
}

func (e *shuntEnv) read(t *testing.T, path string, in map[string]any) string {
	t.Helper()
	m := map[string]any{"file_path": path}
	for k, v := range in {
		m[k] = v
	}
	return e.call(t, "Read", m, nil)
}

func (e *shuntEnv) bash(t *testing.T, cmd string) string {
	t.Helper()
	return e.call(t, "Bash", map[string]any{"command": cmd, "description": "d"}, nil)
}

func wantDeny(t *testing.T, out string) string {
	t.Helper()
	var r struct {
		H struct {
			Event  string `json:"hookEventName"`
			Perm   string `json:"permissionDecision"`
			Reason string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.H.Event != "PreToolUse" || r.H.Perm != "deny" {
		t.Fatalf("want a PreToolUse deny, got %q (%v)", out, err)
	}
	return r.H.Reason
}

func wantPass(t *testing.T, what, out string) {
	t.Helper()
	if out != "" {
		t.Fatalf("%s: want a silent pass-through, got %q", what, out)
	}
}

func TestShuntReadGateTable(t *testing.T) {
	e := newShuntEnv(t)
	big := e.file(t, "big.go", 400)
	small := e.file(t, "small.go", 349)
	exact := e.file(t, "exact.go", 350)
	over := e.file(t, "over.go", 351)
	// A minified one-liner: 0 newlines but 200 KB.
	oneLiner := filepath.Join(e.repo, "min.js")
	os.WriteFile(oneLiner, []byte(strings.Repeat("a", 200_000)), 0o644)

	reason := wantDeny(t, e.read(t, big, nil))
	for _, w := range []string{"400 lines", "ctx-scout", "offset and limit", "same file whole again"} {
		if !strings.Contains(reason, w) {
			t.Errorf("reason lacks %q: %s", w, reason)
		}
	}
	wantDeny(t, e.read(t, over, nil))
	if r := wantDeny(t, e.read(t, oneLiner, nil)); !strings.Contains(r, "196 KB") {
		t.Errorf("a one-liner is judged by bytes and says so: %s", r)
	}
	wantPass(t, "349 lines", e.read(t, small, nil))
	wantPass(t, "350 lines (the threshold is exclusive)", e.read(t, exact, nil))
	wantPass(t, "offset", e.read(t, big, map[string]any{"offset": 10}))
	wantPass(t, "limit", e.read(t, big, map[string]any{"limit": 50}))
	wantPass(t, "offset+limit", e.read(t, big, map[string]any{"offset": 1, "limit": 20}))
	wantPass(t, "pages", e.read(t, big, map[string]any{"pages": "1-3"}))
	wantPass(t, "missing file", e.read(t, filepath.Join(e.repo, "nope.go"), nil))
	wantPass(t, "empty path", e.read(t, "", nil))
	wantPass(t, "a directory", e.read(t, e.repo, nil))
	wantPass(t, "~ path", e.read(t, "~/big.go", nil))
	for _, n := range []string{"shot.png", "doc.pdf", "nb.ipynb", "pic.jpg"} {
		p := filepath.Join(e.repo, n)
		os.WriteFile(p, []byte(strings.Repeat("x\n", 5000)), 0o644)
		wantPass(t, n, e.read(t, p, nil))
	}
	// A relative path is resolved against cwd.
	e.file(t, "rel.go", 400)
	wantDeny(t, e.read(t, "rel.go", nil))
}

func TestShuntBashGateTable(t *testing.T) {
	e := newShuntEnv(t)
	big := e.file(t, "big.log", 2000)
	e.file(t, "tiny.txt", 3)
	e.file(t, "spaced name.log", 2000)
	deny := []string{
		"cat " + big,
		"cat -n " + big,
		"cat big.log", // relative to cwd
		"less " + big,
		"more " + big,
		"head -n 4000 " + big,
		"head -4000 " + big,
		"tail -n +10 " + big, // from line 10 to the end is a dump
		"tail -n 5000 " + big,
		"cat tiny.txt big.log", // one big file among several
		"cat \"big.log\"",      // one plainly quoted path (no shell parsing beyond that)
		"cat 'big.log'",
		"cat -n \"big.log\"",
		"head -n 4000 'big.log'",
		"cat \"spaced name.log\"",
	}
	for i, c := range deny {
		// every deny is the FIRST whole read of that file: use a fresh session each time
		out := e.call(t, "Bash", map[string]any{"command": c}, map[string]any{"session_id": fmt.Sprintf("s%d", i)})
		r := wantDeny(t, out)
		if !strings.Contains(r, "sed -n") {
			t.Errorf("%q: a Bash deny names the ranged alternatives: %s", c, r)
		}
	}
	pass := []string{
		"head " + big,    // 10 lines
		"head -5 " + big, // Spotify blocks this one
		"head -n 20 " + big,
		"head -n 350 " + big, // at the threshold
		"tail -20 " + big,
		"tail " + big,
		"tail -f " + big,
		"head -c 100 " + big,
		"tail -n 100 " + big,
		"cat tiny.txt",
		"cat " + filepath.Join(e.repo, "missing.log"),
		"cat " + big + " | grep ERROR",
		"cat " + big + " > /dev/null",
		"cd " + e.repo + " && cat big.log", // a chain is not parsed: conservative
		"grep ERROR " + big,
		"sed -n 10,40p " + big,
		"awk 'NR<5' " + big,
		"wc -l " + big,
		"ls -la",
		"git status",
		"cat *.log",
		"cat $(echo " + big + ")",
		"cat " + big + "; true",
		"cat \"$HOME/big.log\"",    // an expansion inside quotes
		"cat \"" + big + "\" | wc", // quoted AND piped
		"cat \"" + big + "\" > /dev/null",
		"cat \"a\" \"b\"", // two quoted words: not parsed
		"cat \"big.log\" 'big.log'",
		"cat \"\"",
		"cat '-n'",
		"echo hi; cat \"" + big + "\"",
		"cat -",
		"",
	}
	for i, c := range pass {
		out := e.call(t, "Bash", map[string]any{"command": c}, map[string]any{"session_id": fmt.Sprintf("p%d", i)})
		wantPass(t, fmt.Sprintf("%q", c), out)
	}
}

func TestShuntDenyOnceThenAllowPerSession(t *testing.T) {
	e := newShuntEnv(t)
	big := e.file(t, "big.go", 500)
	other := e.file(t, "other.go", 500)
	sess := func(id string) map[string]any { return map[string]any{"session_id": id} }
	read := func(p, id string) string {
		return e.call(t, "Read", map[string]any{"file_path": p}, sess(id))
	}
	wantDeny(t, read(big, "A"))
	wantPass(t, "the repeat of the same file in the same session", read(big, "A"))
	wantPass(t, "and again", read(big, "A"))
	wantDeny(t, read(other, "A")) // a different file is its own first read
	wantDeny(t, read(big, "B"))   // another session starts over
	// The memory is shared across the two gates: the Bash dump of an already denied file passes.
	if out := e.call(t, "Bash", map[string]any{"command": "cat " + big}, sess("A")); out != "" {
		t.Errorf("cat after a denied Read of the same file passes (repeat), got %q", out)
	}
	// The memory holds hashes, never paths.
	ents, _ := os.ReadDir(filepath.Join(e.store, "shunt"))
	if len(ents) == 0 {
		t.Fatal("no state written")
	}
	for _, en := range ents {
		b, _ := os.ReadFile(filepath.Join(e.store, "shunt", en.Name()))
		if strings.Contains(string(b), "big.go") || strings.Contains(string(b), e.repo) {
			t.Errorf("state names a path: %q", b)
		}
	}
}

func TestShuntSafeFallbacksAllowTheOriginalCall(t *testing.T) {
	e := newShuntEnv(t)
	big := e.file(t, "big.go", 500)
	read := func(extra map[string]any) string {
		return e.call(t, "Read", map[string]any{"file_path": big}, extra)
	}

	t.Run("a subagent's own read is never blocked", func(t *testing.T) {
		wantPass(t, "agent_id set", read(map[string]any{"agent_id": "agent-1", "agent_type": "ctx-scout", "session_id": "sub"}))
	})
	t.Run("no session id: cannot promise the repeat escape", func(t *testing.T) {
		wantPass(t, "empty session", read(map[string]any{"session_id": ""}))
	})
	t.Run("devin", func(t *testing.T) {
		t.Setenv("DEVIN_PROJECT_DIR", "/p")
		wantPass(t, "devin-run claude entry (no transcript)", read(map[string]any{"session_id": "d1", "transcript_path": ""}))
		// the flagged Devin entry
		b, _ := json.Marshal(map[string]any{"session_id": "d2", "cwd": e.repo, "tool_name": "Read", "tool_input": map[string]any{"file_path": big}})
		wantPass(t, "--host devin", runHookRaw(t, string(b), "shunt", "--host", "devin"))
	})
	t.Run("karya", func(t *testing.T) {
		b, _ := json.Marshal(map[string]any{"session_id": "k1", "cwd": e.repo, "tool_name": "Read", "tool_input": map[string]any{"file_path": big}})
		wantPass(t, "--host karya", runHookRaw(t, string(b), "shunt", "--host", "karya"))
	})
	t.Run("other tools", func(t *testing.T) {
		wantPass(t, "Grep", e.call(t, "Grep", map[string]any{"pattern": "x", "path": big}, map[string]any{"session_id": "g"}))
		wantPass(t, "view_image", e.call(t, "view_image", map[string]any{"path": big}, map[string]any{"session_id": "g"}))
	})
	t.Run("a path inside the store root is a recovery read", func(t *testing.T) {
		art := filepath.Join(e.store, "artifacts")
		os.MkdirAll(art, 0o755)
		p := filepath.Join(art, "abc.txt")
		os.WriteFile(p, []byte(strings.Repeat("x\n", 5000)), 0o644)
		wantPass(t, "artifact", e.call(t, "Read", map[string]any{"file_path": p}, map[string]any{"session_id": "r1"}))
	})
	t.Run("bad payloads", func(t *testing.T) {
		for _, p := range []string{"", "not json", "{}", `{"tool_name":"Read"}`, `{"tool_name":"Read","tool_input":{"file_path":5}}`, `{"tool_name":"Bash","tool_input":{"command":7}}`} {
			wantPass(t, p, runHookRaw(t, p, "shunt"))
		}
	})
	t.Run("no ctx-scout installed: nothing to route to", func(t *testing.T) {
		os.Remove(filepath.Join(e.claude, "agents", "ctx-scout.md"))
		defer e.installWorker(t)
		wantPass(t, "no worker", read(map[string]any{"session_id": "nw"}))
	})
	t.Run("a repo-level ctx-scout counts only for a trusted repo", func(t *testing.T) {
		os.Remove(filepath.Join(e.claude, "agents", "ctx-scout.md"))
		defer e.installWorker(t)
		os.MkdirAll(filepath.Join(e.repo, ".claude", "agents"), 0o755)
		os.WriteFile(filepath.Join(e.repo, ".claude", "agents", "ctx-scout.md"), []byte("x"), 0o644)
		defer os.RemoveAll(filepath.Join(e.repo, ".claude"))
		// The GLOBAL gate is on (e.config) and a worker file exists, but the repo shipped it
		// and the user never approved the repo: nothing to route to (review fix 4).
		wantPass(t, "repo-shipped worker, untrusted repo", read(map[string]any{"session_id": "rl0"}))
		if err := trust.Record(e.store, e.repo); err != nil {
			t.Fatal(err)
		}
		wantDeny(t, read(map[string]any{"session_id": "rl"}))
		// Editing the shipped agent after approval is untrusted again.
		os.WriteFile(filepath.Join(e.repo, ".claude", "agents", "ctx-scout.md"), []byte("changed"), 0o644)
		wantPass(t, "agent file changed after approval", read(map[string]any{"session_id": "rl2"}))
	})
	t.Run("an unwritable state dir is a possible loop: allow", func(t *testing.T) {
		os.RemoveAll(filepath.Join(e.store, "shunt"))
		os.WriteFile(filepath.Join(e.store, "shunt"), []byte("a file where the dir should be"), 0o644)
		defer os.Remove(filepath.Join(e.store, "shunt"))
		wantPass(t, "no state", read(map[string]any{"session_id": "ns"}))
	})
}

func TestShuntOffByDefaultAndMalformedConfig(t *testing.T) {
	e := newShuntEnv(t)
	big := e.file(t, "big.go", 500)
	for name, cfg := range map[string]string{
		"no config":      "",
		"empty object":   `{}`,
		"mode off":       `{"compress":{"shunt_mode":"off"}}`,
		"mode garbage":   `{"compress":{"shunt_mode":"banana"}}`,
		"not json":       `{{{`,
		"compress wrong": `{"compress":"route"}`,
		"all on only":    `{"all":"on","input_compression":"on","image_compression":"on"}`, // compression on never turns the gate on
	} {
		if cfg == "" {
			os.Remove(filepath.Join(e.store, "config.json"))
		} else {
			e.config(t, cfg)
		}
		wantPass(t, name, e.read(t, big, map[string]any{}))
	}
}

func TestShuntThresholdsAreConfigurable(t *testing.T) {
	e := newShuntEnv(t)
	f100 := e.file(t, "f100.go", 100)
	wantPass(t, "100 lines at the default", e.read(t, f100, nil))
	e.config(t, `{"compress":{"shunt_mode":"route","shunt_lines":50}}`)
	wantDeny(t, e.read(t, f100, nil))
	e.config(t, `{"compress":{"shunt_mode":"route","shunt_bytes":100}}`)
	big := e.file(t, "b.go", 30) // under 350 lines but over 100 bytes
	if r := wantDeny(t, e.read(t, big, nil)); !strings.Contains(r, "KB") {
		t.Errorf("by bytes: %s", r)
	}
	// head -n N compares N with shunt_lines
	e.config(t, `{"compress":{"shunt_mode":"route","shunt_lines":50}}`)
	g := e.file(t, "g.log", 400)
	wantPass(t, "head -n 40 at shunt_lines 50", e.bash(t, "head -n 40 "+g))
	wantDeny(t, e.bash(t, "head -n 60 "+g))
}

func TestShuntProjectConfigBeatsGlobal(t *testing.T) {
	e := newShuntEnv(t)
	big := e.file(t, "big.go", 500)
	os.Remove(filepath.Join(e.store, "config.json")) // global unset: a project may turn the gate on
	wantPass(t, "global unset, project unset", e.read(t, big, nil))
	os.MkdirAll(filepath.Join(e.repo, ".ctxoptimize"), 0o755)
	proj := filepath.Join(e.repo, ".ctxoptimize", "config.json")
	os.WriteFile(proj, []byte(`{"name":"x","compress":{"shunt_mode":"route"}}`), 0o644)
	// An untrusted repo cannot switch routing on for itself; the user approving it can.
	wantPass(t, "global unset, project route, repo not trusted", e.read(t, big, nil))
	if err := trust.Record(e.store, e.repo); err != nil {
		t.Fatal(err)
	}
	wantDeny(t, e.read(t, big, nil))
	// A project off narrows a global route.
	e.config(t, `{"compress":{"shunt_mode":"route"}}`)
	os.WriteFile(proj, []byte(`{"name":"x","compress":{"shunt_mode":"off"}}`), 0o644)
	wantPass(t, "global route, project off", e.read(t, big, nil))
}

// ADR 2026-12-06-config-scope, 2 and 4: the gate is a gated switch. A GLOBAL explicit
// off (the machine veto) or all=off beats a project route; the repo cannot widen past it.
func TestShuntMachineVetoAndAllOff(t *testing.T) {
	e := newShuntEnv(t)
	big := e.file(t, "big.go", 500)
	os.MkdirAll(filepath.Join(e.repo, ".ctxoptimize"), 0o755)
	proj := filepath.Join(e.repo, ".ctxoptimize", "config.json")
	os.WriteFile(proj, []byte(`{"name":"x","compress":{"shunt_mode":"route"}}`), 0o644)
	e.config(t, `{"compress":{"shunt_mode":"off"}}`)
	wantPass(t, "global shunt off vetoes a project route", e.read(t, big, nil))
	e.config(t, `{"all":"off","compress":{"shunt_mode":"route"}}`)
	wantPass(t, "global all=off stops the gate", e.read(t, big, nil))
	e.config(t, `{"compress":{"shunt_mode":"route"}}`)
	os.WriteFile(proj, []byte(`{"name":"x","all":"off"}`), 0o644)
	wantPass(t, "project all=off stops the gate", e.read(t, big, nil))
	e.config(t, `{"compress":{"shunt_mode":"route"}}`)
	os.WriteFile(proj, []byte(`{"name":"x"}`), 0o644)
	wantDeny(t, e.read(t, big, nil))
}

func TestShuntAuditRowsAreNumbersOnlyAndOnlyWhenAuditIsOn(t *testing.T) {
	e := newShuntEnv(t)
	big := e.file(t, "secret-name-big.go", 500)
	small := e.file(t, "small.go", 5)
	wantDeny(t, e.read(t, big, nil))
	wantPass(t, "repeat", e.read(t, big, nil))
	wantPass(t, "small (not a candidate: no row)", e.read(t, small, nil))
	e.call(t, "Read", map[string]any{"file_path": big}, map[string]any{"agent_id": "a", "session_id": "other"})
	raw, err := os.ReadFile(filepath.Join(e.store, "compress.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	rows := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(rows) != 3 {
		t.Fatalf("want 3 rows (denied, allowed-repeat, subagent), got %d: %s", len(rows), raw)
	}
	var reasons []string
	for _, r := range rows {
		var m map[string]any
		json.Unmarshal([]byte(r), &m)
		if m["kind"] != "shunt" || m["host"] != "claude" || m["tool"] != "Read" {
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
	var first map[string]any
	json.Unmarshal([]byte(rows[0]), &first)
	if first["lines"].(float64) != 500 || first["tokens_before"].(float64) <= 0 {
		t.Errorf("numbers missing: %v", first)
	}

	// audit OFF: the gate still decides, but writes nothing.
	os.Remove(filepath.Join(e.store, "compress.ndjson"))
	e.config(t, `{"compress":{"shunt_mode":"route"}}`)
	wantDeny(t, e.read(t, e.file(t, "another.go", 500), nil))
	if _, err := os.Stat(filepath.Join(e.store, "compress.ndjson")); err == nil {
		t.Error("audit off: no row may be written")
	}
}

func TestShuntNeverCreatesAStore(t *testing.T) {
	e := newShuntEnv(t)
	big := e.file(t, "big.go", 500)
	gone := filepath.Join(t.TempDir(), "nostore")
	t.Setenv("CTX_OPTIMIZE_STORE", gone)
	// No store root: the config is unreadable so mode is off, and nothing is created.
	wantPass(t, "no store", e.read(t, big, nil))
	if _, err := os.Stat(gone); err == nil {
		t.Error("the hook created a store directory")
	}
}

func TestShuntUsageLineIsNotCountedAsSaved(t *testing.T) {
	e := newShuntEnv(t)
	wantDeny(t, e.read(t, e.file(t, "a.go", 500), nil))
	wantDeny(t, e.read(t, e.file(t, "b.go", 800), nil))
	rc, out, errb := runWithStdin(t, "", "usage", "--compress")
	if rc != 0 {
		t.Fatalf("rc=%d %s", rc, errb)
	}
	if !strings.Contains(out, "shunt: 2 large read(s) seen, 2 denied") || !strings.Contains(out, "not counted as saved") {
		t.Errorf("usage --compress: %s", out)
	}
	rc, js, _ := runWithStdin(t, "", "usage", "--compress", "--json")
	var m struct {
		Shunt map[string]any `json:"shunt"`
		Saved int            `json:"bytes_saved"`
	}
	if rc != 0 || json.Unmarshal([]byte(js), &m) != nil || m.Shunt["denied"].(float64) != 2 || m.Saved != 0 {
		t.Errorf("json: rc=%d %s", rc, js)
	}
}

func TestShuntConfigKeysAndHookInstall(t *testing.T) {
	e := newShuntEnv(t)
	e.config(t, `{}`)
	chdir(t, e.repo)                                             // the worker lookup walks up from the cwd: keep this repo's own .claude out of it
	os.Remove(filepath.Join(e.claude, "agents", "ctx-scout.md")) // the warning case first
	settings := filepath.Join(e.claude, "settings.json")
	run := func(args ...string) string {
		t.Helper()
		rc, out, errb := runWithStdin(t, "", append([]string{"config", "input-compress"}, args...)...)
		if rc != 0 {
			t.Fatalf("%v: rc=%d out=%s err=%s", args, rc, out, errb)
		}
		return out
	}
	if got := strings.TrimSpace(run("shunt-mode")); got != "0" && got != "" {
		t.Errorf("default read-back: %q", got)
	}
	if _, err := os.Stat(settings); err == nil {
		t.Fatal("reading must not install anything")
	}
	out := run("shunt-mode", "route")
	if !strings.Contains(out, "shunt gate (PreToolUse, Read|Bash)") || !strings.Contains(out, "delegate claude on") || !strings.Contains(out, "restart Claude Code") {
		t.Errorf("route output: %s", out)
	}
	b, _ := os.ReadFile(settings)
	var s struct {
		Hooks map[string][]struct {
			Matcher string                     `json:"matcher"`
			Hooks   []struct{ Command string } `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(b, &s); err != nil || len(s.Hooks["PreToolUse"]) != 1 || s.Hooks["PreToolUse"][0].Matcher != "Read|Bash" ||
		s.Hooks["PreToolUse"][0].Hooks[0].Command != "ctx-optimize hook shunt" {
		t.Fatalf("settings.json: %s (%v)", b, err)
	}
	before := string(b)
	run("shunt-mode", "route") // idempotent
	if b2, _ := os.ReadFile(settings); string(b2) != before {
		t.Errorf("a second route changed settings.json")
	}
	if got := strings.TrimSpace(run("shunt-mode")); got != "route" {
		t.Errorf("read-back: %q", got)
	}
	run("shunt-lines", "200")
	run("shunt-bytes", "9000")
	if run("shunt-lines") != "200\n" || run("shunt-bytes") != "9000\n" {
		t.Error("int keys do not round-trip")
	}
	// invalid values are refused and change nothing
	for _, bad := range [][]string{{"shunt-mode", "on"}, {"shunt-mode", "banana"}, {"shunt-lines", "-1"}, {"shunt-lines", "abc"}} {
		if rc, _, _ := runWithStdin(t, "", append([]string{"config", "input-compress"}, bad...)...); rc == 0 {
			t.Errorf("%v must be refused", bad)
		}
	}
	// off leaves the hook installed and sets the mode back
	run("shunt-mode", "off")
	if b3, _ := os.ReadFile(settings); string(b3) != before {
		t.Errorf("off must leave the hook installed")
	}
	// the Claude entry and the image hook do not mask each other
	e.installWorker(t)
	run("image-mode", "shrink")
	run("shunt-mode", "route")
	b4, _ := os.ReadFile(settings)
	if !strings.Contains(string(b4), "ctx-optimize hook shunt") {
		t.Errorf("lost the shunt entry: %s", b4)
	}
	// --project writes the config of the repo the cwd is in (the temp repo: chdir above), never ours.
	os.MkdirAll(filepath.Join(e.repo, ".ctxoptimize"), 0o755)
	projCfg := filepath.Join(e.repo, ".ctxoptimize", "config.json")
	os.WriteFile(projCfg, []byte(`{"name":"x"}`), 0o644)
	if rc, out, errb := runWithStdin(t, "", "config", "input-compress", "shunt-lines", "123", "--project"); rc != 0 {
		t.Fatalf("--project: rc=%d %s %s", rc, out, errb)
	}
	if b, _ := os.ReadFile(projCfg); !strings.Contains(string(b), "shunt_lines") || !strings.Contains(string(b), "123") {
		t.Errorf("project config: %s", b)
	}
}

func TestShuntInstallerCoexistsWithImageHookAndUninstallRemovesIt(t *testing.T) {
	e := newShuntEnv(t)
	settings := filepath.Join(e.claude, "settings.json")
	os.WriteFile(settings, []byte(`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"my-own-hook"}]}]}}`), 0o644)
	if rc, out, errb := runWithStdin(t, "", "install", "--claude", "--compress"); rc != 0 {
		t.Fatalf("install: %s %s", out, errb)
	}
	runWithStdin(t, "", "config", "input-compress", "shunt-mode", "route")
	b, _ := os.ReadFile(settings)
	for _, w := range []string{"my-own-hook", "ctx-optimize hook pre-tool", "ctx-optimize hook shunt", "Read|read", "Read|Bash"} {
		if !strings.Contains(string(b), w) {
			t.Errorf("settings.json lacks %q:\n%s", w, b)
		}
	}
	if rc, out, errb := runWithStdin(t, "", "uninstall"); rc != 0 {
		t.Fatalf("uninstall: %s %s", out, errb)
	}
	b, _ = os.ReadFile(settings)
	if strings.Contains(string(b), "ctx-optimize hook") || !strings.Contains(string(b), "my-own-hook") {
		t.Errorf("uninstall must remove ours and keep the user's:\n%s", b)
	}
}

// The gate routes to a role that "delegate claude on" really installs, and that
// role is the read-only cheap one: pinned here so a rename or a role change in
// internal/delegatehost cannot silently turn the gate into a dead end.
func TestShuntWorkerRoleIsTheDelegateHostScout(t *testing.T) {
	cfg := (&delegatehost.ClaudeAdapter{}).DefaultConfig()
	r, ok := cfg.Roles[shuntWorkerRole]
	if !ok || !r.Enabled || !r.ReadOnly {
		t.Fatalf("role %q must exist, enabled and read-only in the delegate host defaults: %+v", shuntWorkerRole, r)
	}
	if r.Model != "haiku" {
		t.Errorf("the gate's worker is the cheap tier; role model is %q", r.Model)
	}
	hasRead := false
	for _, tl := range r.Tools {
		if tl == "Read" {
			hasRead = true
		}
	}
	if !hasRead {
		t.Errorf("the worker must be able to Read: %v", r.Tools)
	}
}

// With the gate on, the image hook and PostToolUse compression are unchanged.
func TestShuntLeavesImageAndCompressionBehaviourAlone(t *testing.T) {
	e := newShuntEnv(t)
	e.config(t, `{"all":"on","compress_audit":"on","compress":{"shunt_mode":"route"}}`)
	img := bigPNG(t, e.repo, "shot.png", 1920, 1080)
	in := updatedInput(t, runHookRaw(t, preToolPayload("Read", "file_path", img, e.repo), "pre-tool"))
	if in["file_path"] == img {
		t.Error("the image hook must still shrink with the gate on")
	}
	// and the pre-tool image hook never denies a text read
	big := e.file(t, "big.go", 500)
	wantPass(t, "pre-tool on a big text read", runHookRaw(t, preToolPayload("Read", "file_path", big, e.repo), "pre-tool"))
	// the PostToolUse compression of a big result is untouched
	out := runHookRaw(t, claudeBashPayload("seq 1 3000", manyLines(3000), "", nil), "post-tool")
	if !strings.Contains(out, "Original:") {
		t.Errorf("post-tool compression changed: %q", out)
	}
}

func TestShuntLineCounter(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		body  string
		limit int
		n     int
		over  bool
	}{
		{"", 3, 0, false},
		{"a", 3, 1, false},
		{"a\n", 3, 1, false},
		{"a\nb\nc\n", 3, 3, false},
		{"a\nb\nc\nd", 3, 4, true},
		{"a\nb\nc\nd\n", 3, 4, true},
	}
	for i, c := range cases {
		p := filepath.Join(dir, fmt.Sprint(i))
		os.WriteFile(p, []byte(c.body), 0o644)
		n, over := shuntCountLines(p, c.limit)
		if over != c.over || (!over && n != c.n) {
			t.Errorf("%q limit %d: got (%d,%v) want (%d,%v)", c.body, c.limit, n, over, c.n, c.over)
		}
	}
	// stops early: a huge file is not read whole
	big := filepath.Join(dir, "big")
	os.WriteFile(big, []byte(strings.Repeat("x\n", 1_000_000)), 0o644)
	if n, over := shuntCountLines(big, 350); !over || n > 40_000 {
		t.Errorf("counted %d lines of a 1M-line file: it must stop soon after the limit", n)
	}
}

func chdir(t *testing.T, dir string) {
	t.Helper()
	old, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(old) })
}

// Every file a multi-file dump names is remembered, not only the largest.
func TestShuntMultiFileDumpRemembersEveryFile(t *testing.T) {
	e := newShuntEnv(t)
	a := e.file(t, "a.log", 400)
	b := e.file(t, "b.log", 900) // the largest
	c := e.file(t, "c.log", 500)
	sess := map[string]any{"session_id": "multi"}
	wantDeny(t, e.call(t, "Bash", map[string]any{"command": "cat a.log b.log"}, sess))
	wantPass(t, "whole read of the smaller file named in the same dump", e.call(t, "Read", map[string]any{"file_path": a}, sess))
	wantPass(t, "whole read of the largest", e.call(t, "Read", map[string]any{"file_path": b}, sess))
	wantPass(t, "the same dump again", e.call(t, "Bash", map[string]any{"command": "cat a.log b.log"}, sess))
	// one unseen file in the mix is a first read again
	wantDeny(t, e.call(t, "Bash", map[string]any{"command": "cat a.log c.log"}, sess))
	wantPass(t, "c now remembered", e.call(t, "Read", map[string]any{"file_path": c}, sess))
}

// Parallel tool calls on the same big file: exactly one is the first read.
func TestShuntClaimIsAtomicUnderParallelCalls(t *testing.T) {
	root := t.TempDir()
	const n = 40
	res := make(chan shuntClaimResult, n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		go func() {
			<-start
			res <- shuntClaim(root, "par", []string{"/x/big.go", "/x/other.go"})
		}()
	}
	close(start)
	counts := map[shuntClaimResult]int{}
	for i := 0; i < n; i++ {
		counts[<-res]++
	}
	if counts[shuntFirst] != 1 || counts[shuntRepeat] != n-1 || counts[shuntNoState] != 0 {
		t.Fatalf("want 1 first and %d repeats, got first=%d repeat=%d nostate=%d", n-1, counts[shuntFirst], counts[shuntRepeat], counts[shuntNoState])
	}
	// the lock is released, and the state holds one line per file (no duplicates from the race)
	if _, err := os.Stat(shuntStatePath(root, "par") + ".lock"); err == nil {
		t.Error("lock file left behind")
	}
	b, _ := os.ReadFile(shuntStatePath(root, "par"))
	if got := len(strings.Fields(string(b))); got != 2 {
		t.Errorf("state lines: %d (%q)", got, b)
	}
	// two different files raced together: each is its own first
	var first int32
	done := make(chan struct{})
	for _, p := range []string{"/y/a.go", "/y/b.go"} {
		go func(p string) {
			if shuntClaim(root, "par2", []string{p}) == shuntFirst {
				atomic.AddInt32(&first, 1)
			}
			done <- struct{}{}
		}(p)
	}
	<-done
	<-done
	if first != 2 {
		t.Errorf("two different files are each a first read, got %d", first)
	}
}

// The real thing: the hook entry point from parallel goroutines is covered above by the claim;
// here the lock edge cases.
func TestShuntLockStaleAndUnavailable(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "shunt"), 0o700)
	lock := shuntStatePath(root, "stale") + ".lock"
	os.WriteFile(lock, nil, 0o600)
	old := time.Now().Add(-time.Minute)
	os.Chtimes(lock, old, old)
	if r := shuntClaim(root, "stale", []string{"/p"}); r != shuntFirst {
		t.Errorf("a dead holder's lock must be taken over, got %v", r)
	}
	if shuntClaim(filepath.Join(root, "missing"), "s", []string{"/p"}) != shuntNoState {
		t.Error("no store: no state")
	}
	if shuntClaim(root, "s", nil) != shuntNoState {
		t.Error("no paths: no state")
	}
	// a fresh lock held by someone else for longer than we wait: allow, never block
	held := shuntStatePath(root, "held") + ".lock"
	os.WriteFile(held, nil, 0o600)
	start := time.Now()
	if r := shuntClaim(root, "held", []string{"/p"}); r != shuntNoState {
		t.Errorf("a held lock must end as no-state, got %v", r)
	}
	if time.Since(start) > 3*time.Second {
		t.Errorf("waited %v for a lock", time.Since(start))
	}
}
