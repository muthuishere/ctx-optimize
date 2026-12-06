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

	// Dry-run must report changes but touch nothing on disk
	dry, err := a.Apply(cfg, true)
	if err != nil {
		t.Fatalf("dry-run apply: %v", err)
	}
	if !dry.Changed || len(dry.Actions) == 0 {
		t.Fatalf("expected dry-run changed=true, got %+v", dry)
	}
	afterDry, _ := os.ReadFile(a.settingsPath())
	if string(afterDry) != seed {
		t.Fatalf("dry-run mutated settings.json!")
	}

	// First real apply
	r1, err := a.Apply(cfg, false)
	if err != nil {
		t.Fatalf("first apply: %v", err)
	}
	if !r1.Changed {
		t.Fatalf("expected first apply changed=true")
	}
	hSettings := shaFile(t, a.settingsPath())
	hScout := shaFile(t, filepath.Join(a.agentsDir(), "ctx-scout.md"))

	// Second apply MUST be a strict no-op
	r2, err := a.Apply(cfg, false)
	if err != nil {
		t.Fatalf("second apply: %v", err)
	}
	if r2.Changed || len(r2.Actions) != 0 {
		t.Fatalf("second apply was NOT idempotent: %+v", r2)
	}
	if shaFile(t, a.settingsPath()) != hSettings {
		t.Fatalf("settings.json hash changed on second apply")
	}
	if shaFile(t, filepath.Join(a.agentsDir(), "ctx-scout.md")) != hScout {
		t.Fatalf("ctx-scout.md hash changed on second apply")
	}
}

