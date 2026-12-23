# delegate: a bounded worker loop on your own model

`ctx-optimize delegate run` hands a specified job to a model **you** configure, in an agent loop with read/search/write/edit tools confined to one workspace. It exists so a parent agent (Claude Code, Devin) can offload large implementation work; the parent then verifies the result itself. Nothing runs automatically, and there is **no default model or endpoint**.

```
ctx-optimize delegate status
ctx-optimize delegate run --task-file task.md [--workspace DIR] [--resume SESSION]
                          [--max-turns N] [--run-seconds N] [--run-tokens N]
ctx-optimize delegate cancel SESSION
```
Output is one JSON object: `state` (`done` | `incomplete` | `failed` | `cancelled`), `session`, `turns`, `usage`, `limit` (`maxTurns` | `tokens` | `timeout`), `changed_paths`, `commands`, `denied`, `report_ref`, `text`. **`done` only means the worker stopped.** It is not proof the work is correct: re-run the acceptance commands yourself.

## Configure (`~/ctxoptimize/config.yaml`, section `worker`)
See `config.example.yaml`. The credential is an env-var NAME or an exec argv, never a value; a remote endpoint must name one. A self-hosted loopback endpoint needs none.

## What the worker can and cannot do
- Tools: `read`, `write`, `edit`, `grep`, `glob`, `apply_patch`, `todowrite`. `webfetch`, `websearch`, `question`, MCP servers, skills and sub-agents are **not** offered.
- Paths: confined to `--workspace` (symlinks resolved; any `..` segment is refused; the delegate state directory is off limits); `.env*`, `*.env`, `.git`, `.ssh`, `.aws`, `.docker`, `.npmrc`, `.git-credentials`, `credentials.json`, kubeconfig, key and certificate files (`*.pem`, `*.key`, `*.p12`, `*.pfx`, `*.jks`), Terraform state and vars are refused, and grep/glob results from such files are dropped.
- Shell: **off by default.** With `allow_shell: true` and a `shell_allow` list, only commands starting with an allowed prefix run, with no pipes, chaining, substitution, quotes, brackets or redirects, no absolute or parent paths, and none of the flags that write elsewhere or run another program (`-o`, `-exec`, `-toolexec`, `-vettool`, `-coverprofile`, `-cpuprofile`, `--script-shell`, ...), in a fresh empty environment (`env -i`, `GOPROXY=off`, `-mod=readonly`: no module downloads). **This is a filter, not a sandbox**: a worker that can write a file and run `go test` runs its own code with your privileges. Run the whole thing in a container or VM if you need isolation.
- Environment: the process environment is cleared after the credential is resolved; the shell sees only `PATH`, a private `HOME` and a recursion marker.
- Budgets: turns, whole-run tokens, whole-run seconds, all enforced; a breach ends the run `incomplete` with the limit named.
- No recursion: a delegated worker cannot call `delegate`.
- Transcripts: `~/ctxoptimize/delegate/<session>.json` (dir `0700`, file `0600`; they contain file contents), deleted after `retention_days` and by `delegate cancel`.

## Limits
Verification is the caller's job (#32). Tool-calling quality depends on your model. The token cap is checked after each model call, so a run can overshoot by one call (tool calls requested in that over-budget turn are refused). Windows shell allowlisting is not supported in this slice.

## Verify what the worker did (`delegate verify`)
`done` is the worker's claim; this is the parent's check. It runs the project's own tests and replays your **baseline** tests, and never calls a model.
```
ctx-optimize delegate snapshot --workspace DIR                       # hash of the tree (no .git)
ctx-optimize delegate verify --workspace DIR --baseline DIR --criteria FILE [--expect-hash H]
```
`criteria.json` (kept OUTSIDE the workspace, fixed before the run): `{"min_tests": 2, "protected": ["calc_test.go"], "frozen": ["go.mod"], "timeout_s": 120}`. `baseline` is a reference tree holding the real tests (and a working implementation, so the replay has a known-good set). One JSON line out; exit status 0 only for `verified`.

