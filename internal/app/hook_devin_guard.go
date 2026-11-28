package app

import (
	"os"

	"github.com/muthuishere/ctx-optimize/internal/skills"
)

// devinRunsItsOwn is true when this hook call came from the Claude-settings
// entry while Devin is the host and Devin's config holds its own flagged entry
// for the same event (ADR 2026-11-28-devin-double-hook). Devin runs both files
// in parallel; the flagged entry does the work, this one steps aside: no
// output, no stats row. Devin is the host when it set DEVIN_PROJECT_DIR and the
// payload has no transcript_path (Claude always sends one).
func devinRunsItsOwn(args []string, transcript, event, devinCommand string) bool {
	if parseFlags(args).strs["host"] == "devin" {
		return false
	}
	if os.Getenv("DEVIN_PROJECT_DIR") == "" || transcript != "" {
		return false
	}
	return skills.DevinHasOwnHook(event, devinCommand)
}
