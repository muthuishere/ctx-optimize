# ADR 2026-12-06 e2e-adapter: a cross-agent E2E adapter and test runner (`ctx-e2e`), engine first, ctx-optimize scenarios second

Status: IMPLEMENTED as ONE vertical slice on branch feat/ctx-e2e-adapter (ADR written first; the 2026-12-06 task brief stands in for the owner sign-off on direction; local commits only: no push, no PR, no merge, no release). Results are under "Measured" at the end. Extended the same day under the owner's REUSE-FIRST direction: the candidates were evaluated and measured ("Reuse-first evaluation"), the engine stays as the base, and Grok and AGY were added as verified hosts. Extended again the same day with the EXECUTION TRACE (dmcp task d235e4ec): see "Execution trace".
Builds on: the research in `~/muthu/deemwarworkspace/ctx-optimize-e2e-research/` (REPORT.md, PROXY-REUSE-companion.md, poc/). This ADR does not redo that research; every "proven" below is cited to a PoC run there or to a run in this branch.

## Problem
ctx-optimize's host-facing features (hooks that shrink tool output, a routing pointer, image shrink) are only proven end to end on Claude Code and Devin, by paid or free-plan model runs (about $0.01 each, not deterministic, never in CI). Codex, Copilot CLI and OpenCode have no end-to-end tier at all, and nothing tests what a host does on a 429, a 5xx, a stalled or broken stream while a hook runs. The research proved the missing tier is cheap: the real, unmodified host binary runs against a local fake model with a dummy key (Claude, Codex, Copilot, OpenCode; about 2 to 5 s, $0), and a small Go record/replay reverse proxy replays the recorded SSE with nothing behind it.

The same need exists in Klark and Karya and other projects that drive coding agents. So the harness must be **reusable and extractable**, not wired to ctx-optimize.

## Decision
### 1. Two layers, one dependency direction
```
cmd/ctx-e2e                  thin shim -> internal/e2e/cli.Run(args, ..., ctxe2e.Registry())
internal/ctxe2e/             ctx-optimize SCENARIOS + setup hooks (install ctx-optimize into the isolated host config). Imports e2e. Nothing imports it except cmd/ctx-e2e.
internal/e2e/                the ENGINE. stdlib only. Imports NOTHING from ctx-optimize (enforced by a test that parses every import in the tree).
  tape/      cassette schema e2e.tape/v1 (JSONL, header line + exchanges), scrub, normalise
  wire/      per-protocol knowledge: Anthropic Messages + OpenAI Responses: request projection (tool results, tool names, usage), SSE builders
  sim/       scripted model: turns -> tool calls / text; tool resolver driven by the tool's own JSON schema (no per-host tool table)
  proxy/     explicit localhost base-URL reverse proxy: backend = sim | tape replay | recorder; fault layer; request log; strict miss handling
  host/      host adapters (Spec: detect, isolate, launch), isolation tripwire, process-group runner with timeout
  run/       scenario schema e2e.scenario/v1, orchestrator, assertions, metrics, report
  cli/       generic verbs: hosts, scenarios, run, matrix, tape check
```
`internal/` not `pkg/`: nothing outside this module may depend on it yet, and extraction is a **move** of `internal/e2e` + `cmd/ctx-e2e` into a new module (path rewrite only, see Extraction plan). `pkg/e2e` would invite imports before the schemas are stable.

The main binary does not link any of it (a test runs `go list -deps ./cmd/ctx-optimize` and fails on `internal/e2e`, `internal/ctxe2e`). `cmd/ctx-e2e` is a separate binary, built by `task build` beside the other two.

### 2. Traffic modes
| mode | what it is | default | upstream | egress |
|---|---|---|---|---|
| **script** | host -> localhost proxy -> in-process scripted simulator | yes | none (in process) | child gets a deny proxy in HTTP(S)_PROXY (anything proxied is refused and listed) and, on macOS, a sandbox-exec network profile (see "Review fixes": blocks all non-harness egress, logs only some of it) |
| **replay** | host -> proxy -> tape. Strict: no upstream, a request with no fixture is answered HTTP 400 with `x-should-retry: false` (so a host fails fast instead of retrying: an early build used 599 and OpenCode retried for 84 s) and is a FAILURE, an unconsumed fixture is a FAILURE, optionally the normalised tool-result text must equal the recorded one | for CI regression | none | as above |
| **record** | host -> proxy -> upstream; writes a tape | opt-in (`--record`) | **loopback only in this slice** (the simulator, i.e. a cassette generator). A non-loopback upstream is refused in code. Recording from a real model stays an owner-gated follow-up | request headers and request bodies are never stored; response headers allowlisted; bodies pass the scrub filter; the run happens in a synthetic temp repo only |
| **real** | host -> its real provider, no proxy | never by this tool | - | out of scope: the existing `e2e/*` klark runs keep this |

An optional **forward CONNECT proxy with a per-run CA** (research option B) is **not built**: the four proven hosts do not need it (base URL works), it needs CA handling and a TLS stack to be reviewed, and Devin cannot use it without an OS-trust change which is forbidden. What IS built is the safe half: a **deny-all CONNECT listener** (no TLS, no CA, no trust change) that the child is pointed at so stray hosts fail closed and are inventoried.

