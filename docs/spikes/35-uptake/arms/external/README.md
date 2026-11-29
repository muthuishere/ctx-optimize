# #35 external-writer arms (kit)
Results: `../../RESULTS-arms-external.md`. Derived rows: `../../raw/arms-external/`.

| file | what |
|---|---|
| `askx-writer.mjs` | wrapper the parent runs as `askx-writer SPEC_FILE` (or `-` = spec on stdin). sec brokers one API key into an `env -i` child running askx (built from a pinned checkout into a temp dir, never installed) with `--workdir` = cwd. Prints one JSON line; full result goes to `$WRITER_LOG_DIR`. `WRITER_FAIL=1` = injected failure (fallback check only) |
| `opencode-writer.mjs` | same command, writer = `opencode run --standalone --auto --format json -m opencode-go/glm-5.3` (owner's Go plan, existing login read in place, env scrubbed to PATH+HOME). Needed because askx v0.1.0's opencode preset passes flags opencode v2.3 rejects |
| `delegate-writer.mjs` | X3 wrapper for `ctx-optimize delegate run` (smoke only, not measured) |
| `profiles.yaml` | askx profiles (key_env names only): haiku, qwen, sonnet, glm (OpenRouter) |
| `rule-x1.md`, `rule-x2.md`, `rule-x3.md`, `ctx-worker.x2.md` | the rule line (X1 has the fallback sentence), X2 relay agent |
| `collect.mjs`, `derive.mjs` | per-run writer numbers from the wrapper log; derived rows + markdown table |

Harness: `run.mjs` arms X1/X2/X3 (`setupExternal`). Needs ASKX_BIN (askx binary), WRITER=haiku|qwen|sonnet|glm|ocglm|ockimi|ocqwen, MODEL=sonnet|opus, TASKS_FILE=pilot-tasks.json. Example (from docs/spikes/35-uptake):
```
export TASKS_FILE=pilot-tasks.json REPS=2 MAXTURNS=40 BUDGET=2 TIMEOUT_MS=480000 MODEL=sonnet ASKX_BIN=<askx> WRITER=ocglm
node run.mjs claude X1 all 0 3 raw/x1-glm.jsonl <workdir>
node arms/external/derive.mjs raw/arms-external x1-glm=raw/x1-glm.jsonl
```
