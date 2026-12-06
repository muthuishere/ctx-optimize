package delegatehost

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ADR 2026-12-06-devin-routing-shunt, decision A: managed worker files for Devin.

func newTestDevinAdapter(t *testing.T) *DevinAdapter {
	t.Helper()
	tmp := t.TempDir()
	d := &DevinAdapter{DevinConfigDir: filepath.Join(tmp, "devin"), StateDir: filepath.Join(tmp, "ctxoptimize"), SkipCLIDiscov: true}
	if err := os.MkdirAll(d.DevinConfigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDevinAdapterWritesFourManagedWorkersAndOffRemovesOnlyThose(t *testing.T) {
	d := newTestDevinAdapter(t)
	user := filepath.Join(d.agentsDir(), "my-own.md")
	os.MkdirAll(d.agentsDir(), 0o755)
	if err := os.WriteFile(user, []byte("---\nname: my-own\n---\nmine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := d.DefaultConfig()
	r1, err := d.Apply(cfg, false)
	if err != nil || !r1.Changed || !r1.RestartRequired || !strings.Contains(r1.RestartReason, "new Devin session") {
		t.Fatalf("first apply: err=%v rep=%+v", err, r1)
	}
	for _, n := range []string{"ctx-scout", "ctx-builder", "ctx-researcher", "ctx-verifier"} {
		b, err := os.ReadFile(d.agentPath(n))
		if err != nil || !strings.Contains(string(b), ManagedMarker) || !strings.Contains(string(b), "name: "+n+"\n") {
			t.Fatalf("%s not written as a managed agent: %v\n%s", n, err, b)
		}
		if strings.Contains(string(b), "model:") {
			t.Fatalf("%s carries a model although none was chosen (Devin's default subagent model must apply):\n%s", n, b)
		}
	}
	// idempotent
	if r2, err := d.Apply(cfg, false); err != nil || r2.Changed || r2.RestartRequired {
		t.Fatalf("second apply not idempotent: err=%v rep=%+v", err, r2)
	}
	st, err := d.Status()
	if err != nil || len(st.ManagedAgents) != 4 || len(st.UserAgents) != 1 || st.UserAgents[0] != "my-own" {
		t.Fatalf("status: err=%v managed=%v user=%v", err, st.ManagedAgents, st.UserAgents)
	}
	rem, err := d.Remove(false)
	if err != nil || !rem.Changed || !rem.RestartRequired {
		t.Fatalf("remove: err=%v rep=%+v", err, rem)
	}
	for _, n := range []string{"ctx-scout", "ctx-builder", "ctx-researcher", "ctx-verifier"} {
		if _, err := os.Stat(d.agentPath(n)); !os.IsNotExist(err) {
			t.Fatalf("%s survived off", n)
		}
	}
	if b, err := os.ReadFile(user); err != nil || !strings.Contains(string(b), "mine") {
		t.Fatalf("the user's own agent was touched: %v", err)
	}
	if _, err := os.Stat(d.ledgerPath()); !os.IsNotExist(err) {
		t.Fatalf("ledger survived off")
	}
}

func TestDevinAdapterScoutIsReadOnlyAndBuilderHasAllTools(t *testing.T) {
	d := newTestDevinAdapter(t)
	if _, err := d.Apply(d.DefaultConfig(), false); err != nil {
		t.Fatal(err)
	}
	scout, _ := os.ReadFile(d.agentPath("ctx-scout"))
	for _, want := range []string{"allowed-tools:\n  - exec\n  - read\n  - glob\n  - grep\n"} {
		if !strings.Contains(string(scout), want) {
			t.Fatalf("ctx-scout allowed-tools wrong:\n%s", scout)
		}
	}
	for _, bad := range []string{"edit", "write", "webfetch"} {
		if strings.Contains(string(scout), "  - "+bad+"\n") {
			t.Fatalf("a read-only scout got %s", bad)
		}
	}
	builder, _ := os.ReadFile(d.agentPath("ctx-builder"))
	if strings.Contains(string(builder), "allowed-tools") {
		t.Fatalf("ctx-builder must have no tool list (Devin reads that as all tools):\n%s", builder)
	}
	res, _ := os.ReadFile(d.agentPath("ctx-researcher"))
	if !strings.Contains(string(res), "allowed-tools:\n  - webfetch\n  - read\n") {
		t.Fatalf("ctx-researcher tools wrong (WebSearch folds into webfetch, nothing guessed):\n%s", res)
	}
	if got := devinTools(RoleConfig{Tools: []string{"NoSuchTool"}, ReadOnly: true}); strings.Join(got, ",") != "read,grep,glob" {
		t.Fatalf("an unmappable read-only list must fall back to read,grep,glob, got %v", got)
	}
}

func TestDevinAdapterModelOnlyWhenChosenAndNeverHardCoded(t *testing.T) {
	d := newTestDevinAdapter(t)
	cfg := d.DefaultConfig()
	cfg.SubagentModel = "some-model-the-user-picked"
	if _, err := d.Apply(cfg, false); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(d.agentPath("ctx-scout"))
	if !strings.Contains(string(b), "model: some-model-the-user-picked\n") {
		t.Fatalf("chosen model not written:\n%s", b)
	}
	// per-role choice wins unless force
	cfg.Roles["ctx-scout"] = func() RoleConfig { r := cfg.Roles["ctx-scout"]; r.Model = "role-model"; return r }()
	if _, err := d.Apply(cfg, false); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(d.agentPath("ctx-scout"))
	if !strings.Contains(string(b), "model: role-model\n") {
		t.Fatalf("role model lost:\n%s", b)
	}
	cfg.ForceModel = true
	if _, err := d.Apply(cfg, false); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(d.agentPath("ctx-scout"))
	if !strings.Contains(string(b), "model: some-model-the-user-picked\n") {
		t.Fatalf("force-model did not override the role:\n%s", b)
	}
	// a later plain "on" keeps the model ctx-optimize set earlier (it is ours, in the ledger)
	cfg = d.DefaultConfig()
	if _, err := d.Apply(cfg, false); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(d.agentPath("ctx-scout"))
	if !strings.Contains(string(b), "model: some-model-the-user-picked\n") {
		t.Fatalf("the managed model should stay:\n%s", b)
	}
}

func TestDevinAdapterPicksTheCheapestRecommendedModelDiscoveredNotHardCoded(t *testing.T) {
	d := newTestDevinAdapter(t)
	d.modelsFn = func() ([]ModelOption, error) {
		return []ModelOption{
			{ID: "zz-paid-balanced-medium", Kind: "exact", Tier: "balanced", Recommended: true},
			{ID: "aa-free", Kind: "exact", Tier: "free", Recommended: true},
			{ID: "bb-free-low", Kind: "exact", Tier: "free", Recommended: true},
			{ID: "cc-budget-low", Kind: "exact", Tier: "budget", Recommended: true},
			{ID: "dd-not-recommended-low", Kind: "exact", Tier: "free"},
			{ID: "ee-alias", Kind: "alias", Tier: "free", Recommended: true},
		}, nil
	}
	cfg := d.DefaultConfig()
	rep, err := d.Apply(cfg, false)
	if err != nil || !rep.Changed {
		t.Fatalf("apply: %v %+v", err, rep)
	}
	for _, n := range []string{"ctx-scout", "ctx-builder", "ctx-researcher", "ctx-verifier"} {
		b, _ := os.ReadFile(d.agentPath(n))
		if !strings.Contains(string(b), "model: bb-free-low\n") {
			t.Fatalf("%s: want the free -low model discovered for this account, got:\n%s", n, b)
		}
	}
	if rep2, err := d.Apply(cfg, false); err != nil || rep2.Changed {
		t.Fatalf("not idempotent with an auto model: %v %+v", err, rep2)
	}
	// the user's explicit choice always beats the auto pick
	cfg.SubagentModel = "mine"
	if _, err := d.Apply(cfg, false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(d.agentPath("ctx-scout")); !strings.Contains(string(b), "model: mine\n") {
		t.Fatalf("explicit model lost:\n%s", b)
	}
}

func TestDevinAdapterWritesNoModelWhenTheUsersConfigPinsSubagentModel(t *testing.T) {
	// Verified live: with agent.subagent_model set, a model-less custom subagent runs on it.
	d := newTestDevinAdapter(t)
	d.modelsFn = func() ([]ModelOption, error) {
		t.Fatal("the model list must not even be consulted when the user pinned subagent_model")
		return nil, nil
	}
	os.WriteFile(d.configPath(), []byte(`{"agent":{"subagent_model":"their-pick"},"version":1}`+"\n"), 0o600)
	rep, err := d.Apply(d.DefaultConfig(), false)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(d.agentPath("ctx-scout"))
	if strings.Contains(string(b), "model:") {
		t.Fatalf("a model line would override the user's subagent_model:\n%s", b)
	}
	for _, a := range rep.Actions {
		if a.Op == "noop" {
			t.Fatalf("no warning expected: %+v", a)
		}
	}
}

func TestDevinAdapterWarnsWhenNoModelCanBeChosen(t *testing.T) {
	d := newTestDevinAdapter(t)
	d.modelsFn = func() ([]ModelOption, error) { return []ModelOption{{ID: "x", Kind: "exact", Tier: "frontier"}}, nil }
	rep, err := d.Apply(d.DefaultConfig(), false)
	if err != nil {
		t.Fatal(err)
	}
	warned := false
	for _, a := range rep.Actions {
		if a.Op == "noop" && strings.Contains(a.Summary, "no recommended Devin model") {
			warned = true
		}
	}
	if !warned {
		t.Fatalf("want a visible warning, got %+v", rep.Actions)
	}
	if b, _ := os.ReadFile(d.agentPath("ctx-scout")); strings.Contains(string(b), "model:") {
		t.Fatalf("a model was invented:\n%s", b)
	}
}

func readAgentCfg(t *testing.T, d *DevinAdapter) map[string]any {
	t.Helper()
	m, _, err := readSettingsMap(d.configPath())
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func subModel(m map[string]any) (string, bool) {
	ag, _ := m["agent"].(map[string]any)
	v, ok := ag["subagent_model"].(string)
	return v, ok
}

func TestDevinAdapterSetsSubagentModelAndOffRestoresThePreviousValue(t *testing.T) {
	d := newTestDevinAdapter(t)
	os.WriteFile(d.configPath(), []byte(`{"agent":{"model":"lead"},"version":1}`+"\n"), 0o600)
	cfg := d.DefaultConfig()
	cfg.SubagentModel = "worker-x"
	rep, err := d.Apply(cfg, false)
	if err != nil || !rep.Changed {
		t.Fatal(err, rep)
	}
	if v, ok := subModel(readAgentCfg(t, d)); !ok || v != "worker-x" {
		t.Fatalf("agent.subagent_model not set: %v", readAgentCfg(t, d))
	}
	if !strings.Contains(strings.Join(summaries(rep), "\n"), "experimental") {
		t.Fatalf("the report must label Devin custom subagents experimental: %v", summaries(rep))
	}
	if r2, _ := d.Apply(cfg, false); r2.Changed {
		t.Fatalf("not idempotent: %+v", r2)
	}
	if _, err := d.Remove(false); err != nil {
		t.Fatal(err)
	}
	m := readAgentCfg(t, d)
	if _, ok := subModel(m); ok {
		t.Fatalf("subagent_model should be gone (it did not exist before): %v", m)
	}
	if ag, _ := m["agent"].(map[string]any); ag["model"] != "lead" {
		t.Fatalf("the user's own agent.model was disturbed: %v", m)
	}
	// a pre-existing user value is restored, not deleted
	os.WriteFile(d.configPath(), []byte(`{"agent":{"subagent_model":"theirs"},"version":1}`+"\n"), 0o600)
	if _, err := d.Apply(cfg, false); err != nil { // explicit --subagent-model: overwrites, remembers
		t.Fatal(err)
	}
	if v, _ := subModel(readAgentCfg(t, d)); v != "worker-x" {
		t.Fatalf("explicit choice not written: %q", v)
	}
	if _, err := d.Remove(false); err != nil {
		t.Fatal(err)
	}
	if v, _ := subModel(readAgentCfg(t, d)); v != "theirs" {
		t.Fatalf("previous value not restored: %q", v)
	}
	// a value the user changed after us is left alone
	os.WriteFile(d.configPath(), []byte(`{"agent":{"subagent_model":"theirs"}}`+"\n"), 0o600)
	d.Apply(cfg, false)
	cur := readAgentCfg(t, d)
	cur["agent"].(map[string]any)["subagent_model"] = "changed-later"
	b, _ := marshalCanonicalJSON(cur)
	os.WriteFile(d.configPath(), b, 0o600)
	rem, _ := d.Remove(false)
	if v, _ := subModel(readAgentCfg(t, d)); v != "changed-later" {
		t.Fatalf("a later user edit was clobbered: %q", v)
	}
	if !strings.Contains(strings.Join(summaries(rem), "\n"), "left as is") {
		t.Fatalf("no explanation: %v", summaries(rem))
	}
}

func TestDevinAdapterLeavesTheUsersOwnSubagentModelAlone(t *testing.T) {
	d := newTestDevinAdapter(t)
	d.modelsFn = func() ([]ModelOption, error) {
		return []ModelOption{{ID: "free-low", Kind: "exact", Tier: "free", Recommended: true}}, nil
	}
	os.WriteFile(d.configPath(), []byte(`{"agent":{"subagent_model":"theirs"}}`+"\n"), 0o600)
	if _, err := d.Apply(d.DefaultConfig(), false); err != nil {
		t.Fatal(err)
	}
	if v, _ := subModel(readAgentCfg(t, d)); v != "theirs" {
		t.Fatalf("overwrote the user's subagent_model: %q", v)
	}
	if b, _ := os.ReadFile(d.agentPath("ctx-scout")); strings.Contains(string(b), "model:") {
		t.Fatalf("no model line may override the user's value:\n%s", b)
	}
	d.Remove(false)
	if v, _ := subModel(readAgentCfg(t, d)); v != "theirs" {
		t.Fatalf("off changed the user's value: %q", v)
	}
}

func TestDevinAdapterAutoPickIsWrittenAsSubagentModelToo(t *testing.T) {
	d := newTestDevinAdapter(t)
	d.modelsFn = func() ([]ModelOption, error) {
		return []ModelOption{{ID: "free-low", Kind: "exact", Tier: "free", Recommended: true}}, nil
	}
	if _, err := d.Apply(d.DefaultConfig(), false); err != nil {
		t.Fatal(err)
	}
	if v, _ := subModel(readAgentCfg(t, d)); v != "free-low" {
		t.Fatalf("auto pick not set as subagent_model: %q", v)
	}
	d.Remove(false)
	if _, ok := subModel(readAgentCfg(t, d)); ok {
		t.Fatal("off left subagent_model behind")
	}
}

func TestDevinAdapterSubagentsDisabledChangesNothing(t *testing.T) {
	d := newTestDevinAdapter(t)
	orig := []byte(`{"subagents_enabled":false,"version":1}` + "\n")
	os.WriteFile(d.configPath(), orig, 0o600)
	cfg := d.DefaultConfig()
	cfg.SubagentModel = "w"
	rep, err := d.Apply(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(d.configPath()); string(got) != string(orig) {
		t.Fatalf("config changed although subagents are off (the routing pointer names workers that will not exist): %s", got)
	}
	if _, err := os.Stat(d.agentsDir()); !os.IsNotExist(err) {
		t.Fatal("agent files written although subagents are off")
	}
	if _, ok := subModel(readAgentCfg(t, d)); ok {
		t.Fatal("subagent_model set although subagents are off")
	}
	if !strings.Contains(strings.Join(summaries(rep), "\n"), "subagents_enabled is false") {
		t.Fatalf("no report: %v", summaries(rep))
	}
	st, _ := d.Status()
	if !strings.Contains(strings.Join(st.Warnings, "\n"), "subagents_enabled is false") {
		t.Fatalf("status silent: %v", st.Warnings)
	}
}

func TestDevinAdapterVerifiesWithDoctor(t *testing.T) {
	d := newTestDevinAdapter(t)
	d.doctorFn = func() (string, string, bool) {
		return "pass", "4 loaded: ctx-builder, ctx-researcher, ctx-scout, ctx-verifier", true
	}
	rep, err := d.Apply(d.DefaultConfig(), false)
	if err != nil || !strings.Contains(strings.Join(summaries(rep), "\n"), "verified with devin doctor") {
		t.Fatalf("%v %v", err, summaries(rep))
	}
	d2 := newTestDevinAdapter(t)
	d2.doctorFn = func() (string, string, bool) { return "pass", "none configured", true }
	rep, _ = d2.Apply(d2.DefaultConfig(), false)
	if !strings.Contains(strings.Join(summaries(rep), "\n"), "does not list these profiles") {
		t.Fatalf("a doctor that lists nothing must warn: %v", summaries(rep))
	}
	d3 := newTestDevinAdapter(t)
	d3.doctorFn = func() (string, string, bool) { return "fail", "frontmatter parse error in ctx-scout.md", true }
	rep, _ = d3.Apply(d3.DefaultConfig(), false)
	if !strings.Contains(strings.Join(summaries(rep), "\n"), "reports the custom subagent profiles as \"fail\"") {
		t.Fatalf("a failing doctor must warn: %v", summaries(rep))
	}
}

func summaries(r ChangeReport) []string {
	var out []string
	for _, a := range r.Actions {
		out = append(out, a.Summary)
	}
	return out
}
