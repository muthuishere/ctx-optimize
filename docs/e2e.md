# ctx-e2e: run a real coding agent against a fake model

`ctx-e2e` launches the REAL, unmodified binary of a coding agent (Claude Code, Codex, Copilot CLI, OpenCode, Grok, Antigravity) in a throw-away HOME, points it at a local deterministic fake model with a **dummy key**, lets it run a scripted tool call, and asserts on what the host did and on exactly what it sent back to the model. $0, a few seconds per host, no account. Design, rejected options and the extraction plan: `openspec/changes/2026-12-06-e2e-adapter/proposal.md`.

It is a separate binary (`bin/ctx-e2e`, built by `task build`). The engine (`internal/e2e/...`) imports nothing from ctx-optimize; the ctx-optimize scenarios and hooks live in `internal/ctxe2e`.

**Real-host runs happen only in the klark session `ctx-optimize-test`** (`export KLARK_SESSION=ctx-optimize-test`). `go test` never launches a real host; `task e2e-hosts` refuses to run anywhere else.

## Examples

```sh
ctx-e2e hosts [--json] [--verbose]       # capability matrix: installed, version, status, how it is pointed at the fake model
ctx-e2e scenarios
ctx-e2e run --ctx-optimize ./bin/ctx-optimize                           # all scenarios, all verified hosts, script mode
ctx-e2e run --host claude,codex compress-large-bash                     # one scenario, two hosts
ctx-e2e run --mode replay --tapes internal/ctxe2e/tapes                 # strict offline replay of the committed tapes
ctx-e2e run --mode record --tapes /tmp/tapes --host opencode routing-pointer   # (re)record a tape from the simulator
ctx-e2e run --faults 429@1,stall@2 --timeout 30s routing-pointer        # inject faults: 429 500 503 529 stall truncate@N:BYTES broken
ctx-e2e run --json --requests > run.json                                # machine-readable, with the request log (no header values, no bodies)
ctx-e2e contract                                                        # replay-contract fallback: recorded hook payloads into ctx-optimize hook, no host launched
ctx-e2e tape check internal/ctxe2e/tapes/routing-pointer.claude.jsonl
ctx-e2e run --trace-dir /tmp/tr trace-subagent                          # execution trace per run: <scenario>.<host>.trace.jsonl + .timeline.txt + .tree.txt
ctx-e2e trace tree /tmp/tr/trace-subagent.claude.trace.jsonl            # agent -> model turns / tool calls -> subagent under its spawning call
ctx-e2e trace coverage /tmp/tr/*.trace.jsonl                            # per-host matrix: observed / inferred / unsupported (docs/e2e-trace-coverage.md)
task e2e-hosts                                                          # inside ctx-optimize-test: replay mode via the Taskfile (MODE=script adds the fault scenarios)
```

Exit 0 = everything selected passed or was skipped (a skip always says why), 1 = a run failed, 2 = usage.

## What a run asserts

Per scenario (`e2e.scenario/v1`, JSON, `internal/ctxe2e/scenarios/`), per host (`host_expect` replaces `expect`):
exit code and timeout; number of model requests; strict assertions on the i-th tool result the host sent back (min/max bytes, contains, not-contains, regex, equals, after normalising the temp root, UUIDs, timestamps and per-host volatile text); host-reported token usage consistent with the scripted usage; a cost ceiling; text that must (or must not) have reached the model (`request_contains`/`request_absent`, the routing pointer); named post-run checks (the audit log's rows).

Always asserted by the engine: no request carried a credential other than the dummy key (the value is never printed or stored); the owner's real host configs were not changed during the run (tripwire); in replay, no request without a fixture and no unconsumed fixture; the host process group is killed at the timeout.

## Execution trace

`--trace-dir` (or `expect.trace` in a scenario) traces the run: one `e2e.trace/v1` JSONL per run, built from the model wire (proxy), the host's own JSON output (native), payloads its own hooks handed a silent recorder (hook), ctx-optimize's audit log (audit) and the runner (harness). The sources are reconciled by tool-call id.

- Every event says its `source` and `provenance`. An **inferred** event (output transformed, image compared, a subagent tied to its spawning call) is never marked observed.
- Payloads are sizes, hashes and a bounded, normalised preview. Credential-shaped text is never previewed, and hidden reasoning is never read.
- `expect.trace` asserts `require`/`forbid`/`sequence` matches, `sources`, and `no_unexpected_tools`.

Schema, reuse (Orca Trace Format v0, OpenTelemetry GenAI names) and the measured findings: "Execution trace" in the ADR. Coverage: `docs/e2e-trace-coverage.md`.

## Scenarios today

| scenario | what it proves | modes |
|---|---|---|
| `compress-large-bash` | a 3,000-line result reaches the model compressed on Claude (410 B, `Original:` pointer, audit row matches), and untouched elsewhere (honest passthrough where main has no adapter) | script, replay |
| `routing-pointer` | the store pointer reaches the model on Claude, Codex and Copilot, not on OpenCode, Grok or AGY | script, replay |
| `resilience-429`, `resilience-truncate` | every host retries and finishes (faults hit the first agent-loop request; title/summary side calls are not counted) | script |
| `trace-tools` | three shell calls (the third fails) in order; proxy, native and hook events reconciled by call id; no unexpected tool | script, replay |
| `trace-parallel` | two calls in one model turn; both executed and delivered back on every host | script, replay |
| `trace-subagent` | main → subagent (the host's own tool) → its own shell call, with ancestry. Claude and OpenCode run it async; Codex answers "unsupported call", AGY needs a defined subagent (both asserted) | script, replay |
| `trace-image` | the read tool on a synthetic 96×64 PNG: unchanged on Claude, Codex, OpenCode and Grok. Copilot drops it for the mock model; AGY returns text (both asserted) | script, replay |
| `resilience-stall` | only Codex bounds a stalled stream itself; Claude, Copilot, OpenCode, Grok and AGY hang until the harness timeout kills them | script |

Contracts (`internal/ctxe2e/contracts/`): `claude-posttool-large-bash`, `devin-posttool-exec` (working contracts) and `codex-posttool-string-response`, `copilot-posttool-camelcase` (KNOWN GAPS pinned: when a Codex or Copilot adapter ships, the expectation flips in a reviewed diff).

## Add things

- **A scenario**: drop an `e2e.scenario/v1` file in `internal/ctxe2e/scenarios/`, record its tapes (`--mode record --tapes internal/ctxe2e/tapes`), commit them. `TestEveryReplayScenarioHasACleanTapePerHost` fails until you do.
- **Hosts today**: claude, codex, copilot, opencode, grok (`GROK_XAI_API_BASE_URL`), agy (`AGY_LLM_GATEWAY_URL`, Gemini wire) are verified; devin is detect-only (its login gate comes before any model call). Why this engine and not CodeSweep VCR, OrcaReplay, Dynobox or the VS Code harness: see "Reuse-first evaluation" in the ADR.
- **A host**: implement `host.Adapter` (Detect, Prepare, RealConfigPaths; optionally `Volatile`), register it in `host.All()`. Prepare writes only inside the isolated root. Keep it `Unverified` (a `detectOnly` entry) until a run against the fake model passes.
- **A project**: give `cli.Run` an `Extra` with your scenarios, setup hooks and checks (see `internal/ctxe2e`). Nothing in the engine changes.

## Not built (on purpose)

A forward CONNECT proxy with a per-run CA (the four hosts do not need it; a deny-all CONNECT listener fails stray egress closed instead), WebSocket replay (the one host that tries it falls back to SSE after a 426), and recording from a real model (refused in code; owner-gated).
