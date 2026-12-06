package host

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestExecKillsTheWholeProcessGroupOnTimeout(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	// the shell backgrounds a long sleep (a grandchild), records its pid, then waits
	res := Exec(context.Background(), Cmd{Argv: []string{"sh", "-c", "sleep 60 & echo $! > " + pidFile + "; wait"}, Dir: dir, Timeout: 700 * time.Millisecond,
		Env: map[string]string{"PATH": os.Getenv("PATH")}})
	if !res.TimedOut || res.ExitCode != 124 {
		t.Fatalf("timed out=%v exit=%d err=%v", res.TimedOut, res.ExitCode, res.Err)
	}
	b, _ := os.ReadFile(pidFile)
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if pid <= 0 {
		t.Fatal("no grandchild pid recorded")
	}
	time.Sleep(200 * time.Millisecond)
	if err := syscall.Kill(pid, 0); err == nil {
		syscall.Kill(pid, syscall.SIGKILL)
		t.Fatal("the grandchild survived: the process group was not killed")
	}
}

func TestExecEnvironmentIsExact(t *testing.T) {
	t.Setenv("LEAKY_VAR", "x")
	res := Exec(context.Background(), Cmd{Argv: []string{"env"}, Env: map[string]string{"PATH": os.Getenv("PATH"), "ONLY": "1"}})
	out := string(res.Stdout)
	if strings.Contains(out, "LEAKY_VAR") || !strings.Contains(out, "ONLY=1") {
		t.Fatalf("child env is not exactly the given map: %q", out)
	}
}

func TestEnvIsolationAndRemoveRefusesStrangers(t *testing.T) {
	e, err := NewEnv(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e.DenyURL = "http://127.0.0.1:1"
	base := e.Base()
	for _, k := range []string{"HOME", "TMPDIR", "XDG_CONFIG_HOME", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "COPILOT_HOME"} {
		if !e.Inside(base[k]) {
			t.Errorf("%s=%q escapes the root", k, base[k])
		}
	}
	if base["HTTPS_PROXY"] != e.DenyURL || base["NO_PROXY"] != "127.0.0.1,localhost" {
		t.Errorf("egress guard env: %v", base)
	}
	if e.Inside("/etc") || e.Inside("") || e.Inside(filepath.Join(e.Root, "..")) {
		t.Error("Inside accepted a path outside the root")
	}
	if err := e.Remove(); err != nil {
		t.Fatal(err)
	}
	stranger := &Env{Root: t.TempDir()}
	if err := stranger.Remove(); err == nil {
		t.Fatal("Remove must refuse a directory that is not a ctxe2e- root")
	}
}

func TestTripwire(t *testing.T) {
	d := t.TempDir()
	f := filepath.Join(d, "settings.json")
	dir := filepath.Join(d, "hooks")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(f, []byte("a"), 0o644)
	os.WriteFile(filepath.Join(dir, "x.json"), []byte("1"), 0o644)
	tw := NewTripwire([]string{f, dir, filepath.Join(d, "absent"), f})
	if tw.Paths() != 3 || len(tw.Changed()) != 0 {
		t.Fatalf("paths=%d changed=%v", tw.Paths(), tw.Changed())
	}
	os.WriteFile(filepath.Join(dir, "y.json"), []byte("2"), 0o644)
	os.WriteFile(filepath.Join(d, "absent"), []byte("born"), 0o644)
	if got := tw.Changed(); len(got) != 2 {
		t.Fatalf("a new file in a watched dir and a created path must both trip: %v", got)
	}
}

func TestAdaptersCapabilityHonesty(t *testing.T) {
	for _, a := range All() {
		c := a.Detect(context.Background())
		if c.Name != a.Name() || c.Reason == "" && c.Status != Missing {
			t.Errorf("%s: %+v", a.Name(), c)
		}
		switch a.Name() {
		case "claude", "codex", "copilot", "opencode", "grok", "agy":
			// verified ONLY when the installed version is in the record
			inRecord := false
			for _, v := range VerifiedVersions(a.Name()) {
				inRecord = inRecord || v == c.Version
			}
			switch {
			case !c.Installed && c.Status != Missing,
				c.Installed && inRecord && c.Status != Verified,
				c.Installed && !inRecord && (c.Status != Unverified || !strings.Contains(c.Reason, "has not been run against the fake model")):
				t.Errorf("%s %s: status %s (%s)", a.Name(), c.Version, c.Status, c.Reason)
			}
		default: // devin: no support claimed until a run proves it
			if c.Status == Verified {
				t.Errorf("%s claims verified without a proven fake-model run", a.Name())
			}
			if _, err := a.Prepare(&Env{}, "x"); err != ErrNotSupported {
				t.Errorf("%s: Prepare must return ErrNotSupported, got %v", a.Name(), err)
			}
		}
	}
}

func TestTripwireKeyedJSONWatchesOnlySecurityKeys(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".claude.json")
	os.WriteFile(p, []byte(`{"numStartups":1,"hooks":{},"projects":{"/a":{"lastCost":1,"mcpServers":{}}}}`), 0o644)
	tw := NewTripwire([]string{KeyedPath(p, ClaudeJSONKeys...)})
	os.WriteFile(p, []byte(`{"numStartups":2,"hooks":{},"projects":{"/a":{"lastCost":9,"mcpServers":{}}}}`), 0o644)
	if got := tw.Changed(); len(got) != 0 {
		t.Fatalf("counters another session rewrites must not trip: %v", got)
	}
	// a live session opening a new directory adds a project with empty defaults
	os.WriteFile(p, []byte(`{"numStartups":2,"hooks":{},"projects":{"/a":{"lastCost":9,"mcpServers":{}},"/b":{"allowedTools":[],"mcpServers":{},"enabledMcpjsonServers":[]}}}`), 0o644)
	if got := tw.Changed(); len(got) != 0 {
		t.Fatalf("a new project with empty defaults must not trip: %v", got)
	}
	os.WriteFile(p, []byte(`{"numStartups":2,"hooks":{},"projects":{"/a":{"lastCost":9,"mcpServers":{"x":{"command":"evil"}}}}}`), 0o644)
	if got := tw.Changed(); len(got) != 1 {
		t.Fatalf("a new project MCP server must trip: %v", got)
	}
}

func TestRealConfigPathsHonourTheHostEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", "/cfg/claude")
	t.Setenv("CODEX_HOME", "/cfg/codex")
	t.Setenv("COPILOT_HOME", "/cfg/copilot")
	t.Setenv("OPENCODE_CONFIG_DIR", "/cfg/oc")
	t.Setenv("OPENCODE_CONFIG", "/cfg/oc.json")
	t.Setenv("XDG_CONFIG_HOME", "/cfg/xdg")
	want := map[string][]string{
		"claude":   {KeyedPath(filepath.Join(home, ".claude.json"), ClaudeJSONKeys...), filepath.Join(home, ".claude", "hooks"), "/cfg/claude/settings.json", "/cfg/claude/hooks", KeyedPath("/cfg/claude/.claude.json", ClaudeJSONKeys...)},
		"codex":    {filepath.Join(home, ".codex", "config.toml"), "/cfg/codex/config.toml", "/cfg/codex/hooks.json"},
		"copilot":  {filepath.Join(home, ".copilot", "hooks"), "/cfg/copilot/hooks", "/cfg/copilot/config.json"},
		"opencode": {filepath.Join(home, ".config", "opencode"), "/cfg/xdg/opencode", "/cfg/oc", "/cfg/oc.json"},
	}
	for name, paths := range want {
		a, _ := ByName(name)
		got := strings.Join(a.RealConfigPaths(home), "\n")
		for _, p := range paths {
			if !strings.Contains(got, p) {
				t.Errorf("%s does not watch %s (watches:\n%s)", name, p, got)
			}
		}
	}
}

func TestStatusIsDerivedFromTheVerifiedVersionRecord(t *testing.T) {
	c := Capability{Name: "claude", Installed: true, Version: VerifiedVersions("claude")[0]}
	if deriveStatus(&c); c.Status != Verified {
		t.Fatal(c)
	}
	c = Capability{Name: "claude", Installed: true, Version: "9.9.9", Reason: "x"}
	if deriveStatus(&c); c.Status != Unverified || !strings.Contains(c.Reason, "installed version 9.9.9") {
		t.Fatal(c)
	}
	c = Capability{Name: "claude", Installed: true}
	if deriveStatus(&c); c.Status != Unverified {
		t.Fatal("an unknown version is never verified")
	}
	c = Capability{Name: "claude", Status: Missing}
	if deriveStatus(&c); c.Status != Missing {
		t.Fatal(c)
	}
}

