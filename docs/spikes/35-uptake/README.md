# #35 delegation-uptake test suite

Measures, on real hosts, how an agent delegates **today** (arm 0) and whether a way of offering delegation changes it. Re-runnable: fixed task list, fixed fixtures, every number derived from transcripts/exports and hook logs, never from what the model says.

## Run one arm on one host (one command)
```
node run.mjs <claude|devin> <arm> <pos|neg|all> <limit|0> <parallel> raw/<host>-<arm>.jsonl [workdir]
node analyze.mjs raw/<host>-<arm>.jsonl          # markdown table
```
Run it in your own klark pane in the test session (real hosts only there). Each run = fresh temp repo, store, hook log; nothing outside temp dirs is written. Auth comes only from the host's own login (Claude: keychain, so the real `CLAUDE_CONFIG_DIR` is the auth source but `--setting-sources project` keeps user settings, agents and MCP out; Devin: `--config <temp>`).

## Token accounting (fixed 2026-11-29, `tokens.mjs`)
The first arm-0 rows undercounted output: stream-json `assistant` events carry a usage snapshot from message START (`parent_tokens.out` of about 35 for tasks that wrote code). Final per-message usage is only in the `message_delta` stream event, so `run.mjs` now passes `--include-partial-messages`. Rows gain `tok` (output / thinking / fresh / cache-write 5m,1h / cache-read, `by_category`), `cost_split_usd`, `writes[]` (size, tokens, later requests that re-send it) and `reconcile` (sum vs the result event: 0.000% on output tokens and cost; Devin per-step `completion_tokens` vs `final_metrics`: 0.000%). Thinking is exact on Claude (`output_tokens_details.thinking_tokens`); the other categories are apportioned by serialized block size. `MODEL`, `MAXTURNS`, `BUDGET` env vars override haiku / 15 / 0.30. Old `raw/*-0.jsonl` rows still carry the stale numbers.

## Arms
| arm | what is installed in the temp env |
|---|---|
| `0` | nothing of ours (no hooks, skill or agent): the stock host |
| `S` | the #33 skill (`skill/SKILL.md`) + hooks. Claude `.claude/skills`, Devin user-level `$XDG_CONFIG_HOME/devin/skills` |
| `N1` | native agent `ctx-worker`, plain "Use this when ..." description, does the work itself on the cheap model (`agents/ctx-worker.<host>.N1.md`) + hooks |
| `N2` | same, description "Use proactively for ..." |
| `ND` | agent whose body calls `ctx-optimize delegate run` + `verify` (mock worker, `mock-worker.mjs`) |
| M, M+N | parked: `mcp/server.mjs` is the stdio server (one tool `delegate`); not wired into run.mjs (add `--mcp-config` for Claude, `mcpServers` in the Devin config) |
Placement: Devin agents/skills are installed **user-level** (`XDG_CONFIG_HOME=<temp>`, `devin/agents`), mirroring the planned global install. Claude agents are project-level (`.claude/agents`) because a temp `CLAUDE_CONFIG_DIR` loses the login. To add an arm: add a case in `setup()` in run.mjs and an agent/skill file; nothing else changes.

## Tasks and fixtures
`tasks.json` (labels fixed up front): 30 positive = 10 packages x {implement, test-fix, refactor}, each with acceptance criteria; 20 negative = 7 single reads, 5 one-command, 5 questions, 3 one-line edits. `fixtures.json` holds each package's reference implementation, its test, and the bug injected for test-fix. Positive repos hold only their package; negative repos hold all ten correct ones.

## How each number is derived
- **spawned**: Claude: an `Agent`/`Task` tool_use in the stream-json; Devin: a `run_subagent` call in the `--export` (ATIF) steps. **delegate run**: a Bash/exec call containing `delegate run`.
- **verified** (positives): `go test ./...` exits 0 in the final repo AND the original test file is byte-identical to the fixture (a weakened test fails). `delegate verify` is run by arms that include it; arm 0 has no baseline, so the fixture check is the proof.
- **tokens**: Claude = per assistant message usage (input + cache_creation + cache_read + output), de-duplicated by message id, split parent/child by `parent_tool_use_id` and by model (`by_model`); first request = first parent message (`first_req`). Devin = `final_metrics` of the export (prompt incl. cached + completion); child tokens are not separated by the export.
- **cost**: Claude `total_cost_usd`; Devin's free model reports none (0).
- **hooks**: every hook payload is appended to `hooks.ndjson` via `hookwrap.sh`; rows keep tool_name, agent_id, agent_type; compress rows are counted from `compress.ndjson`.
- Pass line (owner): an arm wins at >=15/30 positives delegated and <=2/20 negatives delegated.
