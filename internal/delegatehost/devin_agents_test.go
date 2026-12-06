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
	// clearing the model returns the roles to Devin's default subagent model
	cfg = d.DefaultConfig()
	if _, err := d.Apply(cfg, false); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(d.agentPath("ctx-scout"))
	if strings.Contains(string(b), "model:") {
		t.Fatalf("model line should be gone:\n%s", b)
	}
	st, _ := d.Status()
	if st.SubagentModel != "" {
		t.Fatalf("status shows a model although none is written: %q", st.SubagentModel)
	}
}

func TestDevinAdapterRefusesUserAuthoredAgentAndForceOverwrites(t *testing.T) {
	d := newTestDevinAdapter(t)
	os.MkdirAll(d.agentsDir(), 0o755)
	mine := d.agentPath("ctx-scout")
	os.WriteFile(mine, []byte("---\nname: ctx-scout\n---\nmy own scout\n"), 0o644)
	_, err := d.Apply(d.DefaultConfig(), false)
	if err == nil || !strings.Contains(err.Error(), "refusing to overwrite user-authored agent") {
		t.Fatalf("want a refusal, got %v", err)
	}
	if b, _ := os.ReadFile(mine); !strings.Contains(string(b), "my own scout") {
		t.Fatalf("the user's file was changed")
	}
	cfg := d.DefaultConfig()
	cfg.ForceOverwrite = true
	if _, err := d.Apply(cfg, false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(mine); !strings.Contains(string(b), ManagedMarker) {
		t.Fatalf("force overwrite did not take")
	}
}

func TestDevinAdapterDisabledRoleAndDryRun(t *testing.T) {
	d := newTestDevinAdapter(t)
	cfg := d.DefaultConfig()
	if rep, err := d.Apply(cfg, true); err != nil || !rep.Changed || !rep.DryRun {
		t.Fatalf("dry run: err=%v rep=%+v", err, rep)
	}
	if _, err := os.Stat(d.agentsDir()); !os.IsNotExist(err) {
		t.Fatalf("a dry run wrote the agents dir")
	}
	if _, err := d.Apply(cfg, false); err != nil {
		t.Fatal(err)
	}
	r := cfg.Roles["ctx-verifier"]
	r.Enabled = false
	cfg.Roles["ctx-verifier"] = r
	rep, err := d.Apply(cfg, false)
	if err != nil || !rep.Changed || !rep.RestartRequired {
		t.Fatalf("disable: err=%v rep=%+v", err, rep)
	}
	if _, err := os.Stat(d.agentPath("ctx-verifier")); !os.IsNotExist(err) {
		t.Fatalf("a disabled managed role must be removed")
	}
	if _, err := os.Stat(d.agentPath("ctx-scout")); err != nil {
		t.Fatalf("the enabled roles must stay: %v", err)
	}
}

func TestDevinAdapterOffWithNothingInstalledChangesNothing(t *testing.T) {
	d := newTestDevinAdapter(t)
	rep, err := d.Remove(false)
	if err != nil || rep.Changed {
		t.Fatalf("off on a clean machine: err=%v rep=%+v", err, rep)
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
