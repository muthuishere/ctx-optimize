package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Devin runs the Claude settings hooks but matches case-sensitively; the Claude
// entry must also match Devin's "read", and an older "Read" entry is upgraded.
func TestClaudeImageMatcherCoversDevinReadAndMigrates(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	p := filepath.Join(home, ".claude", "settings.json")
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	old := `{"hooks":{"PreToolUse":[{"matcher":"Read","hooks":[{"type":"command","command":"ctx-optimize hook pre-tool","timeout":15}]},{"matcher":"Bash","hooks":[{"type":"command","command":"user-thing"}]}]}}`
	if err := os.WriteFile(p, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		_, changed, err := InstallClaudePreToolImage()
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 && !changed || i == 1 && changed {
			t.Fatalf("pass %d: changed=%v", i, changed)
		}
	}
	b, _ := os.ReadFile(p)
	s := string(b)
	if strings.Count(s, "ctx-optimize hook pre-tool") != 1 || !strings.Contains(s, `"Read|read"`) || !strings.Contains(s, "user-thing") || strings.Contains(s, `"matcher": "Read"`) {
		t.Fatalf("want one upgraded entry plus the user's:\n%s", s)
	}
}