WebSocket: not built. The only host that tries it (Codex, GET with `Upgrade: websocket`) is answered 426 and falls back to SSE (proven in the PoC; Codex's own tests do the same). The proxy implements exactly that and logs it.

### 3. Protocol coverage
- SSE streaming for both wires: Anthropic Messages (`message_start`, `content_block_*`, `message_delta`, `message_stop`) and OpenAI Responses (`response.created`, `response.output_item.done`, `response.completed`).
- Tool calls: a script turn `{"shell": "seq 1 20000"}` is resolved against the tool list the host sent, using each tool's JSON schema (a `command` string / `command` array / `cmd` property), so a new host needs no table entry.
- **Strict tool-result assertions**: the simulator and the proxy extract every tool result the host sent back (Anthropic `tool_result`, Responses `function_call_output`, OpenAI `role:tool`), and scenarios assert on their bytes, substrings, regex, or equality with a golden file. Volatile values are normalised before comparing or storing: the run's temp root -> `${ROOT}`, UUIDs -> `${uuid_N}`, tool-call ids -> ordinals, RFC3339 timestamps -> `${ts}`.
- Fault injection (declared in the scenario, applied by the proxy to the Nth model POST, on top of any backend): `429` / `500` / `503` / `529` (with `Retry-After: 0`), `stall` (headers, then silence until the client leaves), `truncate:N` (connection cut after N bytes), `broken` (valid SSE then malformed JSON event). The result records what the host did next (retried, exit code, wall time).
- Metrics/cost: per run, requests count, tool-result bytes per call, scripted usage, **host-reported usage** (parsed from the host's own JSON output), and the host's own cost figure when it prints one. Assertions: `max_requests`, `max_tool_result_bytes`, `usage: match`, `max_cost_usd`.

### 4. Host adapters
One Go interface (`host.Adapter`): `Detect` (binary, version, status with a reason), `Prepare` (writes the isolated config, returns argv, env, and what to parse), `RealConfigPaths` (for the tripwire). Verified adapters in the first slice: **claude, codex, copilot, opencode**, each launched the way the PoC proved (research REPORT.md section 4: Claude `ANTHROPIC_BASE_URL` + `CLAUDE_CONFIG_DIR`; Codex `model_providers.mock`, `wire_api="responses"`, `CODEX_HOME`, `--dangerously-bypass-hook-trust`; Copilot `COPILOT_OFFLINE` + `COPILOT_PROVIDER_*`, `COPILOT_HOME`; OpenCode custom provider in `XDG_CONFIG_HOME`, `run --standalone`).

The other three (**devin, agy, grok**) get **capability detection only**: installed? version? any documented or observed base-URL override? The matrix says "unverified" or "blocked" with the reason, and the adapter returns a clear `ErrNotSupported` from `Prepare`. **No support is claimed until a run proves it.** For hosts without a fake-model path the fallback is the **replay-contract tier**: recorded hook payloads piped into `ctx-optimize hook` (research T1), which is a ctx-optimize scenario family, not engine; and the existing free-plan real-host run.

### 5. Isolation and safety (the hard rules, as code)
- Every run gets a fresh temp root: `home/`, `xdg/{config,data,state,cache}/`, `proj/` (a synthetic repo), host-specific dirs under it. The child environment is built from an allowlist (PATH, TMPDIR, TERM=dumb, LANG) plus the adapter's variables; nothing else from the caller is inherited. A test fails if any inherited variable name contains KEY, TOKEN, SECRET or PASSWORD.
- Dummy credential only: the only credential value ever put in a child is the literal `fake-key-not-real`. The proxy logs header NAMES and one boolean (`cred_is_dummy`); it never stores or logs a header value. If a request arrives with a credential that is not the dummy, the run FAILS and the value is not printed.
- Tripwire: before and after a run the engine hashes each adapter's real config paths (Claude settings, hooks and `~/.claude.json` by its security keys, `~/.codex/{config.toml,hooks.json,hooks}`, `~/.copilot/{hooks,config.json,mcp-config.json}`, `~/.config/opencode`, each also under the directory its env var names: `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `COPILOT_HOME`, `OPENCODE_CONFIG_DIR`, `OPENCODE_CONFIG`, `XDG_CONFIG_HOME`; `~/.karya/karya.json`, devin config) and fails the run if one changed. Same idea as `e2e/lib/guard.sh`, in Go and per adapter.
- Timeouts: every host process runs in its own process group with a hard timeout (research gap G10: Claude does not bound a stalled stream by `API_TIMEOUT_MS`) and the whole group is killed on timeout or on cancellation; the temp root is removed unless `--keep`.
- Real-host and interactive runs: only inside klark session `ctx-optimize0test` (`KLARK_SESSION` exported explicitly), never from `go test`.
- No licensed code is copied: the proxy and cassette are re-implemented from the owner's own PoC (`poc/rrproxy`) and from the design rules of VS Code CapiReplayProxy (MIT) and CodeSweep VCR (Apache-2.0), which are **design reuse only**, so no NOTICE entry is required. The agentproxy code (AGPL/commercial) was not read or copied (only the research companion's summary of it) and nothing couples to the production masking proxy.

### 6. ctx-optimize scenarios (outside the engine)
`internal/ctxe2e` registers named **setup hooks** (`ctxo.compress`, `ctxo.pointer`) that run `ctx-optimize` (the binary under test, from `--ctx-optimize` or PATH) with HOME / XDG / CLAUDE_CONFIG_DIR / CTX_OPTIMIZE_STORE all pinned inside the run's root, then ship two scenario files (embedded, JSON, versioned):
1. **compress-large-bash**: the model asks the host to run a command that prints 20,000 lines. Claude: the model-visible tool result must be the compressed preview (`Original:` pointer, under the byte ceiling) and the host's own stream shows the scripted usage. Codex / Copilot / OpenCode: main installs no post-tool compression for them, so the scenario asserts the honest current behaviour (the host's own truncation, tool result reached the model, usage matched) and is marked `expected: passthrough`; the day an adapter ships, the expectation flips in a reviewed diff.
2. **routing-pointer**: with a store present in the synthetic repo and the prompt hook installed, the first model request must contain the fixed pointer sentence (`ctx-optimize: where a .ctxoptimize store exists, use ...`). Asserts per host that the steering text actually reaches the model.
Both run against the simulator (script mode) and replay from a committed tape (replay mode) in CI.

## Rejected
- WireMock / MockServer / VCR.py / go-vcr / MSW / Polly: per the research they either patch an in-process client (a CLI is a separate process) or are JVM and clumsy for multi-turn SSE.
- mitmproxy as the harness: proven, but adds Python and CA handling to CI; its replay hashes the raw body, which carries per-run values. Kept as the optional spike tool the research used.
- Building this inside agentproxy: it rewrites traffic; a replay proxy must be byte-faithful and fail closed.
- WebSocket replay now: no host needs it once 426 forces SSE.
- Real-model recording now: needs owner approval of a key and budget; the code refuses a non-loopback upstream.

