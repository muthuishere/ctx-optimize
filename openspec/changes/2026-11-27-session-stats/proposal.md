# ADR 2026-11-27 session-stats — per-session compression numbers (ADR 48 part B)

Status: ACCEPTED for build by the owner's klark task (2026-11-27). Local only; no network, no LLM.
Builds on: 2026-11-26-recoverable-compression, 2026-11-26-lifecycle-hooks, 2026-11-27-input-compression (spike #51).

## Decision
1. Every compress/passthrough decision the PostToolUse hooks make (Claude `Bash`, Devin `exec`) appends ONE numbers-only
   line to `<store root>/compress.ndjson`: ts, kind=decision, host claude|devin, session (payload `session_id`, sanitized,
   empty when absent), tool, command name only, from a fixed known-tools list (go, npm, make, git, ... see
   `knownTools` in stats.go); any other plain word is recorded as `other`. A word containing `/` is refused, so a path
   or a credential-bearing word is never recorded; refused commands (quotes, backslashes, redirection, `#`, `!`, control
   bytes, `()`/`{}`, `:`/`@`, flags without `=`) record an empty command. Assignments with `=` are skipped only when their
   name is a valid identifier, lines in, bytes
   in (full text the tool produced), bytes shown (what the host showed the model before our hook: the host preview when it
   spilled), bytes out, outcome compressed|passthrough, reason, artifact id (basename, not the path), spilled flag.
   Never content. Saved bytes = shown - out, so a host spill is counted against what the model really saw.
2. `read-lines` appends kind=recovery against the artifact id (lines returned, bytes returned). Sessions are joined to
   recoveries at summary time (read-lines has no payload).
3. Retention follows `compress.keep_days` (0 = default 7 days, the same rule as artifacts). Pruning rewrites the file via a
   temp file and rename, at most once an hour (marker file). Recording never writes to stdout and never fails the hook.
4. `ctx-optimize usage --compress [--json] [--session ID]` prints totals: decisions, compressed/passthrough, bytes shown/out,
   ratio (out/shown), est tokens saved = saved bytes / 4 (a rough estimate: 4 bytes per token, not a tokenizer count),
   recoveries, passthrough reasons, top commands, and one row per session.
5. `/api/usage` gains a `compress` block (same numbers, read from the dashboard store root) and the dashboard shows a panel.

## Not in this slice (open, from ADR 48 part B)
- `delegate verify` verdicts are not recorded as analytics events.
- `compress --file` and delegate text are not a recorded source; only the two PostToolUse hooks and read-lines are.
- The e2e matrix reports zero saving where no lane exists (Claude failing commands, Read/Grep results, pasted text). It does
  not build the L2/L3 lanes to fill the table.

## Why
The owner asked for a per-session "this session: N KB in, M KB to the model" that the e2e harness and the dashboard can show
for real sessions. Recording at the hook is the only place that knows both sides (what the host showed, what we returned).

## E2E matrix status (2026-11-27, first live run — NOT a valid result yet)

`SCENARIOS=matrix sh e2e/aos/run.sh` runs Claude and Devin, each without and with the hook, over five fixed tasks.
The first live run did not produce trustworthy numbers, so no table is published. Known defects, all open:

1. Claude bytes are read from the host transcript under `$CLAUDE_CONFIG_DIR/projects/<cwd>`. The first run read the wrong
   config dir (`~/.claude`, not `~/.claude-cys`), so every Claude cell read 0. The path is fixed in the script; a
   re-run is still needed to confirm the transcript sum is non-zero.
2. Claude `with` cells did not verify (no `done-*.txt`) in the same run where the `without` cells did. Cause not diagnosed.
3. The script deletes its work directory at exit, so the Devin hook logs (`store-devin-*/compress.ndjson`) were lost.
   The Devin `with` figures in the run were not checkable afterwards. Keep the work dir on failure before trusting them.
4. Devin has no local transcript on this machine, so its "without" figure is the command's own output size, not what the
   model received. It is labelled that way in the output.
5. The `wc -l` on a missing store file prints an error before the first Devin cell. Harmless, still noisy.

Also measured by the hook itself (not the matrix): the compressed output is the only saving the hooks make. Failing Claude
commands, Read/Grep results and pasted text have no lane, so the matrix expects zero saving for them.
