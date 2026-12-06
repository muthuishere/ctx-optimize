# ctx-e2e: run a real coding agent against a fake model

`ctx-e2e` launches the REAL, unmodified binary of a coding agent (Claude Code, Codex, Copilot CLI, OpenCode, Grok, Antigravity) in a throw-away HOME, points it at a local deterministic fake model with a **dummy key**, lets it run a scripted tool call, and asserts on what the host did and on exactly what it sent back to the model. $0, a few seconds per host, no account. Design, rejected options and the extraction plan: `openspec/changes/2026-12-06-e2e-adapter/proposal.md`.

It is a separate binary (`bin/ctx-e2e`, built by `task build`). The engine (`internal/e2e/...`) imports nothing from ctx-optimize; the ctx-optimize scenarios and hooks live in `internal/ctxe2e`.

**Real-host runs happen only in the klark session `ctx-optimize0test`** (`export KLARK_SESSION=ctx-optimize0test`). `go test` never launches a real host; `task e2e-hosts` refuses to run anywhere else.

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
task e2e-hosts                                                          # inside ctx-optimize0test: replay mode via the Taskfile (MODE=script adds the fault scenarios)
```

Exit 0 = everything selected passed or was skipped (a skip always says why), 1 = a run failed, 2 = usage.

## What a run asserts

Per scenario (`e2e.scenario/v1`, JSON, `internal/ctxe2e/scenarios/`), per host (`host_expect` replaces `expect`):
exit code and timeout; number of model requests; strict assertions on the i-th tool result the host sent back (min/max bytes, contains, not-contains, regex, equals, after normalising the temp root, UUIDs, timestamps and per-host volatile text); host-reported token usage consistent with the scripted usage; a cost ceiling; text that must (or must not) have reached the model (`request_contains`/`request_absent`, the routing pointer); named post-run checks (the audit log's rows).

Always asserted by the engine: no request carried a credential other than the dummy key (the value is never printed or stored); the host never saw the caller's environment (an allowlist; secrets absent, asserted in the tests); the owner's real host configs were not changed during the run (tripwire: per host, the defaults and every directory its env vars name: `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `COPILOT_HOME`, `OPENCODE_CONFIG_DIR`/`OPENCODE_CONFIG`, `XDG_CONFIG_HOME`. Claude's settings, hooks and `~/.claude.json` are covered. That file is watched by its security keys only (hooks, MCP servers, env, permissions, per-project MCP/hooks/tools) because a live session rewrites the rest); in replay, no request without a fixture, no unconsumed fixture, and on egress: **nothing got out; a logged attempt that is not declared fails the run** (an attempt the guard did not log passes; see below); the host process group is killed at the timeout.

## Egress guard (what it does, and what it does not)

Every run gives the host a deny proxy in `HTTP(S)_PROXY`; `NO_PROXY` covers only loopback. On macOS the host also runs under `sandbox-exec` with a profile that denies all outbound network except the harness's own loopback ports (the model listener, the deny proxy, and a port the adapter chose for a server the host starts itself), and denies DNS (the `mDNSResponder` socket). The result says which guard ran (`egress_guard`).

- **Blocking (macOS)**: total. A request that ignores the proxy, a raw dial to a foreign loopback listener and a DNS lookup all fail inside the host (measured with curl, nc, Go and the six real hosts).
- **Detection** is partial, so only a *logged* attempt can fail a run.
  - **Always logged:** a request through the proxy. The deny proxy lists every one, with its exact `host:port`.
  - **Logged sometimes:** sandbox denials, read back from the unified log (tagged per run, flushed with a canary).
    - Logged in one measurement (2026-12-06): curl (TCP, DNS), nc (TCP, UDP, loopback) and python3 (TCP, DNS).
    - Logged in some runs and not others: the real hosts agy (Go) and opencode (bun). In 4 of 12 cells the same probe went unlogged.
    - The review's own probes saw python, UDP and DNS attempts go unlogged.
  - **Never logged in our measurements:** node and a Go test binary, for both TCP connects and DNS lookups.
  - So treat every kind as possibly unlogged. An empty list does **not** prove that nothing was tried. It does mean nothing got out (on macOS).