## Extraction plan
1. `internal/e2e` has zero imports from this module (test-enforced), only stdlib. `internal/e2e/cli` takes a `Registry` (named setup hooks + embedded scenario FS) so a project plugs its own scenarios in without touching the engine.
2. Extraction = `git subtree split` or copy of `internal/e2e` and `cmd/ctx-e2e` into `github.com/muthuishere/<name>`; rewrite the import prefix (one sed on `github.com/muthuishere/ctx-optimize/internal/e2e`); `internal/` stays valid inside the new module. ctx-optimize then depends on the released binary (`go install`) or vendors the module, and keeps only `internal/ctxe2e` (rewritten to import the new module).
3. Schemas are versioned strings in the first field of every file: `e2e.tape/v1`, `e2e.scenario/v1`, `e2e.config/v1`. A reader refuses an unknown major version with a clear message. Adding a field is a minor change (unknown fields ignored); changing a meaning bumps v.
4. Klark and Karya adopt it by shipping a `Registry` of their own scenarios; host adapters are shared (the point). Karya is a host the engine does not know yet: its adapter is a follow-up that needs its own verified base-URL path.
5. Extraction is gated on: two hosts' tapes replaying in CI for a month, one non-ctx-optimize consumer's scenario passing, and the owner's naming/licence call. Until then it lives here.

## CI plan
- Every PR (`task ci`, hermetic, no host binary needed): vet, gofmt, `go test ./...` including `internal/e2e/...` with a **fake host** (a re-exec of the test binary that speaks both wires) so the whole runner, proxy, tape, faults, tripwire and assertions are exercised with no real CLI; the import-direction test; the main-binary-size guard (`go list -deps`).
- `task e2e-hosts` (new name; `task e2e` is already defined twice in Taskfile.yml, research gap G9, left alone): real hosts, replay mode from committed tapes, **`$0`**, a few seconds per host. Runs in the klark `ctx-optimize0test` session locally; on a CI runner only where the host binaries are installed and pinned (`claude install <ver>`, `npm i -g @openai/codex@<ver>`, `npm i -g @github/copilot@<ver>`; OpenCode pin method unchecked) with the macOS/Linux matrix. Nightly, not per PR, until the pins are verified on a runner.
- Drift alarm: a nightly script-mode run re-records each host's request projection and diffs against the committed tape; a diff means the host changed shape.
- Real-model smoke stays in `e2e/*` (Claude haiku, Devin free plan) before a release.

## Verification
Hermetic Go tests (stdlib, `t.TempDir`, no network beyond loopback): tape round trip and scrub (a credential-shaped string is never stored; request headers never stored); wire projection for both protocols; simulator turn logic and schema-driven tool resolution; proxy replay strictness (miss -> 599 + failure, unconsumed -> failure, strict tool-result mismatch -> failure); every fault kind observed by a plain HTTP client; deny-all CONNECT listener records and refuses; isolation (env allowlist, secrets-name scan, tripwire detects a changed file); runner timeout kills a process group (a child that sleeps); import-direction and main-binary tests; scenarios parse and validate. A full fake-host run covers the happy path in script, record and replay.
Real-host runs (klark `ctx-optimize0test`, isolated temp HOME, dummy key): the four verified hosts x the two scenarios in script and replay, plus one fault cell per host where the PoC proved it. Capability matrix: a run of `ctx-e2e hosts` on this machine.

## Limits (stated)
- "Dummy key" is proven by the request log on a Mac that also has real logins; no clean container was tried.
- Interactive TUI modes were not tested against the fake model (non-interactive only).
- Strict replay depends on the match key; the key (path + tools present + number of tool results so far) is correct for one tool per turn and in-order replay, and is not enough for parallel tool calls or several identical-shape side calls with different answers.
- Codex PostToolUse output contract is only partly documented; the Codex scenario asserts current passthrough, not a Codex compression.

## Reuse-first evaluation (owner direction 2026-12-06, dmcp tasks 090c4f11 + 5b322393)

Direction: do not build a proxy/replay engine or test framework from scratch where an existing one works; pick the strongest working base (prefer Go), reuse it as a dependency/binary or vendor permissively licensed code with NOTICE, and extend only the gaps. The engine above already existed when the direction arrived, so the question became: does any candidate do the job better, measured on this machine with dummy keys and no paid calls?

Candidates were shallow-cloned into a scratch directory (never into this repo), read by five independent read-only evaluators against one rubric (licence, hosts in code vs claims, replay strictness, egress, faults, assertions, trace model, CI, reuse shape), and the deciding claims were then **measured** here.

| candidate (commit) | language, licence | hosts with real code | replay strictness | egress in replay | faults | trace/event model |
|---|---|---|---|---|---|---|
| CodeSweep VCR `codesweep-ai/vcr` (082eb23, 2026-11-01) | Go, Apache-2.0 + NOTICE | claude, codex, opencode | miss -> 400 `cassette_miss` + structural diff | **tunnels** non-blocklisted hosts | none (upstream 429/5xx deliberately not recorded) | none |
| OrcaReplay `Continuum-AI-Corp/OrcaReplay` (a9178ca, 2026-10-01) | TypeScript, Apache-2.0; trace spec CC BY 4.0 | claude validated; codex/opencode/grok-cli adapters written from READMEs (grok fixture: `harness_versions: null`) | 4-rung tolerant ladder; strict mode refuses | no deny-all; `--loose`/hybrid go live | none | **Orca Trace Format** (events.jsonl envelope, blobs, causes DAG) |
| Dynobox `dynobox/dynobox` (7db2029, 2026-12-04) | TypeScript, Apache-2.0 | claude, codex, opencode, **agy**, cursor, pi | **no model replay at all**: real authenticated accounts, real model calls | HTTP mock via mockttp MITM CA persisted at `~/.dynobox/ca.pem` | none | Transcript (turns/events), run-schema v6 |
| VS Code agent-host e2e `microsoft/vscode` (971ad2a) | TypeScript, MIT | VS Code's SDK-wrapped claude/codex/copilot providers (not the stock CLIs) | strict + unconsumed fails | cooperative only | recorded error captures only | none (AHP snapshots) |
| agrepl `Taiwrash/agrepl` (4ab694e) | Go, **no LICENSE file** (README says MIT) | none (generic MITM) | strict, first-unused | MITM CA + `InsecureSkipVerify` upstream | none | none |
| llmreplay `dmallya93/llmreplay` (79218f1) | Python, Apache-2.0 + NOTICE | claude, codex (claimed) | miss -> 409 | none | none | none; replays synthesized one-event SSE |