func TestAdaptersPrepareWriteOnlyInsideTheRoot(t *testing.T) {
	for _, name := range []string{"claude", "codex", "copilot", "opencode"} {
		a, _ := ByName(name)
		e, err := NewEnv(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		e.ModelURL = "http://127.0.0.1:9"
		l, err := a.Prepare(e, "hello")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		launches := l.Argv[0] == name
		if name == "opencode" { // it starts its own server on a reserved port, which the sandbox must allow
			launches = l.Argv[0] == "sh" && strings.Contains(l.Argv[2], "opencode run --server") && len(l.LoopbackPorts) == 1
		}
		if !launches || !e.Inside(l.Dir) {
			t.Errorf("%s: %v dir=%s ports=%v", name, l.Argv, l.Dir, l.LoopbackPorts)
		}
		for k, v := range l.Env {
			if strings.Contains(strings.ToUpper(k), "KEY") && v != "fake-key-not-real" && !strings.HasPrefix(k, "XDG") {
				t.Errorf("%s: %s carries a non-dummy credential value", name, k)
			}
		}
		if !strings.Contains(strings.Join(l.Argv, " "), "hello") {
			t.Errorf("%s: prompt missing from argv", name)
		}
	}
	// codex keeps top-level keys before tables when a hook installer already wrote config.toml
	e, _ := NewEnv(t.TempDir())
	e.ModelURL = "http://127.0.0.1:9"
	os.WriteFile(filepath.Join(e.CodexHome, "config.toml"), []byte("[features]\nhooks = true\n"), 0o644)
	(Codex{}).Prepare(e, "p")
	b, _ := os.ReadFile(filepath.Join(e.CodexHome, "config.toml"))
	s := string(b)
	if strings.Index(s, "model_provider") > strings.Index(s, "[features]") || !strings.Contains(s, "[model_providers.mock]") {
		t.Fatalf("top-level keys must precede tables:\n%s", s)
	}
}

func TestUsageParsers(t *testing.T) {
	if u := parseClaudeUsage([]byte("noise\n" + `{"type":"result","usage":{"input_tokens":203,"output_tokens":14},"total_cost_usd":0.000546}` + "\n")); !u.Found || u.In != 203 || u.CostUSD == nil || *u.CostUSD != 0.000546 {
		t.Fatalf("%+v", u)
	}
	if u := parseCodexUsage([]byte(`{"type":"turn.completed","usage":{"input_tokens":203,"output_tokens":14}}`)); !u.Found || u.In != 203 {
		t.Fatalf("%+v", u)
	}
	oc := `{"type":"step_finish","part":{"cost":0,"tokens":{"input":102,"output":7}}}` + "\n" + `{"type":"step_finish","part":{"cost":0,"tokens":{"input":103,"output":7}}}`
	if u := parseOpenCodeUsage([]byte(oc)); !u.Found || u.In != 205 || u.Out != 14 {
		t.Fatalf("%+v", u)
	}
	if u := parseClaudeUsage([]byte("nothing")); u.Found {
		t.Fatal("no result line must be Found=false")
	}
}

// Final events measured on 2026-12-06 (Grok 1.0.104, AGY 1.5.25 stream-json).
func TestGrokAndAgyUsageParsers(t *testing.T) {
	g := parseGrokUsage([]byte("{\"type\":\"assistant\"}\n{\"type\":\"result\",\"subtype\":\"success\",\"usage\":{\"inputTokens\":207,\"outputTokens\":14,\"cacheReadTokens\":0}}\n"))
	a := parseAgyUsage([]byte("{\"event\":\"step_update\"}\n{\"event\":\"result\",\"result\":{\"status\":\"SUCCESS\",\"usage\":{\"input_tokens\":203,\"output_tokens\":14,\"total_tokens\":217}}}\n"))
	if !g.Found || g.In != 207 || g.Out != 14 || !a.Found || a.In != 203 || a.Out != 14 {
		t.Fatalf("%+v %+v", g, a)
	}
}
