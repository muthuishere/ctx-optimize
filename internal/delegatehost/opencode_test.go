package delegatehost

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newOC(t *testing.T) (*OpenCodeAdapter, string) {
	t.Helper()
	dir := t.TempDir()
	return &OpenCodeAdapter{ConfigDir: filepath.Join(dir, "oc"), StateDir: filepath.Join(dir, "state"), SkipCLIDiscov: true}, dir
}

func TestOpenCodeApplyWritesManagedAgentsWithProviderQualifiedModels(t *testing.T) {
	a, _ := newOC(t)
	cfg := a.DefaultConfig()
	cfg.SubagentModel = "acme/small-fast"
	rep, err := a.Apply(cfg, false)
	if err != nil || !rep.Changed || !rep.RestartRequired {
		t.Fatalf("apply: %+v %v", rep, err)
	}
	b, err := os.ReadFile(filepath.Join(a.agentsDir(), "ctx-scout.md"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{"mode: subagent", "model: acme/small-fast", ManagedMarker, "action: edit", "effect: deny", "description: \""} {
		if !strings.Contains(s, want) {
			t.Fatalf("ctx-scout lacks %q:\n%s", want, s)
		}
	}
	builder, _ := os.ReadFile(filepath.Join(a.agentsDir(), "ctx-builder.md"))
	if strings.Contains(string(builder), "effect: deny") || !strings.Contains(string(builder), "mode: subagent") {
		t.Fatalf("a non-read-only role must not deny edits:\n%s", builder)
	}
	if strings.Contains(s, "effort") || strings.Contains(s, "tools:") {
		t.Fatalf("OpenCode has neither effort nor a tools line:\n%s", s)
	}
}

// A read-only role must not be able to write through the shell either: deny for a role that
// never runs commands, ask for the scout and verifier, which do.
func TestOpenCodeReadOnlyRolesGateTheShell(t *testing.T) {
	a, _ := newOC(t)
	if _, err := a.Apply(a.DefaultConfig(), false); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"ctx-scout": "ask", "ctx-verifier": "ask", "ctx-researcher": "deny", "ctx-builder": ""}
	for role, effect := range want {
		b, _ := os.ReadFile(filepath.Join(a.agentsDir(), role+".md"))
		s := string(b)
		got := ""
		if i := strings.Index(s, "action: shell\n"); i >= 0 {
			rest := s[i:]
			got = strings.TrimSpace(strings.SplitN(strings.SplitN(rest, "effect: ", 2)[1], "\n", 2)[0])
		}
		if got != effect {
			t.Fatalf("%s: shell effect %q, want %q\n%s", role, got, effect, s)
		}
	}
}

func TestOpenCodeNoModelMeansInherit(t *testing.T) {
	a, _ := newOC(t)
	if _, err := a.Apply(a.DefaultConfig(), false); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(a.agentsDir(), "ctx-builder.md"))
	if strings.Contains(string(b), "model:") {
		t.Fatalf("no model chosen: the agent must inherit the lead's:\n%s", b)
	}
	cfg := a.DefaultConfig()
	cfg.SubagentModel = "acme/default"
	r := cfg.Roles["ctx-builder"]
	r.Model = "acme/builder"
	cfg.Roles["ctx-builder"] = r
	if _, err := a.Apply(cfg, false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(a.agentsDir(), "ctx-builder.md")); !strings.Contains(string(b), "model: acme/builder") {
		t.Fatalf("a role's own model wins over the default:\n%s", b)
	}
	cfg.ForceModel = true
	if _, err := a.Apply(cfg, false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(a.agentsDir(), "ctx-builder.md")); !strings.Contains(string(b), "model: acme/default") {
		t.Fatalf("force overrides every role:\n%s", b)
	}
}