Measured (not read):
- **VCR, the Go candidate** (built with `go build`; its own `go test ./internal/...` passes): (a) an unrecorded request returns 400 `cassette_miss` and the process exits 4: good. (b) In **replay** mode a CONNECT through its proxy port to a loopback listener **was tunnelled** (`REACHED-TARGET`, summary "tunnelled 1"), and a CONNECT to an outside name triggered a DNS lookup: replay is not deny-all egress. (c) A cassette with an **unconsumed** step exits **0**. (d) **Its committed cassette does not replay on this machine**: real Claude Code 2.1.337 against `claude-code-fireworks` (recorded on 2.1.312) -> 6 misses, exit 1, no file written. Re-recording needs a real Fireworks key or a Pro/Max login (paid); our tapes re-record from the simulator at $0.
- **OrcaReplay's Grok adapter targets the community grok-cli**: it sets `GROK_BASE_URL`/`GROK_API_KEY`; the xAI `grok` 1.0.104 binary installed here contains **neither string** (0 occurrences) and reads `GROK_XAI_API_BASE_URL` + `XAI_API_KEY`. The adapter cannot drive this Grok.
- **Dynobox's AGY harness needs an authenticated account** (docs/cli.md, docs/ci.md) and writes into the real `~/.gemini`. It has no fake-model path. AGY's `AGY_LLM_GATEWAY_URL` gateway mode (found in the binary, not in any candidate) is what made AGY runnable at $0.
- **Devin** (no candidate covers it): with the binary's dev-provider variables pointed at a local logger, 3000.16.16 still stops at the interactive login picker; no model call is made.

Decision: **keep this engine as the base; adopt the candidates' facts and one schema; copy no code.** No candidate replays real CLIs offline with an egress guard, fault injection, strict tool-result assertions and a config tripwire, and the only Go candidate (a) cannot be imported (`internal/`), (b) leaks egress in replay, (c) passes unconsumed fixtures and (d) needs paid re-recording on every host update. A dependency would add a second proxy beside ours; a fork would mean re-adding everything in the right-hand columns. What is reused:

| reused | from | how | licence handling |
|---|---|---|---|
| AGY headless launch recipe (`--output-format stream-json --new-project --add-dir --dangerously-skip-permissions`, print timeout) | Dynobox `harnesses/antigravity.ts:204-220` | facts, re-measured on 1.5.25 | no code copied |
| "miss = 400 so SDKs do not retry" and the strict-unconsumed rule | VCR `proxy.go:622`, VS Code `capiReplayProxy.ts:481` | already the engine's behaviour; confirmed as convergent design | no code copied |
| Execution-trace envelope (seq, ts, mono_us, type, actor, causes, attrs, payload/blob refs, redacted) | Orca Trace Format v0 (`spec/orca-trace-v0.md`, schema 0.3.0) | the base of `e2e.trace/v1` (see the trace section), extended with OpenTelemetry GenAI attribute names | CC BY 4.0: attribution in the schema doc and `internal/e2e/trace` package comment; no spec text copied |
| Ideas not yet built: VCR's structural miss diff ("messages: 4 items vs 2"); llmreplay's JCS match key with parallel-tool sorting | VCR `cassette/align.go`; llmreplay `core/match.py` | follow-ups for replay diagnostics and parallel tool calls | would be Apache-2.0 + NOTICE if code is ever copied |

