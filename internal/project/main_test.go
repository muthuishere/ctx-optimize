package project

import (
	"os"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/testpin"
)

// HOME, XDG_CONFIG_HOME, CLAUDE_CONFIG_DIR and the store root are pinned into a
// temp tree for the whole test binary: a developer's own shell environment can
// never reach a real Claude or Devin config (see internal/testpin).
func TestMain(m *testing.M) {
	cleanup := testpin.Pin()
	code := m.Run()
	cleanup()
	os.Exit(code)
}
