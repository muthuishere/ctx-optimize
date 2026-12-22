# ADR 2026-12-22 script-internal tool output

Status: ACCEPTED 2026-12-22 (owner). Full record: docs/adr/2026-12-22-script-internal-tool-output.md.

## Why
In Claude Code's code mode the compression hook replaced results that a script, not the model, consumed: scripts broke, and
the logged "saved" bytes were mostly never context savings (docs/real-use-2026-12.md).

## Requirements
1. `toolCallOrigin(host, payload)` is the only place that decides script, direct or unknown; Claude's id prefixes live in one
   function, fixtures pin them, and a real-host e2e fails if `repl_` disappears.
2. Script-origin text results and reads: no replacement, no shunt denial, row reason `script-internal`.
3. Image shrinking is unchanged.
4. Unknown origin keeps the previous behaviour. Claude: by id prefix. OpenCode and Devin: direct. Others: unknown until wired.
5. `usage --compress`, its JSON and the dashboard: saved = direct rows only, shown as gross, read back, net (may be negative).
   Rows with no origin (older, or an unwired host) are a separate block, never added.
6. `read-lines` rows carry the session when `CLAUDE_CODE_SESSION_ID` is set; a read with no session is not subtracted from
   any session, and `gross_only` says so (attributed read-back is still subtracted).
7. A direct read of a saved original outside `read-lines` (`artifact-read` row) is subtracted: min(bytes received, bytes
   originally shown), per read. A shell `read-lines` counts once, through its `recovery` row.
8. Image estimate: separate from text; direct and script rows count, unmarked rows go to `images.unmarked`.
9. JSON: `unmarked.bytes_cut` replaces `unmarked.bytes_saved`.

## Not in this change
- Shortening the `REPL`/`Poll` result itself (separate ADR).
- Changing the `keep_days` default.
- The session holdout (separate lane).
