package host

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The trace hooks are ADDED beside hooks a setup installed (never replacing them) and live
// only inside the isolated root.
func TestInstallTraceHooksMergesInsideTheRoot(t *testing.T) {
	e, err := NewEnv(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(e.ClaudeDir, "settings.json")
	existing := `{"model":"x","hooks":{"PostToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"ctx-optimize hook"}]}]}}`
	if err := os.WriteFile(settings, []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := func(ev string) string { return "/rec " + ev }
	evs, err := Claude{}.InstallTraceHooks(e, cmd)
	if err != nil || len(evs) == 0 {
		t.Fatal(err)
	}
	var doc struct {
		Model string                      `json:"model"`
		Hooks map[string][]map[string]any `json:"hooks"`
	}
	b, _ := os.ReadFile(settings)
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Model != "x" || len(doc.Hooks["PostToolUse"]) != 2 || doc.Hooks["PostToolUse"][1]["matcher"] != "*" || len(doc.Hooks["SessionStart"]) != 1 {
		t.Fatalf("%s", b)
	}
	for _, a := range []TraceHooker{Codex{}, Grok{}, Copilot{}} {
		if _, err := a.InstallTraceHooks(e, cmd); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{filepath.Join(e.CodexHome, "hooks.json"), filepath.Join(e.Home, ".grok", "hooks", "ctxe2e-trace.json"), filepath.Join(e.CopilotHome, "hooks", "ctxe2e-trace.json")} {
		if !e.Inside(p) {
			t.Fatalf("%s is outside the root", p)
		}
		if _, err := os.Stat(p); err != nil {
			t.Fatal(err)
		}
	}
	b, _ = os.ReadFile(filepath.Join(e.CopilotHome, "hooks", "ctxe2e-trace.json"))
	var cp struct {
		Version int                         `json:"version"`
		Hooks   map[string][]map[string]any `json:"hooks"`
	}
	if json.Unmarshal(b, &cp) != nil || cp.Version != 1 || cp.Hooks["preToolUse"][0]["bash"] != "/rec preToolUse" {
		t.Fatalf("%s", b)
	}
}
