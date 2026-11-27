package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A pre-ADR-54 install (Bash on Claude, exec on Devin) is migrated to one "*"
// entry; the user's own hook, even in the same group, survives and is never
// duplicated or reordered away.
func TestPostToolMigratesLegacyMatcherToCatchAll(t *testing.T) {
	home, xdg := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	claude := filepath.Join(home, ".claude", "settings.json")
	devin := filepath.Join(xdg, "devin", "config.json")
	for p, m := range map[string]string{claude: "Bash", devin: "exec"} {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(`{"keep":1,"hooks":{"PostToolUse":[
		  {"matcher":"Edit","hooks":[{"type":"command","command":"echo mine"}]},
		  {"matcher":"`+m+`","hooks":[{"type":"command","command":"my-lint.sh"},{"type":"command","command":"ctx-optimize hook post-tool","timeout":30}]}]}}`), 0o600)
	}
	for i := 0; i < 3; i++ {
		_, c1, err1 := InstallClaudePostTool()
		_, c2, err2 := InstallDevinPostTool()
		if err1 != nil || err2 != nil {
			t.Fatal(err1, err2)
		}
		if (i == 0) != (c1 && c2) || (i > 0 && (c1 || c2)) {
			t.Fatalf("run %d: changed=%v/%v (only the first run migrates)", i, c1, c2)
		}
	}
	for _, p := range []string{claude, devin} {
		s := readSettings(t, p)
		j := mustJSON(t, s["hooks"].(map[string]any)["PostToolUse"])
		if strings.Count(j, PostToolCommand) != 1 || !strings.Contains(j, `"matcher":"*"`) {
			t.Fatalf("%s: not migrated to one catch-all: %s", p, j)
		}
		if !strings.Contains(j, "echo mine") || !strings.Contains(j, "my-lint.sh") || s["keep"] != float64(1) {
			t.Fatalf("%s: user entries lost: %s", p, j)
		}
	}
	if _, err := RemoveHooks(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{claude, devin} {
		b, _ := os.ReadFile(p)
		if strings.Contains(string(b), "ctx-optimize") || !strings.Contains(string(b), "my-lint.sh") {
			t.Fatalf("%s: uninstall must remove only ours:\n%s", p, b)
		}
	}
}
