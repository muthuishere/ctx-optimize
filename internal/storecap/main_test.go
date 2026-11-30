package storecap

import (
	"os"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/testpin"
)

// This package DELETES store data: every test runs with HOME, XDG_CONFIG_HOME,
// CLAUDE_CONFIG_DIR and CTX_OPTIMIZE_STORE pinned into a temp tree, and the
// delete primitive itself refuses a root outside the temp dir under go test.
func TestMain(m *testing.M) {
	cleanup := testpin.Pin()
	code := m.Run()
	cleanup()
	os.Exit(code)
}
