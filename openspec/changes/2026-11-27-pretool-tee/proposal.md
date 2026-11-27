# ADR 49 — keep the full Bash output for compression (issue #36)

Status: SPIKE (CEO-directed 2026-11-27), local branch spike/36-pretool-tee, pending independent review and owner sign-off.

## Problem
Claude Code hands PostToolUse only a ~30 KB head of large Bash output; the compress artifact was that head, so read-lines could not reach the middle (e2e: 20,000 lines -> 603-line artifact).

## Rejected: PreToolUse tee rewrite (first spike, 730cc8b)
Independent review NO-GO: `permissionDecision: allow` auto-approves every Bash command (and dropping it breaks users' prefix permission rules on the rewritten text); `set -e`, zsh `return`, `kill $$`, timeouts and Ctrl-C lose all output; live streaming lost; tee files leak on failed commands; trailing backslash breaks bash.

## Decision
No command rewriting. Captured real payload (Claude Code, 2026-11-27): for spilled output `tool_response` carries `persistedOutputPath` and `persistedOutputSize` (Claude's own full copy). PostToolUse reads that file and compresses from the full text when: the path resolves (symlinks evaluated) inside the session's project directory (dir of `transcript_path`), it is a regular file, its size equals `persistedOutputSize`, and it is at most 64 MB. Otherwise the old behaviour is kept. `hook pre-tool` stays a no-op.

Review (independent): GO. Applied its findings: stderr appended when the spill lacks it; read bounded with LimitReader and exact size; path must contain a tool-results/ segment; non-UTF-8 spill falls back to the head.

## Limits
Only successful commands (PostToolUseFailure output cannot be replaced, unchanged). Depends on an undocumented payload field: if Claude Code drops it, we fall back to the head silently (no worse than before). Devin unaffected.

## Evidence
Unit: hook_persisted_test.go (full artifact from the spill file; outside path, symlink escaping the project dir and size mismatch are ignored). E2E (aos + klark, haiku, ~$0.01): PostToolUse only, 20,000-line output -> artifact with 20,000 lines.
