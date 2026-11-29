# #35 arms: triggers that hand multi-file writing to a cheap native agent

Kit for the delegation pilot (results: `../RESULTS-arms-pilot.md`). Everything here is spike code; nothing under cmd/ or internal/.

## Files
| file | what |
|---|---|
| `ctx-worker.claude.md`, `ctx-worker.devin.md` | the writer agent (arm N2 base). Description is quoted YAML (an unquoted `: ` makes Devin drop the agent). Claude pins `haiku`; Devin pins `swe-2-flash-medium` (free) |
| `rule-claude.md`, `rule-devin.md` | the ONE rule line (R1, A1, H1x). Devin's names `run_subagent` and the profile because its base prompt forbids subagents unless asked |
| `claude-md-realistic.md` | a synthetic 149-line project CLAUDE.md with `__RULE__` in the middle (arm R1L) |
| `hooks/h1-rule.mjs` | H1/H1x: deterministic UserPromptSubmit rule, `--exact` injects the verbatim R1 sentence as a standing project rule |
| `hooks/h2-jevx.mjs` | H2: same injection, decision from `sec run TYPESAFE_API_KEY -- jevx is "<question>" --raw`; any error injects nothing; latency logged |
| `hooks/h3-postwrite.mjs` | H3: after the first parent Write/Edit or shell heredoc/tee/redirect of more than 80 lines, inject "delegate the remaining files" once |
| `hooks/w1-pretool.mjs` | W1: PreToolUse that denies the PARENT (no agent_id) creating new files via Write or shell file-writes (a settings deny rule would block the child too) |
| `pilot-gen.mjs` | writes `../pilot-tasks.json`: 6 write-heavy tasks (seed files, check command, protected paths) + 6 negatives from tasks.json |
| `analyze-arms.mjs` | the table: delegation, verified, parent/child tokens, cost, waste, hooks in child |

## One command per arm
Run from `docs/spikes/35-uptake`, in your own klark pane of the test session only. `<host>` is `claude` or `devin`.
```
export TASKS_FILE=pilot-tasks.json REPS=2 MAXTURNS=40 BUDGET=2 TIMEOUT_MS=480000   # MODEL=sonnet|haiku (claude), DEVIN_MODEL (devin)
MODEL=sonnet node run.mjs claude <ARM> all 0 1 raw/claude-<ARM>.jsonl <workdir>
node run.mjs devin <ARM> all 0 1 raw/devin-<ARM>.jsonl <workdir>
node arms/analyze-arms.mjs raw/claude-*.jsonl raw/devin-*.jsonl
```
| ARM | installed in the temp repo / config |
|---|---|
| `0` | nothing of ours (stock control) |
| `N2` | the writer agent only (project `.claude/agents`, Devin user-level `devin/agents`) + the usual ctx-optimize hooks |
| `R1` | N2 + `CLAUDE.md` (Devin `AGENTS.md`) holding only the rule line |
| `R1L` | N2 + the rule line inside the 149-line realistic CLAUDE.md / AGENTS.md |
| `H1` | N2 + UserPromptSubmit hook, rule decides, injects a suggestion naming the agent |
| `H1x` | N2 + same rule, injects the exact R1 sentence framed as a standing project rule |
| `H2` | N2 + UserPromptSubmit hook, jevx decides |
| `H3` | N2 + PostToolUse hook on large Write/Edit/shell file-writes |
| `A1` | (Claude) N2 + `--append-system-prompt` with the R1 sentence |
| `W1` | (Claude) N2 + PreToolUse deny of new-file creation by the parent |

Arms 0 and N2 are only "kit" arms when TASKS_FILE is set; without it the original #35 arms are unchanged. Each run uses a fresh temp repo, store, hook log and (Devin) XDG config dir; Claude auth stays the host login (`--setting-sources project`, so agents are project-level). Rows keep derived numbers only; the raw stream/export stays in the temp dir and is never committed (the Devin export contains the owner's global instructions).

## Method notes
- Delegated = an `Agent` call whose subagent_type is `ctx-worker` (other agent types are counted separately). Verified = the task's check command exits 0 AND every protected seed file is byte-identical.
- Output tokens: parent output from the per-message `message_delta` usage (tokens.mjs). The stream carries final usage only for parent messages; child output = result-event total minus the parent's. Devin's export does not separate child tokens: reported as not measurable.
- Hooks (the ctx-optimize compress hooks) run in every arm except 0, so arm 0 is slightly cheaper in input than a hooked arm by design; `compress_rows` is in each row.
