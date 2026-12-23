package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// machineEnv gives one test its own machine: HOME, PATH (an empty folder, so no real
// agent CLI is ever run), the config folders, the store and the delegate state.
func machineEnv(t *testing.T) (home, bin string) {
	t.Helper()
	root := t.TempDir()
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	home, bin = filepath.Join(root, "home"), filepath.Join(root, "bin")
	for _, d := range []string{home, bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("COPILOT_HOME", "")
	t.Setenv("OPENCODE_CONFIG_DIR", "")
	t.Setenv("CTX_OPTIMIZE_STORE", filepath.Join(root, "store"))
	t.Setenv("CTX_OPTIMIZE_STATE_DIR", "")
	t.Setenv(noAutoInstallEnv, "1")
	return home, bin
}

func putFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func slurp(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

// Helpers on in two Claude folders, off in both: neither keeps our env, in either order.
func TestClaudeUndoRecordIsPerFolder(t *testing.T) {
	for _, order := range [][2]int{{0, 1}, {1, 0}} {
		home, _ := machineEnv(t)
		dirs := []string{filepath.Join(home, "a"), filepath.Join(home, "b")}
		for _, d := range dirs {
			putFile(t, filepath.Join(d, "settings.json"), "{}\n")
			t.Setenv("CLAUDE_CONFIG_DIR", d)
			runCLI(t, 0, "delegate", "claude", "on")
		}
		for _, i := range order {
			t.Setenv("CLAUDE_CONFIG_DIR", dirs[i])
			runCLI(t, 0, "delegate", "claude", "off")
		}
		for _, d := range dirs {
			if s := slurp(filepath.Join(d, "settings.json")); strings.Contains(s, "CLAUDE_CODE_SUBAGENT") || strings.Contains(s, "routing-pointer") {
				t.Errorf("order %v: %s keeps our settings after off:\n%s", order, d, s)
			}
		}
	}
}

// With CLAUDE_CONFIG_DIR set, the skill and the CLAUDE.md rule follow the hook into that folder.
func TestInstallClaudeFollowsConfigDir(t *testing.T) {
	home, _ := machineEnv(t)
	custom := filepath.Join(home, ".claude-work")
	t.Setenv("CLAUDE_CONFIG_DIR", custom)
	putFile(t, filepath.Join(custom, "CLAUDE.md"), "my own rule\n")
	runCLI(t, 0, "install", "--claude")
	if _, err := os.Stat(filepath.Join(custom, "skills", "ctx-optimize", "SKILL.md")); err != nil {
		t.Errorf("skill not in the custom folder: %v", err)
	}
	if s := slurp(filepath.Join(custom, "CLAUDE.md")); !strings.Contains(s, "my own rule") || !strings.Contains(s, "ctx-optimize:global:begin") {
		t.Errorf("rule not in the custom CLAUDE.md:\n%s", s)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude")); err == nil {
		t.Error("install --claude wrote into ~/.claude with CLAUDE_CONFIG_DIR set")
	}
}
