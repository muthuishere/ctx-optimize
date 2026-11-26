package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func skillAt(home, dir string) bool {
	_, err := os.Stat(filepath.Join(home, dir, "skills", "ctx-optimize", "SKILL.md"))
	return err == nil
}

func firstRunWith(t *testing.T, clients ...string) string {
	t.Helper()
	home, _ := firstRunHome(t)
	onlyClients(t, clients...)
	t.Setenv(assumeTTYEnv, "1")
	if _, se, code := runRaw(t, "status"); code != 0 {
		t.Fatalf("exit %d: %s", code, se)
	}
	return home
}

// ADR 42: one skill copy per client. Devin reads .claude AND .agents and lists
// a skill present in both twice, so Devin alone gets .claude only.
func TestFirstRunWritesOneCopyPerClient(t *testing.T) {
	cases := []struct {
		name           string
		clients        []string
		claude, agents bool
	}{
		{"claude", []string{"claude"}, true, false},
		{"devin only", []string{"devin"}, true, false},
		{"copilot only", []string{"copilot"}, true, false},
		{"codex only", []string{"codex"}, false, true},
		{"claude and codex", []string{"claude", "codex"}, true, true},
		{"devin and codex", []string{"devin", "codex"}, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := firstRunWith(t, c.clients...)
			if got := skillAt(home, ".claude"); got != c.claude {
				t.Errorf(".claude skill = %v, want %v", got, c.claude)
			}
			if got := skillAt(home, ".agents"); got != c.agents {
				t.Errorf(".agents skill = %v, want %v", got, c.agents)
			}
		})
	}
}

func TestFirstRunWithNoClientWritesNothingAndLeavesNoStamp(t *testing.T) {
	home := firstRunWith(t) // empty PATH, no ~/.claude
	if got := snapshot(t, home); got != "" {
		t.Fatalf("no client detected, but $HOME changed:\n%s", got)
	}
}