- **Strict replay fails on any of it**: an undeclared proxied attempt, an undeclared sandbox denial, a deny proxy that did not start, or a sandbox whose log could not be read.
- **Known attempts** (`host.KnownEgress`, per adapter): a host's measured, blocked attempt may be declared with an exact destination, a reason and the host version range it was measured on. The cell then passes, says "N known attempt(s) blocked" and lists each one in the result (`egress_known`) and the trace (`net.egress.denied` with `e2e.egress.known` and the reason).
  - The match is by kind and exact target: `proxy host:port` or `loopback localhost:PORT`. Wildcards and port ranges are rejected.
  - The sandbox tags loopback denials apart, so the loopback class is exact. The macOS log hides the address itself.
  - A non-loopback connect (`*:PORT`) and a DNS lookup (no name visible) cannot be named, so they cannot be declared, and they always fail.
  - The cell fails in four cases:
    - an attempt that is not on the list;
    - a declaration for a version outside its range (stale: re-measure);
    - a declaration that this run's guard cannot block (e.g. a loopback entry with no sandbox: it would get through);
    - a declaration that is not valid (this one fails in every mode, script included).
  - A declaration none of a host's runs saw in one invocation prints a warning, not a failure, because detection is partial.
- **Linux and others**: no sandbox; the result says `proxy-only: ...`, which catches **proxy-respecting egress only**. `--no-egress-guard` turns both off and says so.
- **What it caught on real hosts (2026-12-06; result summaries in `e2e/results/ctx-e2e-2026-12-06.md`)**:
  - Codex 0.170.0 called ab.chatgpt.com, chatgpt.com, github.com and api.github.com. These are now quieted by `-c` feature overrides, and Codex passes.
  - The agy updater called a run.app host. `AGY_CLI_DISABLE_AUTO_UPDATE` turns it off; its log confirms it.
  - agy also resolves `aiplatform.googleapis.com` for a Vertex gRPC channel it opens at startup, and makes a non-loopback connect that the log reports only as a duplicate summary. Neither can be named exactly by the guard, and no switch for either was found, so **agy fails strict replay**.
  - OpenCode 2.3.0 probes local model servers on loopback ports 1234, 11434 and 8000: its built-in LM Studio, Ollama and vLLM discovery. No switch for this was found. It is **declared** as three known loopback attempts (2.3.0..2.3.0), so OpenCode passes and lists them.
  - OpenCode's own server on a random port was blocked too. The harness now starts that server on a port it reserves and allows only that port.

## Execution trace

`--trace-dir` (or `expect.trace` in a scenario) traces the run: one `e2e.trace/v1` JSONL per run, built from the model wire (proxy), the host's own JSON output (native), payloads its own hooks handed a silent recorder (hook), ctx-optimize's audit log (audit) and the runner (harness). The sources are reconciled by tool-call id.

- Every event says its `source` and `provenance`, checked both ways on every traced run.
  - Inferred-only: output transformed, image compared, tool correlated, and any subagent event attributed to the wire. One of these marked observed fails the run.
  - Observed-only: anything from native, hook or audit, plus the wire's requests, responses, calls, deliveries, images and HTTP. One of these marked inferred fails the run.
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
- **Hosts today**: claude, codex, copilot, opencode, grok (`GROK_XAI_API_BASE_URL`) and agy (`AGY_LLM_GATEWAY_URL`, Gemini wire) have adapters proven against the fake model. devin is detect-only: its login gate comes before any model call. "verified" is not a constant. It is derived from the record in `internal/e2e/host/verified.go` (host → versions proven, with the date). An installed version not in the record shows `unverified` with the reason; run it, then add the version. Why this engine and not CodeSweep VCR, OrcaReplay, Dynobox or the VS Code harness: see "Reuse-first evaluation" in the ADR.
- **A host**: implement `host.Adapter` (Detect, Prepare, RealConfigPaths; optionally `Volatile`), register it in `host.All()`. Prepare writes only inside the isolated root. Keep it `Unverified` (a `detectOnly` entry) until a run against the fake model passes.
- **A project**: give `cli.Run` an `Extra` with your scenarios, setup hooks and checks (see `internal/ctxe2e`). Nothing in the engine changes.

## Not built (on purpose)

A forward CONNECT proxy with a per-run CA (no host needs it: base URLs work; stray egress is refused by the deny proxy and, on macOS, the sandbox; see "Egress guard"), WebSocket replay (the one host that tries it falls back to SSE after a 426), and recording from a real model (refused in code; owner-gated).
