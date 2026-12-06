package skills

// Devin's copy of the shunt gate (ADR 2026-12-06-devin-routing-shunt). Devin's tools are lower
// case (`read`, `exec`) and its matcher is an unanchored regex over tool_name, so the entry is
// anchored. One command serves both events: PreToolUse decides on read/exec and opens the
// subagent window on run_subagent; PostToolUse closes it and tracks background subagents.
const (
	// DevinShuntCommand carries --host devin like the other Devin entries (ADR 2026-11-28-devin-double-hook).
	DevinShuntCommand = ShuntCommand + DevinHostFlag
	// DevinShuntPreMatcher: the two tools the gate decides on, plus the two it must watch.
	DevinShuntPreMatcher = "^(read|exec|run_subagent|read_subagent)$"
	// DevinShuntPostMatcher: bookkeeping only.
	DevinShuntPostMatcher = "^(run_subagent|read_subagent)$"
)

// InstallDevinShunt registers the gate on Devin: a PreToolUse entry and a PostToolUse entry in
// Devin's config.json. Idempotent; uninstall removes both with every other "ctx-optimize hook *"
// entry. Both pass through until the shunt switch is on.
func InstallDevinShunt() (string, bool, error) {
	p, err := DevinConfigPath()
	if err != nil {
		return "", false, err
	}
	_, c1, err := installEventHookExact(p, "PreToolUse", DevinShuntPreMatcher, ShuntCommand, DevinShuntCommand, 15)
	if err != nil {
		return p, false, err
	}
	_, c2, err := installEventHookExact(p, "PostToolUse", DevinShuntPostMatcher, ShuntCommand, DevinShuntCommand, 15)
	return p, c1 || c2, err
}
