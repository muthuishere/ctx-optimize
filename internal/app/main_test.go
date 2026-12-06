package app

import (
	"os"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/testpin"
)

// HOME, XDG_CONFIG_HOME, CLAUDE_CONFIG_DIR and the store root are pinned into a
// temp tree for the whole test binary: a developer's own shell environment can
// never reach a real Claude or Devin config (see internal/testpin).
func TestMain(m *testing.M) {
	if os.Getenv("CTXO_OCR_HELPER") != "" { // the OCR command tests re-run this binary as the "engine"
		ocrHelperMain()
		return
	}
	cleanup := testpin.Pin()
	trustBypass = true // see trust.go; trust_test.go switches it off per test
	code := m.Run()
	cleanup()
	os.Exit(code)
}
