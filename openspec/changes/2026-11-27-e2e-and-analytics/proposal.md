# ADR 48 — real-agent end-to-end harness (aos + klark) and compression analytics

Status: DRAFT for owner discussion (requested 2026-11-27). No product code until agreed.

## Why
Everything merged on 2026-11-26 (#24 #25 #26 #28 #31 #32, ADR 45-47) is covered by unit and integration tests only. The first real-agent run (spike below) already found a defect the unit tests could not.

## Decision A — e2e harness
- Driver: `aos klark open <fixture>` opens a real terminal tab running klark; `klark --session <s> agent start --kind claude|devin -- <args>`, `agent prompt --wait`, `agent read`, `agent send-keys` drive the agent; assertions read files on disk (store artifacts, settings, verdict JSON), never the model's prose.
- Isolation: fixture repo + `CTX_OPTIMIZE_STORE=<temp>`; hooks injected per session with `claude --settings <file>` so the owner's ~/.claude is never edited. Cheapest model (haiku); Devin on the Free plan.
- Scenarios (each a pass/fail line + evidence file):
  1. compress: mid output (< agent's own spill limit) -> artifact holds the exact original, read-lines returns exact lines.
  2. compress: huge output (> agent spill limit) -> artifact must be marked partial / point at the agent's spill file (fails today, see F1).
  3. first-run + top-up at a REAL tty (aos tab, temp HOME): skill written once, second run silent, later client topped up, uninstall sticks.
  4. session-start / post-compaction pointer: /compact in Claude and Devin, pointer re-injected.
  5. delegate verify go/node/python fixtures from inside an agent session.
  6. delegate run on a configured cheap worker (only with owner's spend go).
- Where: `e2e/aos/` dev-only harness (not shipped, not in task ci); `task e2e` runs it locally; results to `e2e/results/<date>.md`.

## Decision B — compression analytics in serve
- Record per compress event (hook, `compress`, delegate text): ts, source, command head (sanitized, no output text), bytes/lines in and out, outcome (compressed|passthrough + reason), artifact id, partial flag. Append-only `<store-root>/compress.ndjson`, numbers only.
- `read-lines` records a recovery event against the artifact id (shows whether previews were enough).
- Also verify verdicts (state, language) from `delegate verify`.
- Surface: `/api/usage` gains a `compress` block (totals, ratio, est. tokens saved at 4 bytes/token, recoveries, top commands, passthrough reasons, daily series) + a dashboard panel + `ctx-optimize usage --compress [--json]`.
- Retention follows `compress.keep_days`; no content ever stored.

## Spike result (2026-11-27, haiku via klark/aos, cost ~$0.01)
- PASS mid output: 400 rows -> artifact 7.1 KB holds all 400 rows; read-lines 200-201 exact.
- **F1 FAIL huge output**: 20,000 rows. Claude Code spills to its own tool-results file and passes the PostToolUse hook only a ~30 KB head (603 lines). Our artifact stores that head, so read-lines for line 10000 has nothing, and the preview's hint implies a full original. Fix candidates: detect the agent's truncation marker / spill path in the hook payload, mark the artifact partial and point read-lines at the agent's spill file; or skip compression when the input is already agent-truncated.
- Note: klark agent start needs the folder-trust prompt answered (send-keys Down, Enter) on a fresh fixture.

## Open questions for the owner
1. Fix F1 before release? (recommended: yes, small)
2. Spend go for scenario 6 (delegate run on a real worker)?
3. Analytics on by default (local file only) or opt-in?
