package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/skills"
	"github.com/muthuishere/ctx-optimize/internal/store"
	"github.com/muthuishere/ctx-optimize/internal/testpin"
)

// Guard: what the config/install verbs resolve stays inside the test temp tree.
func TestAppResolversStayInsideTheTempRoot(t *testing.T) {
	home, _ := os.UserHomeDir()
	testpin.Inside(t, "HOME", home)
	testpin.Inside(t, "claude settings", skills.ClaudeSettingsPath(home))
	if p, err := skills.DevinConfigPath(); err != nil {
		t.Fatal(err)
	} else {
		testpin.Inside(t, "devin config", p)
	}
	if p, err := skills.KaryaConfigPath(); err != nil {
		t.Fatal(err)
	} else {
		testpin.Inside(t, "karya config", p)
	}
	if p, err := skills.CopilotHooksDir(); err != nil {
		t.Fatal(err)
	} else {
		testpin.Inside(t, "copilot hooks dir", p)
	}
	root, err := store.Root("")
	if err != nil {
		t.Fatal(err)
	}
	testpin.Inside(t, "store root", root)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(t.TempDir(), "cfg"))
	testpin.Inside(t, "claude settings (custom dir)", skills.ClaudeSettingsPath(home))
	t.Setenv("COPILOT_HOME", filepath.Join(t.TempDir(), "cp"))
	if p, err := skills.CopilotHooksDir(); err != nil {
		t.Fatal(err)
	} else {
		testpin.Inside(t, "copilot hooks dir (custom COPILOT_HOME)", p)
	}
	// the Copilot image copies live under the system temp dir, which the tests pin
	if r := copilotImageRoot(); r == "" {
		t.Fatal("copilotImageRoot refused the pinned temp dir")
	} else {
		testpin.Inside(t, "copilot image root", r)
	}
}
