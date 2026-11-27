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


## Re-run on devin 3000.15.14 (owner updated Devin, same day) — CHANGED
| hook output | result |
|---|---|
| PostToolUse updatedToolOutput {success,output,error} | **honoured** (model saw MARKER-POST-A, never the original) |
| PostToolUse updatedToolOutput as a string | **honoured** |
| PreToolUse updatedInput {command} | **honoured** (the replaced command ran) — not used: no command rewriting |
| PostToolUse decision:block + reason | ignored |
| PostToolUse additionalContext | not seen |
| UserPromptSubmit updatedPrompt | ignored |

New payload fields: session_id on every event (prompt_id on most); Stop carries last_assistant_message. For large exec output, tool_response gains **overflow_path** (Devin's own full copy, under $TMPDIR/devin-overflows-<uid>/shell-<id>/content.txt) while output holds a ~26 KB view. PostToolUse fires for failing commands (exit 1) too, so failures can be compressed on Devin.

Conclusion: hook-based compression for Devin is now possible: PostToolUse on tool exec, response shape {success, output, error}, full text from overflow_path (same guard rules as Claude's persistedOutputPath, #36: bounded, regular file, inside Devin's overflow dir).