func TestOpenCodeIsIdempotentDryRunTouchesNothingAndRemoveRestores(t *testing.T) {
	a, _ := newOC(t)
	user := filepath.Join(a.agentsDir(), "advisor.md")
	os.MkdirAll(a.agentsDir(), 0o755)
	os.WriteFile(user, []byte("---\nmode: subagent\nmodel: acme/big\n---\nmine\n"), 0o644)
	cfg := a.DefaultConfig()
	if rep, _ := a.Apply(cfg, true); !rep.Changed || !rep.DryRun {
		t.Fatalf("dry run must plan changes: %+v", rep)
	}
	if _, err := os.Stat(filepath.Join(a.agentsDir(), "ctx-scout.md")); err == nil {
		t.Fatal("dry run wrote a file")
	}
	if _, err := a.Apply(cfg, false); err != nil {
		t.Fatal(err)
	}
	if rep, err := a.Apply(cfg, false); err != nil || rep.Changed {
		t.Fatalf("second apply must be a no-op: %+v %v", rep, err)
	}
	st, _ := a.Status()
	if len(st.ManagedAgents) != 4 || len(st.UserAgents) != 1 || st.UserAgents[0] != "advisor" || !st.Installed {
		t.Fatalf("status: %+v", st)
	}
	rep, err := a.Remove(false)
	if err != nil || !rep.Changed {
		t.Fatalf("remove: %+v %v", rep, err)
	}
	if ents, _ := os.ReadDir(a.agentsDir()); len(ents) != 1 || ents[0].Name() != "advisor.md" {
		t.Fatalf("only the user's agent may remain: %v", ents)
	}
	if rep, _ := a.Remove(false); rep.Changed {
		t.Fatal("second remove must be a no-op")
	}
}

func TestOpenCodeRefusesToOverwriteAUserAgent(t *testing.T) {
	a, _ := newOC(t)
	os.MkdirAll(a.agentsDir(), 0o755)
	p := filepath.Join(a.agentsDir(), "ctx-scout.md")
	os.WriteFile(p, []byte("my own scout\n"), 0o644)
	if _, err := a.Apply(a.DefaultConfig(), false); err == nil || !strings.Contains(err.Error(), "refusing to overwrite") {
		t.Fatalf("must refuse: %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "my own scout\n" {
		t.Fatal("user file touched")
	}
}

func TestOpenCodeDiscoverModelsReadsConfigAndAgentsAndHardCodesNothing(t *testing.T) {
	a, _ := newOC(t)
	os.MkdirAll(a.agentsDir(), 0o755)
	os.WriteFile(a.settingsPath(), []byte(`{"model":"p1/lead","small_model":"p1/tiny","agent":{"x":{"model":"p2/x"}}}`), 0o644)
	os.WriteFile(filepath.Join(a.agentsDir(), "advisor.md"), []byte("---\nmodel: p3/senior\nmode: subagent\n---\n"), 0o644)
	ms, err := a.DiscoverModels()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range ms {
		ids = append(ids, m.ID)
	}
	if strings.Join(ids, ",") != "p1/lead,p1/tiny,p2/x,p3/senior" {
		t.Fatalf("got %v", ids)
	}
	empty, _ := newOC(t)
	if ms, _ := empty.DiscoverModels(); len(ms) != 0 {
		t.Fatalf("nothing configured: nothing invented, got %v", ms)
	}
}

func TestOpenCodeRegisteredAndAuditHonest(t *testing.T) {
	if !IsKnownHost("opencode") {
		t.Fatal("opencode must be a known host")
	}
	reg, err := DefaultRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Get("opencode"); err != nil {
		t.Fatal(err)
	}
	a, _ := newOC(t)
	rep, err := a.Audit(7)
	if err != nil || rep.Host != "opencode" || rep.Days != 7 || rep.AgentCallsTotal != 0 || rep.MainModels == nil {
		t.Fatalf("audit: %+v %v", rep, err)
	}
	if st, _ := a.Status(); !strings.Contains(st.Extra["audit"], "unavailable") {
		t.Fatalf("status must say audit is unavailable: %+v", st.Extra)
	}
}