func TestCleanUninstallRestoresPriorStateAndPreservesUserFiles(t *testing.T) {
	a := newTestClaudeAdapter(t)

	// Pre-existing user settings with existing SUBAGENT_MODEL, custom hook, and user agent
	seed := map[string]any{
		"model": "opus",
		"env": map[string]any{
			"CLAUDE_CODE_SUBAGENT_MODEL": "haiku",
			"USER_CUSTOM_VAR":            "1",
		},
		"hooks": map[string]any{
			"SessionStart": []any{
				map[string]any{
					"matcher": "*",
					"hooks": []any{
						map[string]any{"type": "command", "command": "echo user-hook"},
					},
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

	// Install
	if _, err := a.Apply(a.DefaultConfig(), false); err != nil {
		t.Fatalf("apply: %v", err)
	}

	// Verify installed state
	st, err := a.Status()
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.SubagentModel != "sonnet" || st.SubagentEffort != "medium" || !st.HookInstalled {
		t.Fatalf("unexpected installed status: %+v", st)
	}
	if len(st.ManagedAgents) != 4 || len(st.UserAgents) != 1 || st.UserAgents[0] != "deemwar-artifact" {
		t.Fatalf("unexpected agent split: managed=%v user=%v", st.ManagedAgents, st.UserAgents)
	}

	// Uninstall
	rem1, err := a.Remove(false)
	if err != nil {
		t.Fatalf("remove: %v", err)
	}
	if !rem1.Changed {
		t.Fatalf("expected remove changed=true")
	}

	// Verify pre-existing SUBAGENT_MODEL="haiku" was RESTORED and newly added SUBAGENT_EFFORT was DELETED
	after, _, err := readSettingsMap(a.settingsPath())
	if err != nil {
		t.Fatal(err)
	}
	envMap := after["env"].(map[string]any)
	if envMap["CLAUDE_CODE_SUBAGENT_MODEL"] != "haiku" {
		t.Fatalf("expected restored CLAUDE_CODE_SUBAGENT_MODEL=haiku, got %v", envMap["CLAUDE_CODE_SUBAGENT_MODEL"])
	}
	if _, exists := envMap["CLAUDE_CODE_SUBAGENT_EFFORT"]; exists {
		t.Fatalf("expected CLAUDE_CODE_SUBAGENT_EFFORT to be deleted")
	}
	if envMap["USER_CUSTOM_VAR"] != "1" {
		t.Fatalf("lost USER_CUSTOM_VAR")
	}
	if !hasHook(after, ClaudeHookEvent, "echo user-hook") {
		t.Fatalf("user SessionStart hook was removed!")
	}
	if hasHook(after, ClaudeHookEvent, ClaudeRoutingHookCmd) {
		t.Fatalf("ctx-optimize routing hook was not removed!")
	}

	// Verify user agent untouched and all managed agents deleted
	gotUser, err := os.ReadFile(userAgentPath)
	if err != nil || string(gotUser) != userAgentContent {
		t.Fatalf("user agent modified or deleted: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(a.agentsDir(), "ctx-scout.md")); !os.IsNotExist(err) {
		t.Fatalf("managed agent ctx-scout.md still exists after remove")
	}

	// Second uninstall must be a strict no-op
	rem2, err := a.Remove(false)
	if err != nil {
		t.Fatalf("second remove: %v", err)
	}
	if rem2.Changed || len(rem2.Actions) != 0 {
		t.Fatalf("second remove was NOT idempotent: %+v", rem2)
	}
}

func TestNegativeRefusesOverwriteUserAuthoredAgent(t *testing.T) {
	a := newTestClaudeAdapter(t)
	// User wrote their own ctx-scout.md WITHOUT ManagedMarker
	p := filepath.Join(a.agentsDir(), "ctx-scout.md")
	if err := os.WriteFile(p, []byte("---\nname: ctx-scout\n---\nMy hand-written scout.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := a.Apply(a.DefaultConfig(), false)
	if err == nil || !strings.Contains(err.Error(), "refusing to overwrite") {
		t.Fatalf("expected refusal error on user-authored agent, got: %v", err)
	}
}

func TestNegativeRefusesMalformedSettingsJSON(t *testing.T) {
	a := newTestClaudeAdapter(t)
	bad := "{ not valid json"
	if err := os.WriteFile(a.settingsPath(), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := a.Apply(a.DefaultConfig(), false)
	if err == nil || !strings.Contains(err.Error(), "malformed JSON") {
		t.Fatalf("expected malformed JSON refusal, got: %v", err)
	}
	got, _ := os.ReadFile(a.settingsPath())
	if string(got) != bad {
		t.Fatalf("malformed settings.json was modified!")
	}
}

func TestConfigurabilityFutureModelsAndToggleRoles(t *testing.T) {
	a := newTestClaudeAdapter(t)
	cfg := a.DefaultConfig()
	// Simulate tomorrow's Claude 6 release with zero code changes
	cfg.SubagentModel = "claude-sonnet-6"
	cfg.ForceModel = true
	rc := cfg.Roles["ctx-builder"]
	rc.Model = "claude-sonnet-6"
	rc.Effort = "high"
	cfg.Roles["ctx-builder"] = rc

	if _, err := a.Apply(cfg, false); err != nil {
		t.Fatalf("apply custom config: %v", err)
	}
	st, _ := a.Status()
	if st.SubagentModel != "claude-sonnet-6" || !st.ForceModel {
		t.Fatalf("custom config not applied: %+v", st)
	}
	builderBytes, _ := os.ReadFile(filepath.Join(a.agentsDir(), "ctx-builder.md"))
	if !strings.Contains(string(builderBytes), "model: claude-sonnet-6") {
		t.Fatalf("ctx-builder.md missing custom model: %s", string(builderBytes))
	}

	// Now flip ForceModel off and disable ctx-researcher -> both must be cleaned up
	cfg.ForceModel = false
	res := cfg.Roles["ctx-researcher"]
	res.Enabled = false
	cfg.Roles["ctx-researcher"] = res
	rep, err := a.Apply(cfg, false)
	if err != nil {
		t.Fatalf("re-apply toggled config: %v", err)
	}
	if !rep.Changed {
		t.Fatalf("expected changed=true on toggle")
	}
	st2, _ := a.Status()
	if st2.ForceModel {
		t.Fatalf("ForceModel was not cleared")
	}
	if _, err := os.Stat(filepath.Join(a.agentsDir(), "ctx-researcher.md")); !os.IsNotExist(err) {
		t.Fatalf("disabled role ctx-researcher.md was not removed")
	}
}

func TestDynamicModelDiscoveryAndInvertedAdvisorWarning(t *testing.T) {
	a := newTestClaudeAdapter(t)
	seed := map[string]any{
		"model":        "opus",
		"advisorModel": "fable",
		"modelSettings": map[string]any{
			"claude-opus-6-0":   map[string]any{"effortLevel": "high"},
			"claude-sonnet-6-0": map[string]any{"effortLevel": "medium"},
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
	foundOpusAlias := false
	for _, m := range models {
		if m.ID == "opus" && m.ResolvesTo == "claude-opus-6-0" {
			foundOpusAlias = true
		}
	}
	if !foundOpusAlias {
		t.Fatalf("expected opus alias to dynamically resolve to claude-opus-6-0, got %+v", models)
	}

	st, err := a.Status()
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Warnings) < 2 {
		t.Fatalf("expected inverted advisor + unset subagent model warnings, got %v", st.Warnings)
	}
}

func TestAuditJSONL(t *testing.T) {
	a := newTestClaudeAdapter(t)
	proj := filepath.Join(a.projectsDir(), "demo")
	sub := filepath.Join(proj, "sess1", "subagents")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	mainLine := `{"message":{"model":"claude-opus-5-5","usage":{"input_tokens":10,"output_tokens":100,"cache_read_input_tokens":500},"content":[{"type":"tool_use","name":"Agent","input":{"subagent_type":"general-purpose"}},{"type":"tool_use","name":"Agent","input":{"subagent_type":"ctx-scout","model":"haiku"}}]}}` + "\n"
	subLine := `{"message":{"model":"claude-opus-5-5","usage":{"input_tokens":5,"output_tokens":250,"cache_read_input_tokens":1000},"content":[]}}` + "\n"
	if err := os.WriteFile(filepath.Join(proj, "sess1.jsonl"), []byte(mainLine), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "agent-1.jsonl"), []byte(subLine), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := a.Audit(7)
	if err != nil {
		t.Fatal(err)
	}
	if rep.MainFiles != 1 || rep.SubagentFiles != 1 {
		t.Fatalf("unexpected file counts: %+v", rep)
	}
	if rep.AgentCallsTotal != 2 || rep.AgentCallsByModel["(omitted/inherit)"] != 1 || rep.AgentCallsByModel["haiku"] != 1 {
		t.Fatalf("unexpected agent call breakdown: %+v", rep.AgentCallsByModel)
	}
	if rep.SubagentModels["claude-opus-5-5"].OutputTokens != 250 {
		t.Fatalf("unexpected subagent tokens: %+v", rep.SubagentModels)
	}
}

func TestRestartRequiredFlag(t *testing.T) {
	a := newTestClaudeAdapter(t)
	cfg := a.DefaultConfig()

	// 1. Initial apply modifies settings.json -> RestartRequired MUST be true
	r1, err := a.Apply(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	if !r1.RestartRequired || r1.RestartReason == "" {
		t.Fatalf("expected RestartRequired=true on initial settings change, got %+v", r1)
	}

	// 2. Idempotent re-apply -> RestartRequired MUST be false
	r2, err := a.Apply(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	if r2.RestartRequired {
		t.Fatalf("expected RestartRequired=false on no-op, got %+v", r2)
	}

	// 3. Agent-only change (tweaking ctx-scout effort) -> hot-reloads, RestartRequired MUST be false
	sc := cfg.Roles["ctx-scout"]
	sc.Effort = "medium"
	cfg.Roles["ctx-scout"] = sc
	r3, err := a.Apply(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	if !r3.Changed || r3.RestartRequired {
		t.Fatalf("expected Changed=true and RestartRequired=false for agent-only edit, got %+v", r3)
	}
}
