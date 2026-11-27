# Spike S1 — what Devin's hooks can do (devin 2026.8.18 (16737566), 2026-11-27, $0, `devin --config <temp> -p`)

Hook events Devin accepts (config parser): PreToolUse, PostToolUse, UserPromptSubmit, Stop, PostCompaction, SessionStart, SessionEnd, PermissionRequest. No PostToolUseFailure, PreCompact, Notification or SubagentStop.

Payloads (captured):
- PreToolUse / PostToolUse: tool_name `exec`, tool_input {command}, tool_use_id. PostToolUse tool_response = {success, output, error}; output is Devin's wrapped text ("Output from command in shell X: ... Exit code: N"). PostToolUse fires for FAILING commands too (exit 1, success true). No persisted-output path field.
- UserPromptSubmit {prompt}; SessionStart {source}; SessionEnd {reason}; Stop {stop_hook_active}. No session id in these payloads.
- Devin chose by itself to redirect a 3,000-line output to /dev/null.

What Devin honours (model asked to quote what it received after `echo ORIGINAL-OUTPUT-123`):
| hook output | result |
|---|---|
| PostToolUse hookSpecificOutput.updatedToolOutput {success,output,error} | ignored (original seen) |
| PostToolUse updatedToolOutput as a string | ignored |
| PostToolUse decision:block + reason | ignored |
| PostToolUse additionalContext | not seen by the model |
| PreToolUse updatedInput {command} | ignored (original command ran) |
| UserPromptSubmit updatedPrompt | ignored |

Conclusion: on this Devin version no hook can change a tool result, a command or a prompt. Hook-based input compression for Devin is not possible today; only context-adding hooks (UserPromptSubmit additionalContext, already used for the pointer) work. Claude Code supports PostToolUse replacement (shipped, #36).
