package app

import (
	"encoding/json"
	"strings"
)

// callOrigin says who consumes a tool call's result (ADR 2026-12-22-script-internal-tool-output).
type callOrigin string

const (
	originUnknown callOrigin = ""       // the host gives no signal: behave as before
	originDirect  callOrigin = "direct" // the model reads the result
	originScript  callOrigin = "script" // a program the model wrote reads it: never rewrite or deny it
)

// hookOrigin is the origin of the call the running hook is answering; like
// hookCwd it is set by the entry point and read by the recorders.
var hookOrigin callOrigin

// toolCallOrigin is the ONE shared entry point every hook asks, with the host and
// its raw hook payload. A host with a signal adds its own case here; anything
// else, including a payload that cannot be read, is originUnknown.
func toolCallOrigin(host string, payload []byte) callOrigin {
	switch host {
	case "claude":
		var p struct {
			ToolUseID string `json:"tool_use_id"`
		}
		if json.Unmarshal(payload, &p) != nil {
			return originUnknown
		}
		return claudeIDOrigin(p.ToolUseID)
	case agyHostName:
		// run_workflow runs a program that may call tools itself, and the payload
		// carries no origin field, so the transcript is the signal (deliberately wide).
		var p struct {
			Transcript string `json:"transcriptPath"`
		}
		if json.Unmarshal(payload, &p) != nil {
			return originUnknown
		}
		if agyScriptPossible(p.Transcript) {
			return originScript
		}
		return originDirect
	case "opencode", "devin":
		// No script-consumed results reach a hook here: the OpenCode plugin never
		// forwards Code Mode inner calls (verified 2.3.0, e2e/opencode), and Devin
		// has no script tool.
		return originDirect
	}
	return originUnknown
}

// claudeIDOrigin is the only place that knows Claude Code's id prefixes. They are
// UNDOCUMENTED: captured on Claude Code 2.1.355 (testdata/hook_origin/), where a
// call made inside a code-mode script (also a subagent's script) is "repl_..." and
// a call the model made itself, REPL and Poll included, is "toolu_...".
// e2e/scriptinternal/run.sh fails if a real host stops sending "repl_".
func claudeIDOrigin(toolUseID string) callOrigin {
	switch {
	case strings.HasPrefix(toolUseID, "repl_"):
		return originScript
	case strings.HasPrefix(toolUseID, "toolu_"):
		return originDirect
	}
	return originUnknown
}
