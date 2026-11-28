package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDevinInstallMigratesUnflaggedEntries(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	p := filepath.Join(xdg, "devin", "config.json")
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	old := `{"hooks":{"PostToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"ctx-optimize hook post-tool","timeout":30}]},{"hooks":[{"type":"command","command":"user-thing"}]}],"PreToolUse":[{"matcher":"read","hooks":[{"type":"command","command":"ctx-optimize hook pre-tool","timeout":15}]}]}}`
	if err := os.WriteFile(p, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		_, c1, err := InstallDevinPostTool()
		if err != nil {
			t.Fatal(err)
		}
		_, c2, err := InstallDevinPreToolImage()
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 && (c1 || c2) {
			t.Fatal("second install should be a no-op")
		}
	}
	b, _ := os.ReadFile(p)
	s := string(b)
	if strings.Count(s, "ctx-optimize hook post-tool") != 1 || strings.Count(s, "ctx-optimize hook pre-tool") != 1 {
		t.Fatalf("want one entry each:\n%s", s)
	}
	if !strings.Contains(s, DevinPostToolCommand) || !strings.Contains(s, DevinPreToolCommand) || !strings.Contains(s, "user-thing") {
		t.Fatalf("flagged entries or user entry missing:\n%s", s)
	}
	if !DevinHasOwnHook("PostToolUse", DevinPostToolCommand) || !DevinHasOwnHook("PreToolUse", DevinPreToolCommand) {
		t.Fatal("DevinHasOwnHook false after install")
	}
	if ok, err := removeLifecycleHooks(p); err != nil || !ok {
		t.Fatal("uninstall did not remove flagged entries")
	}
	b, _ = os.ReadFile(p)
	if strings.Contains(string(b), "ctx-optimize hook") {
		t.Fatalf("leftover: %s", b)
	}
}
