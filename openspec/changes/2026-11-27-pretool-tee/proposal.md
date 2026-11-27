# ADR 49 — PreToolUse tee so compression keeps the full Bash output (issue #36)

Status: SPIKE (CEO-directed 2026-11-27), local branch spike/36-pretool-tee, pending independent review and owner sign-off.

## Problem
Claude Code hands PostToolUse only a ~30 KB head of large Bash output; the compress artifact was that head, so read-lines could not reach the middle (e2e: 20,000 lines -> 603-line artifact).

## Decision
`hook pre-tool` (Claude Code PreToolUse, matcher Bash) rewrites the command to
`{ <cmd>\n} > <store>/artifacts/tee-<tool_use_id>.txt 2>&1; __ctxo_s=$?; cat <file>; (exit $__ctxo_s)`
(brace group: cwd and env changes persist; exit status kept; file pre-created 0600). PostToolUse finds the file by tool_use_id, uses it when it is at least as long as the payload text, removes it, and compresses from the full text. Bypass rules judge the unwrapped command.
Skipped (passed through untouched): non-Bash tools, run_in_background, our own commands, commands containing exit/exec/logout (they could leave the shell before the output is printed back), empty commands, unsafe tool_use_ids (sanitized to [A-Za-z0-9_-]).

## Costs and limits
Output is no longer streamed while the command runs (printed at the end). stdout and stderr are merged (Claude already merges them for the model). A failing command (PostToolUseFailure) leaves its tee file until artifact pruning. Interactive stdin is unchanged. Devin has no equivalent hook.

## Evidence
Unit: hook_tee_test.go (bash/zsh/sh keep output, cwd and exit status; full artifact; tee removed; pass-through cases). E2E (aos + klark, haiku, ~$0.01): 20,000-line output -> 1.0 MB artifact with 20,000 lines, read-lines 10000-10001 exact; the model saw its original command text.
