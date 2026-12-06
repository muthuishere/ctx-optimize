package delegatehost

import (
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestClaudeAdapter(t *testing.T) *ClaudeAdapter {
	t.Helper()
	tmp := t.TempDir()
	a := &ClaudeAdapter{
		ClaudeDir: filepath.Join(tmp, ".claude"),
		StateDir:  filepath.Join(tmp, "ctxoptimize"),
	}
	if err := os.MkdirAll(filepath.Join(a.ClaudeDir, "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	return a
}

func shaFile(t *testing.T, p string) [32]byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	return sha256.Sum256(b)
}

func TestIdempotentOnOn(t *testing.T) {
	a := newTestClaudeAdapter(t)
	seed := `{"model":"opus","effortLevel":"high","env":{"EXISTING":"keep"}}` + "\n"
	if err := os.WriteFile(a.settingsPath(), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := a.DefaultConfig()
	dry, err := a.Apply(cfg, true)
	if err != nil || !dry.Changed || !dry.RestartRequired {
		t.Fatalf("unexpected dry-run: err=%v rep=%+v", err, dry)
	}
	afterDry, _ := os.ReadFile(a.settingsPath())
	if string(afterDry) != seed {
		t.Fatalf("dry-run mutated settings.json")
	}

	r1, err := a.Apply(cfg, false)
	if err != nil || !r1.Changed || !r1.RestartRequired {
		t.Fatalf("first apply: err=%v rep=%+v", err, r1)
	}
	hSettings := shaFile(t, a.settingsPath())
	hScout := shaFile(t, filepath.Join(a.agentsDir(), "ctx-scout.md"))

	r2, err := a.Apply(cfg, false)
	if err != nil || r2.Changed || r2.RestartRequired || len(r2.Actions) != 0 {
		t.Fatalf("second apply not idempotent: err=%v rep=%+v", err, r2)
	}
	if shaFile(t, a.settingsPath()) != hSettings || shaFile(t, filepath.Join(a.agentsDir(), "ctx-scout.md")) != hScout {
		t.Fatalf("file hashes drifted on second apply")
	}
}

func TestCleanUninstallRestoresPriorStateAndAdvisor(t *testing.T) {
	a := newTestClaudeAdapter(t)
	seed := map[string]any{
		"model":        "opus",
		"advisorModel": "fable",
		"env": map[string]any{
			"CLAUDE_CODE_SUBAGENT_MODEL": "haiku",
			"USER_CUSTOM_VAR":            "1",
		},
		"hooks": map[string]any{
			"SessionStart": []any{
				map[string]any{
					"matcher": "*",
					"hooks":   []any{map[string]any{"type": "command", "command": "echo user-hook"}},
				},
			},
		},
	}
	b, _ := marshalCanonicalJSON(seed)
	if err := os.WriteFile(a.settingsPath(), b, 0o644); err != nil {
		t.Fatal(err)
	}
	userAgentPath := filepath.Join(a.agentsDir(), "deemwar-artifact.md")
	userAgentContent := "---\nname: deemwar-artifact\n---\nUser custom agent.\n"
	if err := os.WriteFile(userAgentPath, []byte(userAgentContent), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := a.DefaultConfig()
	cfg.FixInvertedAdvisor = true
	if _, err := a.Apply(cfg, false); err != nil {
		t.Fatalf("apply: %v", err)
	}

	st, _ := a.Status()
	if st.AdvisorModel != "" {
		t.Fatalf("expected inverted advisorModel removed, got %q", st.AdvisorModel)
	}

	rem1, err := a.Remove(false)
	if err != nil || !rem1.Changed || !rem1.RestartRequired {
		t.Fatalf("remove: err=%v rep=%+v", err, rem1)
	}

	after, _, err := readSettingsMap(a.settingsPath())
	if err != nil {
		t.Fatal(err)
	}
	if after["advisorModel"] != "fable" {
		t.Fatalf("expected advisorModel=fable restored, got %v", after["advisorModel"])
	}
	envMap := after["env"].(map[string]any)
	if envMap["CLAUDE_CODE_SUBAGENT_MODEL"] != "haiku" {
		t.Fatalf("expected restored CLAUDE_CODE_SUBAGENT_MODEL=haiku, got %v", envMap["CLAUDE_CODE_SUBAGENT_MODEL"])
	}
	if _, exists := envMap["CLAUDE_CODE_SUBAGENT_EFFORT"]; exists {
		t.Fatalf("expected CLAUDE_CODE_SUBAGENT_EFFORT deleted")
	}
	if !hasHook(after, ClaudeHookEvent, "echo user-hook") || hasHook(after, ClaudeHookEvent, ClaudeRoutingHookCmd) {
		t.Fatalf("hook cleanup wrong")
	}
	gotUser, err := os.ReadFile(userAgentPath)
	if err != nil || string(gotUser) != userAgentContent {
		t.Fatalf("user agent disturbed")
	}

	rem2, err := a.Remove(false)
	if err != nil || rem2.Changed {
		t.Fatalf("second remove not idempotent: err=%v rep=%+v", err, rem2)
	}
}

func TestNegativeRefusesOverwriteUserAuthoredAgent(t *testing.T) {
	a := newTestClaudeAdapter(t)
	p := filepath.Join(a.agentsDir(), "ctx-scout.md")
	if err := os.WriteFile(p, []byte("---\nname: ctx-scout\n---\nHand-written.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := a.Apply(a.DefaultConfig(), false)
	if err == nil || !strings.Contains(err.Error(), "refusing to overwrite") {
		t.Fatalf("expected refusal, got: %v", err)
	}
}

func TestNegativeRefusesMalformedSettingsJSON(t *testing.T) {
	a := newTestClaudeAdapter(t)
	bad := "{ broken"
	if err := os.WriteFile(a.settingsPath(), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := a.Apply(a.DefaultConfig(), false)
	if err == nil || !strings.Contains(err.Error(), "malformed JSON") {
		t.Fatalf("expected malformed JSON error, got: %v", err)
	}
}

func TestSavedConfigPersistenceAndRestartFlag(t *testing.T) {
	a := newTestClaudeAdapter(t)
	cfg := a.DefaultConfig()
	cfg.SubagentModel = "claude-sonnet-6"
	if err := SaveHostConfig(a.StateDir, "claude", cfg); err != nil {
		t.Fatal(err)
	}
	loaded, ok, err := LoadSavedHostConfig(a.StateDir, "claude")
	if err != nil || !ok || loaded.SubagentModel != "claude-sonnet-6" {
		t.Fatalf("saved config round-trip failed: ok=%v err=%v cfg=%+v", ok, err, loaded)
	}

	r1, err := a.Apply(loaded, false)
	if err != nil || !r1.RestartRequired {
		t.Fatalf("initial apply should require restart: %+v", r1)
	}
	// Agent-only edit must NOT require restart (hot-reloaded)
	sc := loaded.Roles["ctx-scout"]
	sc.Effort = "medium"
	loaded.Roles["ctx-scout"] = sc
	r2, err := a.Apply(loaded, false)
	if err != nil || !r2.Changed || r2.RestartRequired {
		t.Fatalf("agent-only edit should not require restart: %+v", r2)
	}
}

func TestDynamicModelDiscovery(t *testing.T) {
	a := newTestClaudeAdapter(t)
	seed := map[string]any{
		"model":        "opus",
		"advisorModel": "fable",
		"modelSettings": map[string]any{
			"claude-opus-6-0": map[string]any{"effortLevel": "high"},
		},
	}
	b, _ := json.Marshal(seed)
	if err := os.WriteFile(a.settingsPath(), b, 0o644); err != nil {
		t.Fatal(err)
	}
	models, err := a.DiscoverModels()
	if err != nil {
		t.Fatal(err)
	}
	ok := false
	for _, m := range models {
		if m.ID == "opus" && m.ResolvesTo == "claude-opus-6-0" {
			ok = true
		}
	}
	if !ok {
		t.Fatalf("expected dynamic opus -> claude-opus-6-0, got %+v", models)
	}
}
