package skills

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const userSettings = `{
  "model": "opus",
  "env": {"A": "1"},
  "hooks": {
    "PostToolUse": [{"matcher": "Edit", "hooks": [{"type": "command", "command": "echo mine"}]}],
    "Stop": [{"hooks": [{"type": "command", "command": "echo bye"}]}]
  }
}`

func settingsPath(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	p := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func readSettings(t *testing.T, p string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]any{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("settings.json is no longer valid JSON: %v", err)
	}
	return m
}

func count(t *testing.T, p, event, needle string) int {
	t.Helper()
	b, _ := json.Marshal(readSettings(t, p)["hooks"].(map[string]any)[event])
	return strings.Count(string(b), needle)
}

func TestLifecycleInstallMergesAndIsIdempotent(t *testing.T) {
	p := settingsPath(t)
	os.WriteFile(p, []byte(userSettings), 0o644)
	for i := 0; i < 3; i++ { // repeated installs must not duplicate
		if _, _, err := InstallClaudePostTool(); err != nil {
			t.Fatal(err)
		}
		if _, _, err := InstallClaudeSessionStart(); err != nil {
			t.Fatal(err)
		}
	}
	s := readSettings(t, p)
	if s["model"] != "opus" || s["env"].(map[string]any)["A"] != "1" {
		t.Fatal("unrelated settings must survive")
	}
	if count(t, p, "PostToolUse", "echo mine") != 1 || count(t, p, "Stop", "echo bye") != 1 {
		t.Fatal("the user's own hooks must survive")
	}
	if n := count(t, p, "PostToolUse", PostToolCommand); n != 1 {
		t.Fatalf("post-tool hook present %d times, want 1", n)
	}
	if n := count(t, p, "SessionStart", SessionStartCommand); n != 1 {
		t.Fatalf("session-start hook present %d times, want 1", n)
	}
	// The compression hook is scoped to Bash, so it can never touch another tool.
	if !strings.Contains(mustJSON(t, readSettings(t, p)["hooks"].(map[string]any)["PostToolUse"]), `"matcher":"Bash"`) {
		t.Fatal("the compression hook must be scoped to the Bash tool")
	}
	// Second call reports no change.
	if _, changed, _ := InstallClaudePostTool(); changed {
		t.Fatal("an already-installed hook is not a change")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLifecycleUninstallRemovesOnlyOurs(t *testing.T) {
	p := settingsPath(t)
	os.WriteFile(p, []byte(userSettings), 0o644)
	InstallClaudeHook() // the existing prompt hook
	InstallClaudePostTool()
	InstallClaudeSessionStart()
	if _, err := RemoveHooks(); err != nil {
		t.Fatal(err)
	}
	s := readSettings(t, p)
	h := s["hooks"].(map[string]any)
	if _, ok := h["SessionStart"]; ok {
		t.Error("our SessionStart entry should be gone (and the empty event removed)")
	}
	if count(t, p, "PostToolUse", "echo mine") != 1 || count(t, p, "PostToolUse", "ctx-optimize") != 0 {
		t.Error("PostToolUse must keep the user's hook and lose ours")
	}
	if _, ok := h["UserPromptSubmit"]; ok && strings.Contains(mustJSON(t, h["UserPromptSubmit"]), "ctx-optimize") {
		t.Error("the prompt hook must be removed too")
	}
	if s["model"] != "opus" || count(t, p, "Stop", "echo bye") != 1 {
		t.Error("unrelated configuration must be untouched")
	}
}

func TestLifecycleInstallRefusesUnparseableSettings(t *testing.T) {
	p := settingsPath(t)
	os.WriteFile(p, []byte("{ not json"), 0o644)
	if _, _, err := InstallClaudePostTool(); err == nil {
		t.Fatal("must refuse to touch a settings file it cannot parse")
	}
	if b, _ := os.ReadFile(p); string(b) != "{ not json" {
		t.Fatal("an unparseable settings file must be left byte-for-byte")
	}
}

func TestLifecycleInstallCreatesSettingsWhenAbsent(t *testing.T) {
	p := settingsPath(t)
	if _, changed, err := InstallClaudePostTool(); err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if count(t, p, "PostToolUse", PostToolCommand) != 1 {
		t.Fatal("hook missing")
	}
}

// A user's hook that shares a matcher group with ours must survive uninstall.
func TestUninstallKeepsUserHooksInTheSameGroup(t *testing.T) {
	p := settingsPath(t)
	shared := `{"hooks": {
	  "PostToolUse": [{"matcher": "Bash", "hooks": [
	     {"type": "command", "command": "my-lint.sh"},
	     {"type": "command", "command": "ctx-optimize hook post-tool", "timeout": 30}]}],
	  "SessionStart": [{"hooks": [
	     {"type": "command", "command": "echo hi"},
	     {"type": "command", "command": "ctx-optimize hook session-start"}]}],
	  "UserPromptSubmit": [{"hooks": [
	     {"type": "command", "command": "my-prompt.sh"},
	     {"type": "command", "command": "ctx-optimize hook-context"}]}]
	}}`
	os.WriteFile(p, []byte(shared), 0o644)
	if _, err := RemoveHooks(); err != nil {
		t.Fatal(err)
	}
	if count(t, p, "PostToolUse", "my-lint.sh") != 1 || count(t, p, "SessionStart", "echo hi") != 1 || count(t, p, "UserPromptSubmit", "my-prompt.sh") != 1 {
		b, _ := os.ReadFile(p)
		t.Fatalf("a user hook sharing a group with ours was deleted:\n%s", b)
	}
	b, _ := os.ReadFile(p)
	if strings.Contains(string(b), "ctx-optimize") {
		t.Fatalf("our hooks must be gone:\n%s", b)
	}
	if strings.Contains(string(b), `"matcher": "Bash"`) == false {
		t.Fatal("the shared group (and its matcher) must be kept")
	}
}

func TestSettingsModeIsPreserved(t *testing.T) {
	p := settingsPath(t)
	os.WriteFile(p, []byte(`{"a":1}`), 0o600)
	os.Chmod(p, 0o600)
	if _, _, err := InstallClaudePostTool(); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(p); info.Mode().Perm() != 0o600 {
		t.Fatalf("install changed settings.json mode to %v", info.Mode().Perm())
	}
	if _, err := RemoveHooks(); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(p); info.Mode().Perm() != 0o600 {
		t.Fatalf("uninstall changed settings.json mode to %v", info.Mode().Perm())
	}
}

func TestSettingsStringsAreNotHTMLEscaped(t *testing.T) {
	p := settingsPath(t)
	os.WriteFile(p, []byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"a && b < in > out"}]}]}}`), 0o644)
	InstallClaudePostTool()
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), "a && b < in > out") || strings.Contains(string(b), esc("0026")) || strings.Contains(string(b), esc("003c")) {
		t.Fatalf("user strings were HTML-escaped:\n%s", b)
	}
	RemoveHooks()
	b, _ = os.ReadFile(p)
	if !strings.Contains(string(b), "a && b < in > out") {
		t.Fatalf("uninstall HTML-escaped user strings:\n%s", b)
	}
}

// esc builds a JSON \\uXXXX escape without writing the sequence in source.
func esc(hex string) string { return "\\" + "u" + hex }
