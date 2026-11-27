package skills

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// noEmptyHooks fails on an empty event list or a matcher group left with no
// hooks after uninstall.
func noEmptyHooks(t *testing.T, p string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]any{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("%s no longer parses: %v", p, err)
	}
	hooks, _ := m["hooks"].(map[string]any)
	for ev, v := range hooks {
		groups, _ := v.([]any)
		if len(groups) == 0 {
			t.Errorf("%s: empty %s entry left:\n%s", p, ev, b)
		}
		for _, g := range groups {
			gm, _ := g.(map[string]any)
			if inner, ok := gm["hooks"].([]any); ok && len(inner) == 0 {
				t.Errorf("%s: empty %s group left:\n%s", p, ev, b)
			}
		}
	}
	if strings.Contains(string(b), "ctx-optimize") {
		t.Errorf("%s: our hook survived uninstall:\n%s", p, b)
	}
	return m
}

func TestUninstallCompressLeavesNoEmptyPostToolUse(t *testing.T) {
	home, xdg := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	claude := filepath.Join(home, ".claude", "settings.json")
	devin := filepath.Join(xdg, "devin", "config.json")
	for _, p := range []string{claude, devin} {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(`{"theme_mode":"dark"}`), 0o600)
	}
	if _, _, err := InstallClaudePostTool(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := InstallDevinPostTool(); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveHooks(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{claude, devin} {
		m := noEmptyHooks(t, p)
		if h, _ := m["hooks"].(map[string]any); h != nil {
			if _, ok := h["PostToolUse"]; ok {
				t.Errorf("%s: PostToolUse key must be removed when only ours was there", p)
			}
		}
		if m["theme_mode"] != "dark" {
			t.Errorf("%s: unrelated setting lost", p)
		}
	}
}

// Our hook alone in a group beside a user's group: our group goes, theirs stays.
func TestUninstallCompressDropsOurGroupKeepsTheirs(t *testing.T) {
	home, xdg := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	claude := filepath.Join(home, ".claude", "settings.json")
	devin := filepath.Join(xdg, "devin", "config.json")
	for p, matcher := range map[string]string{claude: "Bash", devin: "exec"} {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(`{"hooks":{"PostToolUse":[{"matcher":"`+matcher+`","hooks":[{"type":"command","command":"mine"}]}]}}`), 0o600)
	}
	InstallClaudePostTool()
	InstallDevinPostTool()
	if _, err := RemoveHooks(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{claude, devin} {
		m := noEmptyHooks(t, p)
		groups := m["hooks"].(map[string]any)["PostToolUse"].([]any)
		if len(groups) != 1 || !strings.Contains(mustJSON(t, groups), "mine") {
			t.Fatalf("%s: want only the user's group, got %s", p, mustJSON(t, groups))
		}
	}
}
