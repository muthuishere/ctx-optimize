package delegatehost

import (
	"os"
	"path/filepath"
	"testing"
)

func TestClaudeAWSBedrockProviderEnvAndCustomModels(t *testing.T) {
	a := newTestClaudeAdapter(t)
	cfg := a.DefaultConfig()
	bedrockSonnet := "us.anthropic.claude-sonnet-4-6-v1:0"
	bedrockHaiku := "arn:aws:bedrock:us-east-1:123456789012:inference-profile/us.anthropic.claude-haiku-4-5-v1:0"
	cfg.ProviderEnv = map[string]string{
		"CLAUDE_CODE_USE_BEDROCK":        "1",
		"ANTHROPIC_DEFAULT_SONNET_MODEL": bedrockSonnet,
		"ANTHROPIC_DEFAULT_HAIKU_MODEL":  bedrockHaiku,
	}
	cfg.CustomModels = []ModelOption{
		{ID: bedrockSonnet, Kind: "exact", Source: "aws-bedrock"},
		{ID: bedrockHaiku, Kind: "exact", Source: "aws-bedrock"},
	}

	if err := SaveHostConfig(a.StateDir, "claude", cfg); err != nil {
		t.Fatal(err)
	}
	r1, err := a.Apply(cfg, false)
	if err != nil || !r1.Changed || !r1.RestartRequired {
		t.Fatalf("bedrock apply failed: err=%v rep=%+v", err, r1)
	}

	// DiscoverModels must surface both Bedrock IDs (from env + custom_models)
	models, err := a.DiscoverModels()
	if err != nil {
		t.Fatal(err)
	}
	foundSonnet, foundHaiku := false, false
	for _, m := range models {
		if m.ID == bedrockSonnet {
			foundSonnet = true
		}
		if m.ID == bedrockHaiku {
			foundHaiku = true
		}
	}
	if !foundSonnet || !foundHaiku {
		t.Fatalf("Bedrock models not discovered: sonnet=%v haiku=%v models=%+v", foundSonnet, foundHaiku, models)
	}

	// Clean uninstall must remove all Bedrock env vars cleanly
	if _, err := a.Remove(false); err != nil {
		t.Fatal(err)
	}
	after, _, _ := readSettingsMap(a.settingsPath())
	if env, ok := after["env"].(map[string]any); ok {
		if _, exists := env["CLAUDE_CODE_USE_BEDROCK"]; exists {
			t.Fatalf("CLAUDE_CODE_USE_BEDROCK leaked after Remove")
		}
	}
}

func TestDevinAdapterIdempotentOnAndCleanOff(t *testing.T) {
	tmp := t.TempDir()
	d := &DevinAdapter{
		DevinConfigDir: filepath.Join(tmp, "devin"),
		StateDir:       filepath.Join(tmp, "ctxoptimize"),
		SkipCLIDiscov:  true,
	}
	if err := os.MkdirAll(d.DevinConfigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	seed := `{"agent":{"model":"swe-2-1-medium","preferred_family_models":{"gpt-6-sol":"gpt-6-sol-low"}},"version":1}` + "\n"
	if err := os.WriteFile(d.configPath(), []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := d.DefaultConfig()
	cfg.PreferredFamilyModels = map[string]string{
		"gpt-6-sol":   "gpt-6-1-sol-medium",
		"gpt-6-terra": "gpt-6-1-terra-medium",
	}

	r1, err := d.Apply(cfg, false)
	if err != nil || !r1.Changed || !r1.RestartRequired {
		t.Fatalf("devin first apply: err=%v rep=%+v", err, r1)
	}
	// Second apply must be strictly idempotent
	r2, err := d.Apply(cfg, false)
	if err != nil || r2.Changed || r2.RestartRequired {
		t.Fatalf("devin second apply not idempotent: err=%v rep=%+v", err, r2)
	}

	st, err := d.Status()
	if err != nil || !st.HookInstalled || st.Extra["family:gpt-6-terra"] != "gpt-6-1-terra-medium" {
		t.Fatalf("unexpected devin status: err=%v st=%+v", err, st)
	}

	// Clean uninstall restores gpt-6-sol=gpt-6-sol-low, deletes gpt-6-terra, removes --host devin hook
	rem, err := d.Remove(false)
	if err != nil || !rem.Changed {
		t.Fatalf("devin remove: err=%v rep=%+v", err, rem)
	}
	after, _, _ := readSettingsMap(d.configPath())
	ag := after["agent"].(map[string]any)
	pfm := ag["preferred_family_models"].(map[string]any)
	if pfm["gpt-6-sol"] != "gpt-6-sol-low" {
		t.Fatalf("gpt-6-sol not restored: %v", pfm["gpt-6-sol"])
	}
	if _, exists := pfm["gpt-6-terra"]; exists {
		t.Fatalf("gpt-6-terra not deleted on remove")
	}
	if hasHook(after, ClaudeHookEvent, DevinRoutingHookCmd) {
		t.Fatalf("devin routing hook still present after remove")
	}
}
