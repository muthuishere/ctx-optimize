package skills

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/testpin"
)

// Guard: every path a Claude/Devin resolver returns stays inside the test temp
// tree, whether CLAUDE_CONFIG_DIR is empty or set.
func TestResolversStayInsideTheTempRoot(t *testing.T) {
	check := func(tag string) {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		testpin.Inside(t, tag+" HOME", home)
		testpin.Inside(t, tag+" ClaudeSettingsPath", ClaudeSettingsPath(home))
		if p, err := DevinConfigPath(); err != nil {
			t.Fatal(err)
		} else {
			testpin.Inside(t, tag+" DevinConfigPath", p)
		}
		if p, err := KaryaConfigPath(); err != nil {
			t.Fatal(err)
		} else {
			testpin.Inside(t, tag+" KaryaConfigPath", p)
		}
		if p, err := CopilotHome(); err != nil {
			t.Fatal(err)
		} else {
			testpin.Inside(t, tag+" CopilotHome", p)
		}
		if p, err := CopilotHooksDir(); err != nil {
			t.Fatal(err)
		} else {
			testpin.Inside(t, tag+" CopilotHooksDir", p)
		}
		if p, err := ClaudeSkillDir(); err != nil {
			t.Fatal(err)
		} else {
			testpin.Inside(t, tag+" ClaudeSkillDir", p)
		}
		if p, err := ClaudeOwnSkillDir(); err != nil {
			t.Fatal(err)
		} else {
			testpin.Inside(t, tag+" ClaudeOwnSkillDir", p)
		}
		if p, err := AgentsSkillDir(); err != nil {
			t.Fatal(err)
		} else {
			testpin.Inside(t, tag+" AgentsSkillDir", p)
		}
	}
	check("pinned")
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(t.TempDir(), "cfg"))
	check("custom dir")
	t.Setenv("COPILOT_HOME", filepath.Join(t.TempDir(), "cp"))
	check("custom COPILOT_HOME")
}