| state | meaning |
|---|---|
| `verified` | the worker's suite passes with at least `min_tests` (>= 1) passes and no skips; **only the baseline's tests** (every worker-written `_test.go` is removed from a copy, the baseline's put back) all pass against the worker's code; frozen files are byte-identical; no worker `TestMain`, no `os.Exit`/`log.Fatal` in an `init` or new test file |
| `incomplete` | any of the above failed (a weakened, emptied, renamed, skipped or deleted test fails the replay; a printed `--- PASS` is not an event) |
| `blocked` | cannot check: no `go`, no `go.mod`, missing tree, timeout, or the workspace changed since `--expect-hash` (stale) |
| `unknown` | criteria unreadable or unsafe (absolute or `..` paths, `min_tests` < 1, a protected or frozen path missing from the baseline) or a baseline with no passing tests; never rounded up to a pass |

Canary: the replay adds an always-failing test (random name) to every package that has baseline tests and requires it to be reported failing; a test process that exits early or prints fake events from the worker's own non-test code never reports it, so the replay is rejected. Not covered, by design: `testdata/` and other fixtures the baseline tests read are trusted unless you list them in `frozen`; non-test helpers a baseline test calls are the worker's code and are trusted (the baseline decides what counts); a worker that reads the canary file at run time and fakes its name is a malicious worker, which is out of scope. Large worker output: `delegate run` keeps its JSON status intact and replaces only a large `text` with the recoverable preview from `compress`; `text_artifact` is the saved original, read it with `ctx-optimize read-lines`. Small text and any parse surprise pass through unchanged.

Trust model: this catches a lazy or mistaken worker (false claims, weakened, emptied, skipped or deleted tests, fake output). It is **not** a defence against a malicious worker: the tests and the worker's code run unsandboxed with your privileges (`go test -json` turns printed `--- PASS` text into real events, so the replay and the TestMain/init checks, not the event stream, are what stop that). `timeout_s` applies to each of the three test runs and kills the whole process group. Run it in a container for untrusted workers. Languages: criteria field `language` is `go` (default when the baseline has go.mod), `node` or `python`; empty detects from the baseline (go.mod, then package.json, then test*.py). Node runs `node --test` (default test-file patterns for .js/.cjs/.mjs, Node 20+ with a parent-supplied reporter); Python runs stdlib `unittest` discovery (test*.py and *_test.py, subdirectories need `__init__.py`) through a parent-supplied runner. Both write their result to a scratch file the verifier reads, so printed "ok"/"PASS" text is never a result, a process that exits early writes nothing and is blocked, and the same canary, skipped-is-not-passed, protected-file replay and frozen-file checks apply. The Go-only TestMain/init heuristic has no Node/Python equivalent, so Python code that reads the runner's result path from its own argv and forges the file is not stopped (a worker that adapts to the verifier is out of scope, as for Go). The canary calls a real assertion (`assert.strictEqual(1, 2)` / `assertEqual(1, 2)`), so a worker that neutered the assertion helpers from a root-level module is rejected (the Node canary loads root-level non-test .js/.cjs files first; neutering from deeper modules is not caught). Files matching the runner's discovery patterns (`test*.py`, `*_test.py`, `*.test.js`, anything under `test/`) that the worker wrote are removed from the replay copy, so a worker helper named like a test file can cause a false `incomplete`. pytest, jest, vitest and TypeScript tests are not covered: pytest-style plain test functions count as zero tests, and Python tests in a directory without `__init__.py` are not discovered, both giving a false `incomplete`. A Python baseline with no existing test file cannot be auto-detected: set `language` in the criteria. An empty test file does not count as a Node test, and `@expectedFailure` counts as skipped. Limits:  a green suite that never exercises the broken behaviour still passes; baseline replay needs intended behaviour changes to be declared in the baseline beforehand; no model-judged criteria in this slice (the optional JEV check is a later, downgrade-only step).

---

## Host-native subagent routing (`delegate <host>`, ADR 2026-12-05)

Separate from the external worker loop above, `ctx-optimize delegate <host>` configures a coding CLI's **own** subagent routing idempotently — keeping a frontier model (e.g. Opus `high`) as the lead orchestrator while delegating read-only search, bounded implementation, research, and verification to cheaper tiered subagents. Opt-in; nothing changes until you run `on` or `setup`.

To switch the helpers on or off for one, several or all agents, use `ctx-optimize config output-delegate [on|off]` (see [cli.md](cli.md#config-output-delegate--helper-agents-on-or-off)). It runs the same code. Use `delegate <host> on` to choose models.

```sh
ctx-optimize delegate hosts [--json]
ctx-optimize delegate claude models [--json]
ctx-optimize delegate claude setup
ctx-optimize delegate claude on [--dry-run] [--subagent-model M] [--subagent-effort E] [--force-model] [--fix-advisor] [--config FILE]
ctx-optimize delegate claude off [--dry-run]
ctx-optimize delegate claude status [--json]
ctx-optimize delegate claude audit [--days 14] [--json]
```

### Key guarantees
- **Zero hardcoded model versions:** `models` discovers live models on your machine (`settings.json` + recent session logs) and recommends stable family aliases (`opus`, `sonnet`, `haiku`, `fable`, `inherit`) so future releases (e.g. v6) work without config edits. Exact IDs and arbitrary custom strings are always accepted.
- **Strictly idempotent & cleanly reversible:** Every mutation is tracked in a state ledger (`~/ctxoptimize/delegate-host-claude.json`; each other `CLAUDE_CONFIG_DIR` folder has its own, `delegate-host-claude-<hash>.json`, from 0.23.0), user choices persist in `~/ctxoptimize/delegate-hosts.json`, and managed subagent files (`~/.claude/agents/ctx-*.md`) carry a `<!-- ctx-optimize:managed:delegate-host -->` marker. `on` refuses to overwrite user-authored agents or malformed JSON; `off` restores prior `env` / `advisorModel` values and removes only managed files and the `SessionStart` hook (`ctx-optimize hook routing-pointer`).
- **Explicit restart reporting:** Reports `restart_required=true` whenever `settings.json` (`env` or `SessionStart` hook) changed, and `restart_required=false` when only `~/.claude/agents/ctx-*.md` changed (which Claude Code hot-reloads automatically).
- **Host-routed skill:** The bundled `ctx-optimize` skill detects the active CLI and lazy-loads only `./references/hosts/claude.md` or `./references/hosts/devin.md` (zero cross-host prompt bloat).
- **Expandable architecture:** Each CLI implements one `HostAdapter` in `internal/delegatehost/` (Phase 1: `claude`; Phase 2: `devin`, `codex`, etc.). See [ADR 2026-12-05](adr/2026-12-05-host-native-subagent-routing.md) and A/B evidence in `spikes/delegate-hosts-2026-12-05/AB_RESULTS.md` (-67.9% cost, -47.7% wall time, -81.8% Opus output tokens across 3 live scenarios).

### Devin CLI (`delegate devin`, ADR 2026-12-06-devin-routing-shunt): routed workers, EXPERIMENTAL

Devin's custom subagents are labelled **experimental by Devin itself** (verified on Devin 3000.16.16); the label is repeated in every `delegate devin` result.

```sh
ctx-optimize delegate devin on [--dry-run] [--subagent-model M]   # four workers + agent.subagent_model, restart Devin after
ctx-optimize delegate devin status | off
```

- **What `on` writes** (user level only, never a repo): `~/.config/devin/agents/ctx-scout.md`, `ctx-builder.md`, `ctx-researcher.md`, `ctx-verifier.md`, each carrying the `<!-- ctx-optimize:managed:delegate-host -->` marker, with `allowed-tools` scoped per role (scout and verifier read-only) and `model:` pinned to the model you chose. The model is never hard-coded: `--subagent-model`, else the cheapest model `devin models` lists as recommended; if none can be found it warns and writes none.
- **Why it also sets `agent.subagent_model`:** on the free plan a worker with no model fails (`no API providers are available`). `on` records the previous value in the state ledger and sets it; `off` puts the previous value back (and leaves a value you changed since). A file of yours with a ctx-* name is never overwritten or deleted (`on` refuses).
- **Verified, not assumed:** after writing, `on` runs `devin doctor --json` and reports whether the four profiles load.
- **`subagents_enabled: false`** in Devin's config: reported, and nothing is changed (no worker files, `agent.subagent_model`, or routing hook).
- **Dispatch:** Devin's `run_subagent` takes `profile: ctx-scout` (also `is_background`); skills can run as `agent:<profile>`. Restart Devin after `on`/`off`.
- **Status:** the subagent model is the one the workers name, else `agent.subagent_model`; the line says which.
- **Gate:** `ctx-optimize config shunt on` adds the Devin PreToolUse entry; see [hooks.md](hooks.md#the-shunt-gate-on-devin).

### GitHub Copilot CLI (`delegate copilot`, ADR 2026-12-06-copilot-host)

```sh
ctx-optimize delegate copilot models [--json]     # settings.json model, agent files, saved custom models, `copilot help config`
ctx-optimize delegate copilot on [--dry-run] [--subagent-model M]
ctx-optimize delegate copilot off [--dry-run]
ctx-optimize delegate copilot status [--json]
ctx-optimize delegate copilot audit [--days 14] [--json]
```

Copilot differs from Claude by design, and none of it is papered over:

- **Config dir:** `$COPILOT_HOME` (default `~/.copilot`). `on` writes four marker-managed custom agents, `agents/ctx-scout.agent.md`, `ctx-builder`, `ctx-researcher`, `ctx-verifier`, with `name`, `description`, an optional `model:` and a `tools:` list that keeps the read-only roles read-only (verified: `--agent ctx-scout` cut the offered toolset 19 to 9). A file without our marker is never overwritten; `off` removes only what the ledger says we wrote (`~/ctxoptimize/delegate-host-copilot.json`). Copilot reads agent files per session, so start a new session after `on`/`off`.
- **No model is hard-coded.** Model ids are whatever your Copilot plan or BYOK provider offers. With no `--subagent-model` a role carries no `model:` line and inherits the lead's model; there is no effort field.
- **Routing is proven on BYOK (`COPILOT_PROVIDER_*`), zero cost:** when the lead calls the `task` tool with `agent_type: ctx-scout`, the sub-agent's request carries the agent file's `model:` and its scoped toolset, while the lead keeps `COPILOT_MODEL`. The one exception: `copilot --agent ctx-scout` makes the agent the main session, and a BYOK main session keeps `COPILOT_MODEL` (the `model:` line is not applied there). Hosted-model (subscription) sessions were not exercised.
- **`audit` is real:** it sums `session.shutdown` `modelMetrics` and `agentMetrics` (main versus sub-agents) from `session-state/*/events.jsonl`.
- There is no routing hook on Copilot (the lead picks a custom agent through its own agent tool), so `Routing hook: false` in `status`.

### Routing large reads to the scout (`shunt-mode`, ADR 2026-12-06)

`ctx-scout` is also the worker of the optional large-read gate: with `config input-compress shunt-mode route`, a whole Read or `cat` of a file over 350 lines (or 64 KB) is denied once with a pointer to this role, and the lead delegates the read to it (see [hooks.md](hooks.md#the-shunt-gate-large-reads-go-to-the-cheap-worker-adr-2026-12-06)). Nothing about the roles changed: the gate looks for the `ctx-scout` agent file that `delegate claude on` installs, and allows the original read when it is missing, so it is inert until `delegate claude on` has run. A test pins that `ctx-scout` stays an enabled, read-only, haiku role that can `Read`. The external worker loop above (`delegate run`) is not used by the gate: it is a write-capable implementation worker, and a hook must not dial a model.

### AGY (`delegate agy`, ADR 2026-12-07-agy-host): EXPERIMENTAL

`ctx-optimize delegate agy models|setup|on|off|status|audit`. `on` writes four marker-managed agents into `~/.gemini/config/agents/` (a file without our marker is never overwritten; `off` removes only what the ledger says we wrote). agy takes a model **tier**, not a model id: `inherit`, `flash_lite`, `flash`, `pro`.

| role | tier | why |
|---|---|---|
| ctx-scout | `flash_lite` | high-volume search; the lead checks the brief |
| ctx-builder | `flash` | bounded edits that tests check |
| ctx-researcher | `flash` | reading and summarising web sources |
| ctx-verifier | `inherit` | a check must not be weaker than the author |

Verified on agy 1.6.2 with a fake model: one delegated run per agent used that tier's model and executed a tool. This proves **routing**, not answer quality or cost. agy has no per-agent permission rules, so a role that has `run_command` can still write. `audit` reports nothing.

### OpenCode (`delegate opencode`, ADR 2026-12-06-opencode-host)

`ctx-optimize delegate opencode models|setup|on|off|status|audit` is the same idempotent, ledger-backed lane for OpenCode v2, with the differences OpenCode forces:
- Agents are `<config>/agents/ctx-{scout,builder,researcher,verifier}.md` (`mode: subagent`; read-only roles deny the edit tools, which share the `edit` permission, and gate the shell, which can write what they cannot: `deny` for the researcher, `ask` for the scout and verifier, whose prompts run commands), carrying the same marker; `on` refuses to overwrite a user-authored file of that name, `off` removes only ours.
- Models are provider-qualified (`provider/model`) and **nothing is hard-coded**: `models` lists what `opencode.json`, your agent files, your custom models and `opencode models` already name. When you choose no model the workers get your `small_model`, else the newest model of your main model's provider with `flash|mini|haiku|lite|nano|small|luna` in its id (a name rule: OpenCode lists no prices); if neither exists they **inherit the lead's**, and `on` says so. `--subagent-model provider/model` sets a default, `--force-model` overrides each role's own choice. There is no effort setting.
- `restart_required=true` after `on`/`off` (hot reload of the agents directory is not verified). `audit` is empty: OpenCode sessions are SQLite and the main binary has no database driver.
