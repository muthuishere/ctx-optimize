# ADR 2026-12-22: Do not rewrite tool output that a script consumes

- **Status:** Proposed. No code changed; needs owner sign-off.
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

## Open question, to verify before any code

How does the hook tell? Transcripts mark inner results with a `tool_use_id` starting `repl_` and `isVirtual: true`. We
have **not** checked that the live hook payload carries either. First step: capture real `PreToolUse`/`PostToolUse` payloads
for an inner and a direct call. If there is no reliable signal, the choices are: do not compress in sessions that use code
mode, or leave it as is and document it.

## Alternatives

- Keep compressing and teach scripts to read the artifact: every script would need it; errors stay silent when the preview
  still parses.
- Compress the script's *returned* result instead (`REPL`/`Poll`), which is what actually reaches the model: untested
  whether Claude Code allows it. Separate ADR.
