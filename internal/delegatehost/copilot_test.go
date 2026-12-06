package delegatehost

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func newCP(t *testing.T) (*CopilotAdapter, string) {
	t.Helper()
	dir := t.TempDir()
	return &CopilotAdapter{Home: filepath.Join(dir, "copilot"), StateDir: filepath.Join(dir, "state"), SkipCLIDiscov: true}, dir
}

func TestCopilotApplyWritesManagedAgentsWithModelAndTools(t *testing.T) {
	a, _ := newCP(t)
	cfg := a.DefaultConfig()
	cfg.SubagentModel = "claude-haiku-5.5"
	rep, err := a.Apply(cfg, false)
	if err != nil || !rep.Changed || !rep.RestartRequired {
		t.Fatalf("apply: %+v %v", rep, err)
	}
	b, err := os.ReadFile(filepath.Join(a.agentsDir(), "ctx-scout.agent.md"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{"name: ctx-scout", "model: claude-haiku-5.5", ManagedMarker, `description: "`, `tools: ["execute", "read", "search"]`} {
		if !strings.Contains(s, want) {
			t.Fatalf("ctx-scout lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "effort") {
		t.Fatalf("Copilot has no effort field:\n%s", s)
	}
	// a read-only role must not be given the edit tool; the builder (no tools list) gets all tools
	researcher, _ := os.ReadFile(filepath.Join(a.agentsDir(), "ctx-researcher.agent.md"))
	if strings.Contains(string(researcher), "edit") || !strings.Contains(string(researcher), `"web"`) {
		t.Fatalf("researcher tools:\n%s", researcher)
	}
	builder, _ := os.ReadFile(filepath.Join(a.agentsDir(), "ctx-builder.agent.md"))
	if strings.Contains(string(builder), "tools:") {
		t.Fatalf("a role with no tools list must inherit all tools:\n%s", builder)
	}
}

func TestCopilotNoModelMeansInheritAndForceModelOverrides(t *testing.T) {
	a, _ := newCP(t)
	if _, err := a.Apply(a.DefaultConfig(), false); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(a.agentsDir(), "ctx-builder.agent.md"))
	if strings.Contains(string(b), "model:") {
		t.Fatalf("nothing is hard-coded: with no chosen model the line is absent and Copilot inherits:\n%s", b)
	}
	cfg := a.DefaultConfig()
	cfg.SubagentModel, cfg.ForceModel = "my-byok-model", true
	cfg.Roles["ctx-builder"] = RoleConfig{Enabled: true, Model: "other", Description: "d", Prompt: "p"}
	if _, err := a.Apply(cfg, false); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(filepath.Join(a.agentsDir(), "ctx-builder.agent.md"))
	if !strings.Contains(string(b), "model: my-byok-model") {
		t.Fatalf("force must override the role's own model:\n%s", b)
	}
}

func TestCopilotApplyIsIdempotentRefusesUserFilesAndRemoveKeepsThem(t *testing.T) {
	a, _ := newCP(t)
	cfg := a.DefaultConfig()
	if _, err := a.Apply(cfg, false); err != nil {
		t.Fatal(err)
	}
	rep, err := a.Apply(cfg, false)
	if err != nil || rep.Changed {
		t.Fatalf("second apply must be a no-op: %+v %v", rep, err)
	}
	user := filepath.Join(a.agentsDir(), "mine.agent.md")
	os.WriteFile(user, []byte("---\nname: mine\ndescription: x\n---\nhi\n"), 0o644)
	// a user-authored file at one of OUR names is refused, not overwritten
	b, _ := os.ReadFile(filepath.Join(a.agentsDir(), "ctx-scout.agent.md"))
	os.WriteFile(filepath.Join(a.agentsDir(), "ctx-scout.agent.md"), []byte("---\nname: ctx-scout\ndescription: mine\n---\nmine\n"), 0o644)
	if _, err := a.Apply(cfg, false); err == nil || !strings.Contains(err.Error(), "refusing to overwrite") {
		t.Fatalf("want a refusal, got %v", err)
	}
	os.WriteFile(filepath.Join(a.agentsDir(), "ctx-scout.agent.md"), b, 0o644)
	if _, err := a.Remove(false); err != nil {
		t.Fatal(err)
	}
	ents, _ := os.ReadDir(a.agentsDir())
	if len(ents) != 1 || ents[0].Name() != "mine.agent.md" {
		t.Fatalf("remove must take only our files: %v", ents)
	}
}

func TestCopilotDisabledRoleIsRemovedAndDryRunWritesNothing(t *testing.T) {
	a, _ := newCP(t)
	cfg := a.DefaultConfig()
	rep, err := a.Apply(cfg, true)
	if err != nil || !rep.Changed {
		t.Fatalf("dry run: %+v %v", rep, err)
	}
	if _, err := os.Stat(a.agentsDir()); err == nil {
		t.Fatal("a dry run must write nothing")
	}
	if _, err := a.Apply(cfg, false); err != nil {
		t.Fatal(err)
	}
	rc := cfg.Roles["ctx-researcher"]
	rc.Enabled = false
	cfg.Roles["ctx-researcher"] = rc
	if _, err := a.Apply(cfg, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.agentPath("ctx-researcher")); err == nil {
		t.Fatal("a disabled managed role must be removed")
	}
}

func TestCopilotStatusAndDetect(t *testing.T) {
	a, _ := newCP(t)
	if info, _ := a.Detect(); info.AgentsDir != a.agentsDir() {
		t.Fatalf("detect: %+v", info)
	}
	cfg := a.DefaultConfig()
	cfg.SubagentModel = "m1"
	a.Apply(cfg, false)
	os.WriteFile(filepath.Join(a.agentsDir(), "mine.agent.md"), []byte("---\nname: mine\n---\n"), 0o644)
	os.WriteFile(a.settingsPath(), []byte(`{"model":"lead-model"}`), 0o644)
	st, err := a.Status()
	if err != nil || len(st.ManagedAgents) != 4 || !reflect.DeepEqual(st.UserAgents, []string{"mine"}) || st.SubagentModel != "m1" || st.MainModel != "lead-model" {
		t.Fatalf("status: %+v %v", st, err)
	}
}

// The real `copilot help config` text (1.0.117) around its model list; ~ stands for a backtick.
var copilotHelpConfig = strings.ReplaceAll(`  ~experimental~: whether to enable experimental features; defaults to ~false~.

  ~model~: AI model to use for Copilot CLI, including custom and local models; can be changed with /model command or --model flag option. Refer to ~copilot help providers~.
    - "claude-sonnet-5.5"
    - "claude-fable-5.2"
    - "claude-haiku-5.5"

  ~mouse~: whether to enable mouse support.
    - "not-a-model"
`, "~", "`")

func TestCopilotModelListIsReadFromHelpNotHardCoded(t *testing.T) {
	got := modelIDsFromHelp(copilotHelpConfig)
	want := []string{"claude-sonnet-5.5", "claude-fable-5.2", "claude-haiku-5.5"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	a, _ := newCP(t)
	os.MkdirAll(a.agentsDir(), 0o755)
	os.WriteFile(a.agentPath("x"), []byte("---\nname: x\nmodel: from-agent\n---\n"), 0o644)
	opts, err := a.DiscoverModels()
	if err != nil || len(opts) != 1 || opts[0].ID != "from-agent" || opts[0].Source != "agents" {
		t.Fatalf("discover without a CLI: %+v %v", opts, err)
	}
}

// A real session.shutdown line (shape captured from Copilot CLI 1.0.117, shortened):
// modelMetrics is the whole session, agentMetrics splits main from sub-agents.
const copilotShutdown = `{"type":"session.shutdown","data":{"modelMetrics":{"m-big":{"requests":{"count":3},"usage":{"inputTokens":300,"outputTokens":30,"cacheReadTokens":5,"cacheWriteTokens":2}}},"agentMetrics":{"main":{"modelMetrics":{"m-big":{"requests":{"count":2},"usage":{"inputTokens":200,"outputTokens":20,"cacheReadTokens":5,"cacheWriteTokens":2}}}},"ctx-scout":{"modelMetrics":{"m-small":{"requests":{"count":1},"usage":{"inputTokens":100,"outputTokens":10,"cacheReadTokens":0,"cacheWriteTokens":0}}}}}}}`

func TestCopilotAuditSumsSessionShutdownMetricsPerAgent(t *testing.T) {
	a, _ := newCP(t)
	sess := filepath.Join(a.sessionsDir(), "s1")
	os.MkdirAll(sess, 0o755)
	body := `{"type":"session.start","data":{}}` + "\n" + copilotShutdown + "\n"
	os.WriteFile(filepath.Join(sess, "events.jsonl"), []byte(body), 0o644)
	// a session with no shutdown (still running or killed) and a non-session file are skipped
	os.MkdirAll(filepath.Join(a.sessionsDir(), "s2"), 0o755)
	os.WriteFile(filepath.Join(a.sessionsDir(), "s2", "events.jsonl"), []byte(`{"type":"session.start","data":{}}`+"\n"), 0o644)
	os.WriteFile(filepath.Join(a.sessionsDir(), "stray.txt"), []byte("x"), 0o644)
	rep, err := a.Audit(7)
	if err != nil {
		t.Fatal(err)
	}
	main, sub := rep.MainModels["m-big"], rep.SubagentModels["m-small"]
	if main == nil || main.Turns != 2 || main.InputTokens != 200 || main.OutputTokens != 20 || main.CacheRead != 5 || main.CacheWrite != 2 {
		t.Fatalf("main usage: %+v", main)
	}
	if sub == nil || sub.Turns != 1 || sub.InputTokens != 100 {
		t.Fatalf("sub-agent usage: %+v", sub)
	}
	if rep.MainFiles != 1 || rep.SubagentFiles != 1 || rep.AgentCallsTotal != 1 || rep.AgentCallsByType["ctx-scout"] != 1 || rep.AgentCallsByModel["m-small"] != 1 {
		t.Fatalf("report: %+v", rep)
	}
}

func TestCopilotAuditWithNoSessionsIsEmptyNotAnError(t *testing.T) {
	a, _ := newCP(t)
	rep, err := a.Audit(7)
	if err != nil || len(rep.MainModels) != 0 || rep.MainFiles != 0 {
		t.Fatalf("%+v %v", rep, err)
	}
}

func TestCopilotIsRegistered(t *testing.T) {
	if !IsKnownHost("copilot") {
		t.Fatal("copilot must be a known host")
	}
	reg, err := DefaultRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if h, err := reg.Get("copilot"); err != nil || h.Name() != "copilot" || !h.Capabilities().AuditLogs {
		t.Fatalf("registry: %v %v", h, err)
	}
}
