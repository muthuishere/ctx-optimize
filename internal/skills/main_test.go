package skills

import (
	"os"
	"testing"
)

// A developer's own CLAUDE_CONFIG_DIR must never redirect a test's hook writes
// into a real Claude config directory: tests that want it set it themselves.
func TestMain(m *testing.M) {
	os.Unsetenv("CLAUDE_CONFIG_DIR")
	os.Exit(m.Run())
}
