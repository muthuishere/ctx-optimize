package skills

import "os"

// ShuntCommand is the PreToolUse command of the optional shunt gate (ADR
// 2026-12-06): a whole Read or file-dump Bash of a large file is denied with a
// pointer to the cheap ctx-scout subagent. It is its own verb, not a flag on
// `hook pre-tool`, because installEventHook dedups by command substring and the
// image hook's entry must never mask (or be masked by) this one.
const ShuntCommand = "ctx-optimize hook shunt"

// ClaudeShuntMatcher is Claude Code's matcher for the gate. Deliberately NOT
// lower-case `read`/`exec`: Devin also runs Claude-format hooks but matches
// case-sensitively, so with this matcher Devin never reaches the gate (and the
// binary passes a Devin call through as well).
const ClaudeShuntMatcher = "Read|Bash"

// InstallClaudePreToolShunt registers the gate on Claude Code's Read and Bash
// tools. Idempotent; uninstall removes it with every other "ctx-optimize hook *"
// entry. The entry passes through until compress.shunt_mode is "route".
func InstallClaudePreToolShunt() (string, bool, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false, err
	}
	return installEventHook(ClaudeSettingsPath(home), "PreToolUse", ClaudeShuntMatcher, ShuntCommand, 15)
}
