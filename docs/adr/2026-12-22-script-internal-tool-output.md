# ADR 2026-12-22: Do not rewrite tool output that a script consumes

- **Status:** Accepted 2026-12-22 (owner approved: script pass-through, corrected counter and session holdout as one change;
  the holdout is built separately).
- **Date:** 2026-12-22
- **Evidence:** [docs/real-use-2026-12.md](../real-use-2026-12.md)

## Context

In Claude Code's code mode, a script calls `Bash`/`Read`/... and processes the results itself. `PostToolUse` hooks fire on
these inner calls, and our hook replaces a large result with a preview. The script then gets the preview as if it were
the data.

Observed over 2026-12-15..22: 5,769 compressed rows went to scripts; 73 script errors in 19 sessions were `JSON.parse`
failing on `Original`; 94% of the logged "saved" bytes went to scripts, not straight to a model. The large-read gate also denies reads
made by scripts (83 of 88 denial results).

## Proposal

Detect a script-internal call in the hook and pass it through: no replacement, no shunt denial, and a row with reason
`script-internal` so it is never counted as saved.

## Verified 2026-12-22 (Claude Code 2.1.355, interactive TUI)

Fixtures: `internal/app/testdata/hook_origin/`.

| call | `tool_use_id` in PreToolUse and PostToolUse |
|---|---|
| inside a script: `Bash`, `Read`, image `Read`, `Agent` | `repl_...` |
| inside a subagent's script | `repl_...` (with `agent_id`) |
| `REPL`, `Poll` | `toolu_...` |
| ordinary direct calls, code mode off | `toolu_...` |

- No `isVirtual` in the live payload; the id prefix is the only signal, and it is undocumented.
- Headless `claude -p` did not enable code mode, so captures and tests need the TUI.
- Images inside a script reach the model, through both the `PreToolUse` path rewrite and a `PostToolUse` replacement.
- `updatedToolOutput` on a `REPL` or `Poll` result **is honoured** (a sentinel reached the model). Tested only; nothing built.

## Decision

- One entry point, `toolCallOrigin(host, payload)`: script, direct or unknown. Unknown behaves as before.
- Script: no replacement, no denial, row reason `script-internal`. Image shrinking is unchanged.
- "Saved" counts only rows marked direct, minus what recoveries of those artifacts read back. Unmarked rows are shown apart.

## Consequences

In a Claude code-mode session, command and file text is no longer compressed and the shunt gate does not deny. The bytes that
do reach the model there are the `REPL`/`Poll` results, which are a separate ADR. A recovery made by a script is still
subtracted, so the net figure errs low.

## Alternatives

- Keep compressing and teach scripts to read the artifact: every script would need it; errors stay silent when the preview
  still parses.
- Compress the script's *returned* result instead (`REPL`/`Poll`), which is what actually reaches the model: untested
  whether Claude Code allows it. Separate ADR.