Extended (gaps no candidate covered), each proven by real runs here:
- **Grok** adapter: `GROK_XAI_API_BASE_URL` + dummy `XAI_API_KEY`; `/v1/api-key` stub; Chat Completions agent loop + Responses title call; usage from its `result` event.
- **AGY** adapter: `AGY_LLM_GATEWAY_URL` gateway mode; a fourth wire, **Gemini `streamGenerateContent`** (functionDeclarations, functionCall/functionResponse, usageMetadata); PTY and middle-cut normalisation; usage from its `result` event.
- Simulator: schema-driven shell resolution now covers `run_terminal_command` and `run_command` (`CommandLine`, Gemini upper-case types) and fills every other REQUIRED argument deterministically; a request offering a single non-shell tool (Grok's `session_title`) is answered by calling that tool.
- Faults now count **agent-loop requests only** (a side call offers at most one tool; measured toolsets: claude 12, codex 9, copilot 19, opencode 12, grok 25, agy 15). This corrected two earlier claims: OpenCode's and Grok's "recovers from a stall" were the stall landing on their title call; on the agent loop **both hang** like Claude, Copilot and AGY.

## Measured (2026-12-06, this machine, ctx-optimize built from this branch, every run inside klark session ctx-optimize-test)

Capability matrix (`ctx-e2e hosts`; "verified" = a run in this branch against the fake model with the dummy key passed, script and replay; since the review fixes the status is derived from the version record in `host/verified.go`, not a constant):

| host | version | status | wire | pointed at the fake model by | headless | notes |
|---|---|---|---|---|---|---|
| claude | 2.1.337 | verified | anthropic-messages | `ANTHROPIC_BASE_URL`, dummy `ANTHROPIC_API_KEY`, `CLAUDE_CONFIG_DIR` | `-p --output-format stream-json` | stalled stream is NOT bounded by the host (G10): only the harness timeout ends it |
| codex | 0.170.0 | verified | openai-responses | `[model_providers.mock]`, dummy `env_key`, `CODEX_HOME` | `exec --json ... --dangerously-bypass-hook-trust` | websocket probe answered 426 then SSE; bounds a stall itself (`stream_idle_timeout_ms=5000`); egress denied: ab.chatgpt.com, chatgpt.com, github.com, api.github.com |
| copilot | 1.0.117 | verified | anthropic-messages | `COPILOT_OFFLINE=true` + `COPILOT_PROVIDER_*`, `COPILOT_HOME` | `-p --output-format json` | no token usage in its JSON output; stalled stream not bounded |
| opencode | 2.3.0 | verified | anthropic-messages | custom provider in `XDG_CONFIG_HOME/opencode/opencode.json`, `run --standalone` | `run --format json` | one tool-less side call first; stalled agent loop not bounded; egress denied: models.opencode.ai |
| grok | 1.0.104 | verified | openai-chat (+ openai-responses title) | `GROK_XAI_API_BASE_URL` + `GROK_MODELS_BASE_URL`, dummy `XAI_API_KEY`, isolated `~/.grok` | `-p --output-format stream-json --always-approve` | checks `/v1/models` and `/v1/api-key`; two title side calls; stalled agent loop not bounded; no egress attempted |
| agy | 1.5.25 | verified | gemini-generate | `AGY_LLM_GATEWAY_URL`, dummy `AGY_LLM_GATEWAY_API_KEY`, isolated `~/.gemini` | `-p --output-format stream-json --new-project --add-dir --dangerously-skip-permissions` | stalled stream not bounded; PTY output and middle-cut preview normalised; egress denied: its auto-updater (`*.run.app`) |
| devin | 3000.16.16 | unverified | unknown | none: the login picker comes before any model call (measured) | `-p` | contract replay of its hook payloads only |

Scenarios, real hosts, **script mode: 30 of 30 pass (5 scenarios x 6 hosts)**; **replay mode (committed tapes): 12 of 12 pass, 18 skipped (the fault scenarios are script-only)**. Tapes stable: three full replays of all hosts, then 10 consecutive AGY replays after its normalisation was finished (earlier, one AGY replay in 34 differed by 5 bytes around its middle-cut marker; the marker pattern now allows carriage returns on both sides).
- compress-large-bash (a 3,000-line command, 13,892 bytes): the tool result the model received was **410 bytes for Claude** (ctx-optimize's `Original:` preview, and the audit row's `bytes_out` equals what the model saw), **10,212 for Codex, 13,932 for Copilot, 10,230 for OpenCode, 13,901 for Grok, 10,238 for AGY** (their own truncation; main has no compression adapter for them, asserted as honest passthrough).
- routing-pointer (a synthetic repo with a built store): the pointer text **reached the model on Claude (UserPromptSubmit), Codex (UserPromptSubmit) and Copilot (sessionStart)**, and is **absent on OpenCode, Grok and AGY** (no adapter), asserted.
- resilience-429 and resilience-truncate (fault on the first AGENT-LOOP request): all six hosts retry and finish. resilience-stall: **only Codex bounds a stalled stream itself** (5.5 s); **Claude, Copilot, OpenCode, Grok and AGY hang until the harness timeout kills the process group** (20 s).
- Token usage reported by the host equals a subset-sum of the scripted per-request usage: Claude, Codex, OpenCode, Grok (207/14), AGY (203/14); Copilot reports none.
- Negative controls (the same scenario without its setup hook): Claude's compress scenario FAILS (13,892 bytes, no `Original:`), and the pointer scenario FAILS on Claude, Codex and Copilot. The assertions bite.
- Isolation: every run hashed the real config paths (host configs incl. `~/.grok` and `~/.gemini`, plus the owner's real ctx-optimize config and audit log) before and after: none changed. Every model request carried the dummy key.
- Contracts (no host launched): 4 of 4 pass against the real `ctx-optimize hook post-tool`.
- Hermetic Go tests: engine, CLI, scenarios, contracts, tapes, the Gemini wire, side-call detection, the Grok/AGY shell schemas and usage parsers; fake host covers script/record/replay, every fault, the foreign-credential failure, the tripwire, the process-group kill, the env allowlist and the egress guard.

Gaps (not hidden):
1. **Devin** has no fake-model path: its login gate comes first (measured). Capability detection and hook-payload contracts only.
2. The forward CONNECT proxy with a per-run CA is **not built** (only the deny proxy plus, on macOS, the sandbox; no host needed it). Real-model recording is **refused in code**, so rebinding real tool-call ids is untested.
3. Copilot reports no token usage, so usage assertions skip it.
4. Interactive TUI mode was never run against the fake model; non-interactive only.
5. CI: `task e2e-hosts` needs the host binaries and the klark session; no hosted runner has the pinned installs, so it is local/nightly only.
6. `TestMainBinaryDoesNotLinkToolNexus` was already failing on db2e58b; the branch now carries feat/ctx-shunt's byte-identical fix.
7. Strict replay key is conversation position only: several same-shape side calls with different answers are not distinguished (llmreplay's sorted canonical key is the candidate fix). Since the trace work, a subagent conversation gets its own key (`thread=<marker>`) and the results of parallel calls are compared as a set (Claude returned them in either order across replays, measured).

## Execution trace (dmcp task d235e4ec, 2026-12-06)

**Ask.** A comprehensive, observable execution trace of each run, not just the HTTP cassette: which agent/model called which tool or subagent, in what order, hook decisions, image handling, compression and token savings. Reuse existing schemas; multiple instrumentation sources reconciled by correlation ids; never report an inferred event as observed; per-host coverage matrix; JSONL + human timeline/tree + test assertions; deterministic replay; no real credentials, private images, hidden reasoning or production prompts.

**Reused, not invented.**
- Envelope after the **Orca Trace Format v0** (OrcaReplay, CC BY 4.0, attributed in `internal/e2e/trace/trace.go`; no spec text or code copied): dense `seq`, wall `ts` plus monotonic `mono_us`, `type`, `actor`, a `causes` DAG, payloads described by size and hash, and a `redacted` list that names what was removed, never the material.
- Attribute names from the **OpenTelemetry GenAI semantic conventions**: `gen_ai.operation.name`, `gen_ai.request.model`, `gen_ai.provider.name`, `gen_ai.usage.input_tokens`/`output_tokens`, `gen_ai.tool.call.id`, `gen_ai.tool.name`.
- Span ids in the W3C/OTel style: one span per tool call, model turn and agent. The ids are deterministic hashes of the correlation key, so the same run gives the same tree.
- Each host's **own** structured output and **own** hook system, unmodified: Claude stream-json and settings.json hooks; Codex `exec --json` and `hooks.json`; Copilot `--output-format json` and `hooks/*.json` (its own format); OpenCode `run --format json`; Grok stream-json and `~/.grok/hooks/*.json`; AGY stream-json.
- ctx-optimize's own audit rows (`compress.ndjson`) as the project source.

**Built (only the gaps).** Package `internal/e2e/trace`, stdlib only. Inside the engine boundary it imports proxy, tape and wire; nothing from ctx-optimize.

- **Envelope `e2e.trace/v1`.**
  - The header line carries run_id, trace_id, scenario, host and version, the mode, `model_mode: mock` (always), the sources and the attribution.
  - Each event carries:
    - `seq`, `event_id`, `ts`, `mono_us`, `type`, `actor`;
    - `source` (proxy | native | hook | audit | harness) and `provenance` (observed | inferred);
    - `trace_id`, `span_id`, `parent_span_id`, `session_id`, `causes`;
    - `agent`: id, name, role (main or subagent), parent_tool_call_id, requested type and model, actual model;
    - `model`, `provider`, `tool_call_id`, `tool`, `tool_kind` (shell, read, edit, write, search, web, mcp, skill, subagent, other);
    - `status`, `decision`, `duration_ms`, `attrs`;
    - `input` and `output` payloads: bytes, sha256, a 240-byte normalised preview, truncated flag, media type, dimensions;
    - `redacted`.
  - Credential-shaped text is never previewed: it is hashed and sized only, and the `redacted` list says so.
  - Thinking and reasoning blocks are never read.
  - An event from a source with no clock (Codex, AGY output) is placed after the timed events in its own order, and `attrs.e2e.time` says so. It is never given an invented time.
- **Sources.**
  - `FromProxy` (the model wire) records:
    - every model request and response: usage marked "scripted by the mock (exact)", fault, side call, the subagent thread;
    - every call the model asked for: id, name, arguments, parallel index and width;
    - every tool result the host sent back: exact bytes, hash, preview;
    - every image: media type, dimensions, bytes, sha256, token estimate as width × height / 750, marked as an estimate;
    - non-model HTTP.

    Wires without call ids (Gemini) match a result to the oldest undelivered call, marked `e2e.call_id_by_order`.
  - `Native` covers six parsers.
  - `FromHooks` reads the payloads a silent recorder hook stored. The recorder prints nothing, so it never changes a decision. It covers Claude-format and Copilot payloads, and is installed beside any existing hooks, inside the isolated root only.
  - `FromHarness` records the process lifecycle, exit, timeout, denied egress and the tripwire.
  - The registry's `TraceSource` adds project events (ctx-optimize: `compress.decision` from the audit log).
- **Reconcile** adds INFERRED events only, each with `e2e.inferred_from`:
  - `tool.correlated`: the same call id was seen in several sources.
  - `tool.output.transformed`: the raw output a PostToolUse hook saw against the bytes the model received, with bytes saved and an estimate of tokens saved as bytes / 4.
  - `image.compare`: the registered synthetic fixture against what reached the model.
  - `subagent.start` (inferred): a proxy conversation with a scripted thread marker, tied to the subagent call whose arguments carry the marker.
  - A subagent that a hook names only by its own id is tied to the call whose raw result names that id (`e2e.parent_inferred_from`).

  The assertions fail any reconcile-only type that is marked observed.
- **Views.** `<scenario>.<host>.trace.jsonl`, `.timeline.txt` (one line per event) and `.tree.txt` (agent → model turns and tool calls → the subagent under the call that spawned it). Commands: `ctx-e2e trace show|tree FILE` and `ctx-e2e trace coverage [--unsupported host=why] FILE...`.
- **Assertions.** `expect.trace` in a scenario turns tracing on:
  - `require` (min/max counts), `forbid`, and `sequence` (ordered subsequence);
  - `sources`: which sources must contribute;
  - `no_unexpected_tools`: every tool a host source reports executing carries the id of a call the model asked for. Hosts without ids are checked by count per kind. Every requested non-side call must reach the model back.

  A match filters on type (with a prefix wildcard), source, provenance, tool, tool_kind, agent role and name, has_parent, status, decision, media_type, contains, min and max bytes, and attributes.
- **Deterministic tool and image scenarios.**
  - `ToolStep.kind` resolves a host-neutral step (read, subagent, ...) to the host's own tool from the schema it offered (enums fill with their first value).
  - `parallel` steps put several calls in one turn.
  - `threads` script a subagent's own conversation.
  - `${PROJ}`/`${ROOT}` expand.
  - The synthetic fixtures are a 96×64 gradient PNG (172 bytes, generated in code) and a text file.
  - Tapes now carry the calls (id, name, normalised arguments), so a replayed trace names the same tools as the recorded one. New volatile patterns: Claude's async agent id and project slug, OpenCode's session id, Codex's "Original token count".

**Scenarios added.**

| scenario | what it shows |
|---|---|
| `trace-tools` | three shell calls (the third fails) in order, every source |
| `trace-parallel` | two calls in one turn |
| `trace-subagent` | main → subagent → its own shell call, with ancestry |
| `trace-image` | the host's read tool on the PNG |

### Measured (real hosts, ctx-optimize-test, dummy keys, mock model)

- **Script mode: 54 of 54 pass** (9 scenarios × 6 hosts).
- **Replay (committed tapes, strict): 36 of 36 pass, 18 skipped** (script-only fault scenarios). It held over three consecutive full replays before the final round, and again in the final round.
- The trace scenarios' tapes (24) were recorded from the simulator. The Codex tapes of the two older scenarios were re-recorded because the new Codex normaliser changed their text.
- Coverage matrix: `docs/e2e-trace-coverage.md` (generated by `ctx-e2e trace coverage`).

Hook payloads observed:

| host | hook payloads |
|---|---|
| claude | session_start, user_prompt, pre_tool, post_tool, post_tool_failure, subagent start/end, stop, session_end |
| codex | session_start, user_prompt, pre_tool, post_tool, stop |
| copilot | sessionStart, userPromptSubmitted, preToolUse, postToolUse, sessionEnd |
| grok | session_start, user_prompt, pre_tool, post_tool, subagent start/end, stop |
| opencode | none (JS plugins, not command hooks; not wired) |
| agy | none (no headless command-hook system found) |

Findings the trace surfaced:

- **Subagents.**
  - **Claude 2.1.337 and OpenCode 2.3.0 run subagents asynchronously.** The spawning call returns at once ("Async agent launched successfully" or "The subagent is working in the background"), and the main agent's next request goes out before the subagent's first. Claude hands the subagent's answer back to the main agent as a new user prompt (a second UserPromptSubmit, 743 bytes). OpenCode sends it as a later main request.
  - **Copilot**: `task` with the first `agent_type` enum. Ancestry is observed natively (`subagent.started` carries the parent toolCallId).
  - **Grok**: `spawn_subagent`. The subagent hooks fire, but their payload names no parent; the tie to the spawning call is inferred from the proxy.
  - **Codex 0.170.0** offers `multi_agent_v1` in exec mode, but it answers "unsupported call".
  - **AGY 1.5.25** `invoke_subagent` needs a subagent the project defined (`define_subagent`). Both limits are asserted as observed, so a host change flips the test.
- **Images.** The PNG reached the model **unchanged** on Claude (`Read`), Codex (`view_image`), OpenCode and Grok: image/png, 96×64, 172 bytes, same sha256 as the fixture, about 8 tokens by the estimate. Two hosts never delivered it:
  - **Copilot drops it**: "image input is unavailable for the current model", for the mock model name.
  - **AGY's `read_file` answers a PNG with a text line**: "Showing binary file of type image/png".

  Both are asserted (`forbid image.delivered`).
- **Compression.** On Claude, compress-large-bash shows the audit row (observed, source audit: 13,892 → 411 bytes, outcome compressed). It also shows the inferred `tool.output.transformed`: the PostToolUse raw output was 13,892 bytes, the model received 410, so 13,482 bytes were saved, about 3,370 tokens by the bytes/4 estimate. The two independent sources agree within the host's 1-byte framing.
- **Tool errors.** The failing `ls` is an error natively only on Claude (`is_error` and `PostToolUseFailure`) and Codex (exit_code 1). Copilot, OpenCode, Grok and AGY report it as a completed call whose output carries the error text.
- **Parallel calls.** All six hosts executed both calls of one turn and returned both results. Claude returned them in either order across runs.
- **Usage and cost.**
  - Host-reported usage is native on Claude, Codex, OpenCode, Grok and AGY. Copilot reports none; the proxy's scripted usage covers it.
  - Cost: only Claude (an estimate from its own price table, labelled as such) and OpenCode (0 for the mock) report one.

**Coverage summary** (full table in `docs/e2e-trace-coverage.md`):

- **Observed on every verified host:** model request and response, parallel calls, faults, tool calls and their results.
- **Observed from three sources, hook + native + proxy:** tool ids on Claude and Grok. Claude also has subagents from all three sources.
- **Unsupported, with the reason measured per host:** hooks on OpenCode and AGY; cost on Codex, Copilot, Grok and AGY; subagents on Codex and AGY.
- **Devin:** every row is unsupported. Its login gate comes before any model call.

**Hermetic tests.**
- `internal/e2e/trace`: ordering and linking; unknown-time placement; bounded, normalised payloads with credentials withheld; the JSONL round trip; FromProxy, including correlation by order without ids; all six native parsers (and that hidden reasoning never enters a trace); hook payloads in both formats; reconcile inferences and the honesty check; hook-subagent ancestry; assertions; coverage and matrix.
- `run`: a traced fake-host run in script, record and strict replay, where the replayed trace names the same tools; a failing trace assertion fails the run; tracing is opt-in.
- `sim`: kind resolution from schemas; parallel, threads and vars.
- `host`: trace hooks merge beside existing hooks, inside the root only.
- `cli`: `trace show|tree|coverage`.
- Scenario validation for parallel, threads and tool kind.

**Trace gaps (not hidden).**
1. **Native timestamps.** Codex and AGY output carries no timestamps, so their native events are ordered among themselves but not interleaved with the proxy by time.
2. **Call ids.** Codex native items carry item ids, not the model's call ids, so Codex native tool events are correlated by count, not by id.
3. **Subagent ancestry.** A subagent's own model requests are attributed by a scripted thread marker in its first user message. That works for scripted runs; a real-model run would need the host's own subagent ids (Claude, Copilot) instead.
4. **OpenTelemetry export.** Claude, Grok and AGY have OTel environment variables. No OTel export is collected: there is no collector, and the proxy, native output and hooks already cover the rows.
5. **Not exercised by any scenario:** MCP servers, skills and file-edit tools. The envelope and `tool_kind` support them.
6. **Images.** Image transformations (resize, OCR) by ctx-optimize are not exercised, because image compression ships dark. The `image.compare` path is in place.
7. **Retries and cancels.** Tool retries and cancels are not scripted. Model-level retries are visible as fault plus repeated request in the resilience traces.

## Review fixes (2026-12-06, after the coordinator's BLOCK)

1. **This ADR.** Since d0db29e it held a pasted compressed-read preview: line-number prefixes, truncation marks and a real home path. It was rebuilt from 9eebcb7, and the later sections were re-applied as real text. Every file the branch touches was then grepped for the compressed-read header, line-number prefixes and the truncation mark: none remain.
2. **Egress in strict replay** (`run/run.go`, `host/sandbox*.go`).
   - What fails a strict replay:
     - a proxied attempt (the deny proxy's list);
     - a sandbox denial read back from the unified log;
     - a deny proxy that does not start;
     - a sandbox log that cannot be read.
   - **macOS.** The host runs under `sandbox-exec`. The profile denies network-outbound except loopback ports the harness owns: the model listener, the deny proxy, and a port an adapter reserves for a server the host starts itself (`Launch.LoopbackPorts`). It also denies the `mDNSResponder` socket, so DNS fails. Each denial carries a per-run tag. After the run a tagged canary denial is triggered, and the log is polled until the canary shows, so every denial logged before it has been flushed.
   - **Measured.** Blocking is total. Proven in-process with Go, and in child processes with curl `--noproxy`, nc and a DNS lookup. A foreign loopback listener got 0 connections. Detection is partial:
     - macOS logged the denials of curl, nc, python3, agy and opencode, but never those of the Go test probe;
     - `(with report)` on a deny does not compile, and `(with send-signal ...)` never fired;
     - a host repeating the same probe was logged in some runs and not in others (4 of 12 opencode/agy cells).
     So the ADR and docs claim "everything blocked, some of it reported", never deny-all detection.
   - **Linux and others.** The guard is `proxy-only` (proxy-respecting egress only), and the result says so.
   - **Tests** (`run/egress_test.go`, fake host):
     - a proxied CONNECT fails the run;
     - curl `--noproxy`, a raw nc dial and a DNS lookup fail it, each named;
     - the Go `noproxy`, raw-dial and DNS probes are asserted blocked, and the foreign listener sees nothing;
     - a deny proxy that cannot start fails the run;
     - proxy-only is said.
3. **Coverage and status.**
   - `trace/coverage.go` no longer counts the harness's `image.fixture` as "image", or the process lifecycle as "lifecycle"; both now sit in a separate "process" row. A decision needs a tool, or a pre-tool or permission hook.
   - Copilot and AGY image, and OpenCode lifecycle, are now `unsupported` with the measured reason.
   - `Status: Verified` is derived. `host/verified.go` records the proven versions, and the installed version must be one of them; otherwise the status is `unverified` with the reason.
4. **Tripwire.**
   - Claude: `~/.claude.json` (keyed: only hooks, MCP servers, env, permissions and per-project MCP, hooks and tools, because a live session rewrites the rest), settings.local.json and the hooks dirs, under both `~/.claude` and `CLAUDE_CONFIG_DIR`.
   - Codex, Copilot and OpenCode honour `CODEX_HOME`, `COPILOT_HOME`, `OPENCODE_CONFIG_DIR`, `OPENCODE_CONFIG` and `XDG_CONFIG_HOME`.
5. **Provenance is checked both ways** (`trace.MustProvenance`, run on every traced run, with or without `expect.trace`).
   - Inferred-only, failing if marked observed: output transformed, image compared, tool correlated, and any `subagent.*` from the proxy.
   - Observed-only, failing if marked inferred: anything from native, hook or audit, and the wire's requests, responses, calls, deliveries, images and HTTP, plus the harness's process, fixture and denial events.
6. **The env test asserts.** The fake host prints its environment names and any value carrying the caller's secrets into `host.stdout`. The test fails if `MY_SECRET_TOKEN` is among the names, if a "should-not-leak" value appears anywhere, or if `HOME` is outside the run root.

**Real hosts under the guard** (klark session ctx-optimize0test, macOS sandbox + proxy, dummy keys, $0; result summaries: `e2e/results/ctx-e2e-2026-12-06.md`):

- **Strict replay: 28 of 36 cells pass.** Claude, Codex, Copilot and Grok pass 6 of 6.
- **The 8 failures are true positives**, egress the guard caught and blocked:
  - OpenCode 2.3.0 probes 127.0.0.1 on ports 1234, 11434 and 8000. This is its built-in LM Studio and Ollama discovery; `enabled_providers` does not stop it.
  - AGY 1.5.25 resolves `aiplatform.googleapis.com` (DNS) for a Vertex gRPC channel it opens at startup. The name comes from its own gRPC log; `GODEBUG=netdns=go` turned the denial into port 53.
  - No switch was found for either.
- **Quieted by measured switches:**
  - Codex: `-c` overrides for analytics, feedback, apps, plugins, remote_plugin, plugin_sharing, in_app_updates, tool_suggest, skill_mcp_dependency_install and api_key_model_discovery. Before them it called ab.chatgpt.com, chatgpt.com, github.com and api.github.com.
  - AGY: `AGY_CLI_DISABLE_AUTO_UPDATE=true`. Its updater had called a run.app host; its log confirms the switch.
  - OpenCode: its own server now runs on a harness-reserved port, with a per-run password, instead of `run --standalone`'s random port.
- **Script mode with `--trace-dir`: 53 of 54 pass.** The one failure, copilot resilience-truncate (no model request within 20 s), passed 3 of 3 on re-run. The coverage doc was regenerated from this run.
- **Decided since:** see "Known egress declarations" below.

## Known egress declarations (2026-12-06, coordinator decision)

Decision: declare a host's measured, blocked attempts narrowly instead of leaving the host red. Implemented as `host.KnownEgress` (per adapter, `KnownEgresser`), `run/knownegress.go` (the verdict and the cross-run warning) and the sandbox profile change below.

- **What a declaration is**: kind + exact target + reason + `[MinVersion, MaxVersion]` inclusive. `Validate` rejects wildcards, port ranges, a missing reason or range, an inverted range, and every kind whose destination the guard cannot see.
- **What the guard can see, measured**:
  - the deny proxy: the exact `host:port`;
  - the macOS sandbox log: the process and `remote:*:PORT` (the address is hidden), the resolver socket for DNS (no name), and for a repeat only "N duplicate report for ..." with no target at all.
  - To make loopback exact, the profile now denies loopback with its own message (`TAG loopback`) and DNS with `TAG dns`. Last match wins, so the harness's allowed ports still pass, as tested.
  - So only `proxy host:port` and `loopback localhost:PORT` can be declared.
  - A non-loopback connect is `remote *:PORT`, a lookup is `dns (name not visible)`, and a duplicate-only summary is `(not logged)`. None of these match a declaration, so each always fails.
  - This falls short of "host:port or DNS name" for remote and DNS: the guard cannot name them, so they are not declarable at all, rather than declarable by a pattern.
- **Verdict in strict replay**:
  - **Pass**, listing each one: every attempt is declared, in range and blocked. An attempt is only seen because it was refused or denied, so a matched one was blocked.
  - **Fail** on:
    - an undeclared attempt;
    - a declaration whose range does not cover the installed version (including an unknown version);
    - a declaration of a kind this run's guard cannot block (loopback without the sandbox, proxy without the deny proxy), because it would get through;
    - an invalid declaration. This one fails in EVERY mode, script included, because a bad declaration is a code defect, not a run outcome.
  - **Warn** (stderr; not a failure): a declaration that applied to a host's runs in one invocation but none of them saw it.
- **Where it shows**:
  - `egress_known`, `egress_summary` ("N known attempt(s) blocked") and `egress_declared` in the result;
  - the PASS line lists them;
  - in the trace, `net.egress.denied` carries `e2e.egress.known` and `e2e.egress.reason`.
- **Declared today**: OpenCode `loopback localhost:1234`, `localhost:11434` and `localhost:8000`, all for 2.3.0..2.3.0. These are its built-in LM Studio, Ollama and vLLM discovery; the origins are literals in the binary, and no setting stops them.
- **Not declarable, so it fails**: AGY 1.5.25. It makes a DNS lookup (`aiplatform.googleapis.com` per its own gRPC log; the guard sees no name), plus a non-loopback connect that this run's log only summarised as a duplicate.
- **Also fixed: the tripwire.** A hermetic run test tripped on the real `~/.claude.json`, because a live session had opened a new directory and added a project entry with empty defaults (`allowedTools: []`, `mcpServers: {}`). Empty values (null, "", false, [], {}) no longer count; a non-empty hook or MCP server still trips it, as tested.

**Strict replay re-run** (klark session ctx-optimize0test, sandbox+proxy, dummy keys, $0; `e2e/results/ctx-e2e-2026-12-06-replay-strict-1f24c06.json`):
- **30 of 36 cells pass.** Claude, Codex, Copilot, Grok and OpenCode pass 6 of 6.
- OpenCode listed "3 known attempt(s) blocked" in 2 cells and nothing in the other 4 (partial detection). Every declaration was seen at least once, so no warning was printed.
- AGY fails 6 of 6 with `dns (name not visible)` and `remote (not logged)`.