// An explicit machine-global `skills` setting beats detection.
func TestExplicitSkillsSettingBeatsDetection(t *testing.T) {
	home, store := firstRunHome(t)
	onlyClients(t, "codex")
	t.Setenv(assumeTTYEnv, "1")
	if err := os.WriteFile(filepath.Join(store, "config.json"), []byte(`{"skills":"CLAUDE"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	runRaw(t, "status")
	if !skillAt(home, ".claude") || skillAt(home, ".agents") {
		t.Fatalf("skills=CLAUDE must win: claude=%v agents=%v", skillAt(home, ".claude"), skillAt(home, ".agents"))
	}
}

func readSettings(t *testing.T, p string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]any{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("settings not valid JSON: %v\n%s", err, b)
	}
	return m
}

func countCmd(m map[string]any, event, cmd string) int {
	n := 0
	hooks, _ := m["hooks"].(map[string]any)
	b, _ := json.Marshal(hooks[event])
	n = strings.Count(string(b), cmd)
	return n
}

func TestFirstRunRegistersSessionStartOnceAndKeepsUserEntries(t *testing.T) {
	home, _ := firstRunHome(t)
	t.Setenv(assumeTTYEnv, "1")
	p := filepath.Join(home, ".claude", "settings.json")
	os.MkdirAll(filepath.Dir(p), 0o755)
	user := `{"model":"x","hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"my-start.sh"}]}]}}`
	if err := os.WriteFile(p, []byte(user), 0o640); err != nil {
		t.Fatal(err)
	}
	_, se, _ := runRaw(t, "status")
	m := readSettings(t, p)
	if countCmd(m, "SessionStart", "ctx-optimize hook session-start") != 1 {
		t.Fatalf("want exactly one of our SessionStart entries: %v", m["hooks"])
	}
	if countCmd(m, "SessionStart", "my-start.sh") != 1 || m["model"] != "x" {
		t.Fatalf("user entry or setting lost: %v", m)
	}
	if !strings.Contains(se, "SessionStart") || !strings.Contains(se, p) {
		t.Errorf("announcement must name SessionStart and %s:\n%s", p, se)
	}
	stamp, _ := os.ReadFile(filepath.Join(home, ".config", "ctx-optimize", "auto-install.json"))
	if !strings.Contains(string(stamp), p) {
		t.Errorf("stamp must list the settings path: %s", stamp)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o640 {
		t.Errorf("mode changed to %v", st.Mode().Perm())
	}
	// a second explicit install adds nothing
	runCLI(t, 0, "install", "--claude", "--session-check")
	if n := countCmd(readSettings(t, p), "SessionStart", "ctx-optimize hook session-start"); n != 1 {
		t.Errorf("duplicate after install: %d", n)
	}
}

func TestFirstRunLeavesUnparseableSettingsUntouched(t *testing.T) {
	home, _ := firstRunHome(t)
	t.Setenv(assumeTTYEnv, "1")
	p := filepath.Join(home, ".claude", "settings.json")
	os.MkdirAll(filepath.Dir(p), 0o755)
	bad := "{ this is not json // user comment\n"
	os.WriteFile(p, []byte(bad), 0o644)
	runRaw(t, "status")
	got, _ := os.ReadFile(p)
	if string(got) != bad {
		t.Fatalf("malformed settings.json was modified:\n%s", got)
	}
	if !skillAt(home, ".claude") {
		t.Error("the skill install must still proceed")
	}
}

func TestFirstRunFollowsASettingsSymlink(t *testing.T) {
	home, _ := firstRunHome(t)
	t.Setenv(assumeTTYEnv, "1")
	real := filepath.Join(t.TempDir(), "dotfiles-settings.json")
	os.WriteFile(real, []byte(`{"keep":true}`), 0o600)
	os.MkdirAll(filepath.Join(home, ".claude"), 0o755)
	link := filepath.Join(home, ".claude", "settings.json")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("symlinks unavailable")
	}
	runRaw(t, "status")
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("settings.json symlink was replaced by a file")
	}
	m := readSettings(t, real)
	if m["keep"] != true || countCmd(m, "SessionStart", "ctx-optimize hook session-start") != 1 {
		t.Fatalf("write must land in the link target: %v", m)
	}
	if st, _ := os.Stat(real); st.Mode().Perm() != 0o600 {
		t.Errorf("target mode changed: %v", st.Mode().Perm())
	}
}

func TestFirstRunWritesNoCodexHook(t *testing.T) {
	home := firstRunWith(t, "codex")
	if _, err := os.Stat(filepath.Join(home, ".claude", "settings.json")); err == nil {
		t.Error("codex-only machine got a Claude settings.json")
	}
}

func TestUninstallRemovesTheFirstRunSessionStart(t *testing.T) {
	home := firstRunWith(t, "claude")
	p := filepath.Join(home, ".claude", "settings.json")
	if countCmd(readSettings(t, p), "SessionStart", "ctx-optimize hook session-start") != 1 {
		t.Fatal("setup: SessionStart not registered")
	}
	runCLI(t, 0, "uninstall")
	if n := countCmd(readSettings(t, p), "SessionStart", "ctx-optimize hook"); n != 0 {
		t.Fatalf("uninstall left %d entries", n)
	}
}

func devinHome(t *testing.T) (home, cfg string) {
	t.Helper()
	home, _ = firstRunHome(t)
	onlyClients(t, "devin")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv(assumeTTYEnv, "1")
	cfg = filepath.Join(home, ".config", "devin", "config.json")
	os.MkdirAll(filepath.Dir(cfg), 0o755)
	return home, cfg
}

func TestFirstRunRegistersDevinPointerHooksAndKeepsUserEntries(t *testing.T) {
	home, cfg := devinHome(t)
	user := `{"theme_mode":"dark","hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":"klark-state.sh"}]}]}}`
	os.WriteFile(cfg, []byte(user), 0o640)
	_, se, _ := runRaw(t, "status")
	m := readSettings(t, cfg)
	if countCmd(m, "PostCompaction", "ctx-optimize hook post-compaction") != 1 || countCmd(m, "UserPromptSubmit", "ctx-optimize hook pointer") != 1 {
		t.Fatalf("devin hooks not registered exactly once: %v", m["hooks"])
	}
	if countCmd(m, "UserPromptSubmit", "klark-state.sh") != 1 || m["theme_mode"] != "dark" {
		t.Fatalf("user entry lost: %v", m)
	}
	if st, _ := os.Stat(cfg); st.Mode().Perm() != 0o640 {
		t.Errorf("mode changed: %v", st.Mode().Perm())
	}
	stamp, _ := os.ReadFile(filepath.Join(home, ".config", "ctx-optimize", "auto-install.json"))
	if !strings.Contains(se, cfg) || !strings.Contains(string(stamp), cfg) {
		t.Errorf("config path must be in announcement and stamp:\n%s\n%s", se, stamp)
	}
	if !strings.Contains(se, "ctx-optimize install") || !strings.Contains(se, "later") {
		t.Errorf("announcement must mention `ctx-optimize install` for clients installed later:\n%s", se)
	}
	runCLI(t, 0, "install", "--devin")
	if countCmd(readSettings(t, cfg), "UserPromptSubmit", "ctx-optimize hook pointer") != 1 {
		t.Error("explicit install duplicated the hook")
	}
}

func TestDevinConfigUnparseableAndSymlinkAndUninstall(t *testing.T) {
	_, cfg := devinHome(t)
	bad := "{ nope"
	os.WriteFile(cfg, []byte(bad), 0o644)
	runRaw(t, "status")
	if got, _ := os.ReadFile(cfg); string(got) != bad {
		t.Fatalf("malformed config was modified: %s", got)
	}

	// symlink case, fresh home
	_, cfg2 := devinHome(t)
	real := filepath.Join(t.TempDir(), "devin-real.json")
	os.WriteFile(real, []byte(`{"keep":1}`), 0o600)
	if err := os.Symlink(real, cfg2); err != nil {
		t.Skip("symlinks unavailable")
	}
	runRaw(t, "status")
	if fi, _ := os.Lstat(cfg2); fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink replaced")
	}
	m := readSettings(t, real)
	if m["keep"] == nil || countCmd(m, "UserPromptSubmit", "ctx-optimize hook pointer") != 1 {
		t.Fatalf("write must land in the target: %v", m)
	}
	runCLI(t, 0, "uninstall")
	m = readSettings(t, real)
	if countCmd(m, "UserPromptSubmit", "ctx-optimize hook") != 0 || countCmd(m, "PostCompaction", "ctx-optimize hook") != 0 || m["keep"] == nil {
		t.Fatalf("uninstall must remove ours only: %v", m)
	}
}

func TestNoDevinMeansNoDevinConfig(t *testing.T) {
	home := firstRunWith(t, "claude")
	if _, err := os.Stat(filepath.Join(home, ".config", "devin")); err == nil {
		t.Error("devin config dir created without devin")
	}
}
