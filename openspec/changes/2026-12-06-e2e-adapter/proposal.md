Original: /Users/muthuishere/ctxoptimize/artifacts/ab7a09aaa983440c.txt
Read specific lines: ctx-optimize read-lines /Users/muthuishere/ctxoptimize/artifacts/ab7a09aaa983440c.txt --from 5 --to 5
1 | # ADR 2026-12-06 e2e-adapter: a cross-agent E2E adapter and test runner (`ctx-e2e`), engine first, ctx-optimize scenarios second
2 | 
3 | Status: IMPLEMENTED as ONE vertical slice on branch feat/ctx-e2e-adapter (ADR written first; the 2026-12-06 task brief stands in for the owner sign-off on direction; local commits only: no push, no PR, no merge, no release). Results are under "Measured" at the end. Extended the same day under the owner's REUSE-FIRST direction: the candidates were evaluated and measured ("Reuse-first evaluation"), the engine stays as the base, and Grok and AGY were added as verified hosts.
4 | Builds on: the research in `~/muthu/deemwarworkspace/ctx-optimize-e2e-research/` (REPORT.md, PROXY-REUSE-companion.md, poc/). This ADR does not redo that research; every "proven" below is cited to a PoC run there or to a run in this branch.
...
6 | ## Problem
7 | ctx-optimize's host-facing features (hooks that shrink tool output, a routing pointer, image shrink) are only proven end to end on Claude Code and Devin, by paid or free-plan model runs (about $0.01 each, not deterministic, never in CI). Codex, Copilot CLI and OpenCode have no end-to-end tier at all, and nothing tests what a host does on a 429, a 5xx, a stalled or broken stream while a hook runs. …
...
9 | The same need exists in Klark and Karya and other projects that drive coding agents. So the harness must be **reusable and extractable**, not wired to ctx-optimize.
...
11 | ## Decision
12 | ### 1. Two layers, one dependency direction
...
14 | cmd/ctx-e2e                  thin shim -> internal/e2e/cli.Run(args, ..., ctxe2e.Registry())
15 | internal/ctxe2e/             ctx-optimize SCENARIOS + setup hooks (install ctx-optimize into the isolated host config). Imports e2e. Nothing imports it except cmd/ctx-e2e.
16 | internal/e2e/                the ENGINE. stdlib only. Imports NOTHING from ctx-optimize (enforced by a test that parses every import in the tree).
17 |   tape/      cassette schema e2e.tape/v1 (JSONL, header line + exchanges), scrub, normalise
18 |   wire/      per-protocol knowledge: Anthropic Messages + OpenAI Responses: request projection (tool results, tool names, usage), SSE builders
19 |   sim/       scripted model: turns -> tool calls / text; tool resolver driven by the tool's own JSON schema (no per-host tool table)
20 |   proxy/     explicit localhost base-URL reverse proxy: backend = sim | tape replay | recorder; fault layer; request log; strict miss handling
21 |   host/      host adapters (Spec: detect, isolate, launch), isolation tripwire, process-group runner with timeout
22 |   run/       scenario schema e2e.scenario/v1, orchestrator, assertions, metrics, report
23 |   cli/       generic verbs: hosts, scenarios, run, matrix, tape check
24 | ```
25 | `internal/` not `pkg/`: nothing outside this module may depend on it yet, and extraction is a **move** of `internal/e2e` + `cmd/ctx-e2e` into a new module (path rewrite only, see Extraction plan). `pkg/e2e` would invite imports before the schemas are stable.
...
27 | The main binary does not link any of it (a test runs `go list -deps ./cmd/ctx-optimize` and fails on `internal/e2e`, `internal/ctxe2e`). `cmd/ctx-e2e` is a separate binary, built by `task build` beside the other two.
...
29 | ### 2. Traffic modes
30 | | mode | what it is | default | upstream | egress |
31 | |---|---|---|---|---|
32 | | **script** | host -> localhost proxy -> in-process scripted simulator | yes | none (in process) | child gets a deny-all CONNECT proxy in HTTP(S)_PROXY; anything not loopback is refused and listed |
33 | | **replay** | host -> proxy -> tape. Strict: no upstream, a request with no fixture is answered HTTP 400 with `x-should-retry: false` (so a host fails fast instead of retrying: an early build used 599 and OpenCode retried for 84 s) and is a FAILURE, an unconsumed fixture is a FAILURE, optionally the normalised tool-result text must equal the recorded one | for CI regression | none | as above |
34 | | **record** | host -> proxy -> upstream; writes a tape | opt-in (`--record`) | **loopback only in this slice** (the simulator, i.e. a cassette generator). A non-loopback upstream is refused in code. Recording from a real model stays an owner-gated follow-up | request headers and request bodies are never stored; response headers allowlisted; bodies pass the scrub filter; the run happens in a synth…
35 | | **real** | host -> its real provider, no proxy | never by this tool | - | out of scope: the existing `e2e/*` klark runs keep this |
36 | 
37 | An optional **forward CONNECT proxy with a per-run CA** (research option B) is **not built**: the four proven hosts do not need it (base URL works), it needs CA handling and a TLS stack to be reviewed, and Devin cannot use it without an OS-trust change which is forbidden. What IS built is the safe half: a **deny-all CONNECT listener** (no TLS, no CA, no trust change) that the child is pointed at s…
38 | 
39 | WebSocket: not built. The only host that tries it (Codex, GET with `Upgrade: websocket`) is answered 426 and falls back to SSE (proven in the PoC; Codex's own tests do the same). The proxy implements exactly that and logs it.
40 | 
41 | ### 3. Protocol coverage
42 | - SSE streaming for both wires: Anthropic Messages (`message_start`, `content_block_*`, `message_delta`, `message_stop`) and OpenAI Responses (`response.created`, `response.output_item.done`, `response.completed`).
43 | - Tool calls: a script turn `{"shell": "seq 1 20000"}` is resolved against the tool list the host sent, using each tool's JSON schema (a `command` string / `command` array / `cmd` property), so a new host needs no table entry.
44 | - **Strict tool-result assertions**: the simulator and the proxy extract every tool result the host sent back (Anthropic `tool_result`, Responses `function_call_output`, OpenAI `role:tool`), and scenarios assert on their bytes, substrings, regex, or equality with a golden file. Volatile values are normalised before comparing or storing: the run's temp root -> `${ROOT}`, UUIDs -> `${uuid_N}`, tool-…
45 | - Fault injection (declared in the scenario, applied by the proxy to the Nth model POST, on top of any backend): `429` / `500` / `503` / `529` (with `Retry-After: 0`), `stall` (headers, then silence until the client leaves), `truncate:N` (connection cut after N bytes), `broken` (valid SSE then malformed JSON event). The result records what the host did next (retried, exit code, wall time).
46 | - Metrics/cost: per run, requests count, tool-result bytes per call, scripted usage, **host-reported usage** (parsed from the host's own JSON output), and the host's own cost figure when it prints one. Assertions: `max_requests`, `max_tool_result_bytes`, `usage: match`, `max_cost_usd`.
47 | 
48 | ### 4. Host adapters
49 | One Go interface (`host.Adapter`): `Detect` (binary, version, status with a reason), `Prepare` (writes the isolated config, returns argv, env, and what to parse), `RealConfigPaths` (for the tripwire). Verified adapters in the first slice: **claude, codex, copilot, opencode**, each launched the way the PoC proved (research REPORT.md section 4: Claude `ANTHROPIC_BASE_URL` + `CLAUDE_CONFIG_DIR`; Code…
...
51 | The other three (**devin, agy, grok**) get **capability detection only**: installed? version? any documented or observed base-URL override? The matrix says "unverified" or "blocked" with the reason, and the adapter returns a clear `ErrNotSupported` from `Prepare`. **No support is claimed until a run proves it.** For hosts without a fake-model path the fallback is the **replay-contract tier**: reco…
...
53 | ### 5. Isolation and safety (the hard rules, as code)
54 | - Every run gets a fresh temp root: `home/`, `xdg/{config,data,state,cache}/`, `proj/` (a synthetic repo), host-specific dirs under it. The child environment is built from an allowlist (PATH, TMPDIR, TERM=dumb, LANG) plus the adapter's variables; nothing else from the caller is inherited. A test fails if any inherited variable name contains KEY, TOKEN, SECRET or PASSWORD.
55 | - Dummy credential only: the only credential value ever put in a child is the literal `fake-key-not-real`. The proxy logs header NAMES and one boolean (`cred_is_dummy`); it never stores or logs a header value. If a request arrives with a credential that is not the dummy, the run FAILS and the value is not printed.
56 | - Tripwire: before and after a run the engine hashes each adapter's real config paths (Claude settings, `~/.codex/{config.toml,hooks.json}`, `~/.copilot/hooks`, `~/.config/opencode`, `~/.karya/karya.json`, devin config) and fails the run if one changed. Same idea as `e2e/lib/guard.sh`, in Go and per adapter.
57 | - Timeouts: every host process runs in its own process group with a hard timeout (research gap G10: Claude does not bound a stalled stream by `API_TIMEOUT_MS`) and the whole group is killed on timeout or on cancellation; the temp root is removed unless `--keep`.
58 | - Real-host and interactive runs: only inside klark session `ctx-optimize-test` (`KLARK_SESSION` exported explicitly), never from `go test`.
59 | - No licensed code is copied: the proxy and cassette are re-implemented from the owner's own PoC (`poc/rrproxy`) and from the design rules of VS Code CapiReplayProxy (MIT) and CodeSweep VCR (Apache-2.0), which are **design reuse only**, so no NOTICE entry is required. The agentproxy code (AGPL/commercial) was not read or copied (only the research companion's summary of it) and nothing couples to t…
60 | 
61 | ### 6. ctx-optimize scenarios (outside the engine)
62 | `internal/ctxe2e` registers named **setup hooks** (`ctxo.compress`, `ctxo.pointer`) that run `ctx-optimize` (the binary under test, from `--ctx-optimize` or PATH) with HOME / XDG / CLAUDE_CONFIG_DIR / CTX_OPTIMIZE_STORE all pinned inside the run's root, then ship two scenario files (embedded, JSON, versioned):
63 | 1. **compress-large-bash**: the model asks the host to run a command that prints 20,000 lines. Claude: the model-visible tool result must be the compressed preview (`Original:` pointer, under the byte ceiling) and the host's own stream shows the scripted usage. Codex / Copilot / OpenCode: main installs no post-tool compression for them, so the scenario asserts the honest current behaviour (the hos…
64 | 2. **routing-pointer**: with a store present in the synthetic repo and the prompt hook installed, the first model request must contain the fixed pointer sentence (`ctx-optimize: where a .ctxoptimize store exists, use ...`). Asserts per host that the steering text actually reaches the model.
65 | Both run against the simulator (script mode) and replay from a committed tape (replay mode) in CI.
...
67 | ## Rejected
68 | - WireMock / MockServer / VCR.py / go-vcr / MSW / Polly: per the research they either patch an in-process client (a CLI is a separate process) or are JVM and clumsy for multi-turn SSE.
69 | - mitmproxy as the harness: proven, but adds Python and CA handling to CI; its replay hashes the raw body, which carries per-run values. Kept as the optional spike tool the research used.
70 | - Building this inside agentproxy: it rewrites traffic; a replay proxy must be byte-faithful and fail closed.
71 | - WebSocket replay now: no host needs it once 426 forces SSE.
72 | - Real-model recording now: needs owner approval of a key and budget; the code refuses a non-loopback upstream.
73 | 
74 | ## Extraction plan
75 | 1. `internal/e2e` has zero imports from this module (test-enforced), only stdlib. `internal/e2e/cli` takes a `Registry` (named setup hooks + embedded scenario FS) so a project plugs its own scenarios in without touching the engine.
76 | 2. Extraction = `git subtree split` or copy of `internal/e2e` and `cmd/ctx-e2e` into `github.com/muthuishere/<name>`; rewrite the import prefix (one sed on `github.com/muthuishere/ctx-optimize/internal/e2e`); `internal/` stays valid inside the new module. ctx-optimize then depends on the released binary (`go install`) or vendors the module, and keeps only `internal/ctxe2e` (rewritten to import the…
77 | 3. Schemas are versioned strings in the first field of every file: `e2e.tape/v1`, `e2e.scenario/v1`, `e2e.config/v1`. A reader refuses an unknown major version with a clear message. Adding a field is a minor change (unknown fields ignored); changing a meaning bumps v.
78 | 4. Klark and Karya adopt it by shipping a `Registry` of their own scenarios; host adapters are shared (the point). Karya is a host the engine does not know yet: its adapter is a follow-up that needs its own verified base-URL path.
79 | 5. Extraction is gated on: two hosts' tapes replaying in CI for a month, one non-ctx-optimize consumer's scenario passing, and the owner's naming/licence call. Until then it lives here.
...
81 | ## CI plan
82 | - Every PR (`task ci`, hermetic, no host binary needed): vet, gofmt, `go test ./...` including `internal/e2e/...` with a **fake host** (a re-exec of the test binary that speaks both wires) so the whole runner, proxy, tape, faults, tripwire and assertions are exercised with no real CLI; the import-direction test; the main-binary-size guard (`go list -deps`).
83 | - `task e2e-hosts` (new name; `task e2e` is already defined twice in Taskfile.yml, research gap G9, left alone): real hosts, replay mode from committed tapes, **`$0`**, a few seconds per host. Runs in the klark `ctx-optimize-test` session locally; on a CI runner only where the host binaries are installed and pinned (`claude install <ver>`, `npm i -g @openai/codex@<ver>`, `npm i -g @github/copilot@…
84 | - Drift alarm: a nightly script-mode run re-records each host's request projection and diffs against the committed tape; a diff means the host changed shape.
85 | - Real-model smoke stays in `e2e/*` (Claude haiku, Devin free plan) before a release.
86 | 
87 | ## Verification
88 | Hermetic Go tests (stdlib, `t.TempDir`, no network beyond loopback): tape round trip and scrub (a credential-shaped string is never stored; request headers never stored); wire projection for both protocols; simulator turn logic and schema-driven tool resolution; proxy replay strictness (miss -> 599 + failure, unconsumed -> failure, strict tool-result mismatch -> failure); every fault kind observed…
89 | Real-host runs (klark `ctx-optimize-test`, isolated temp HOME, dummy key): the four verified hosts x the two scenarios in script and replay, plus one fault cell per host where the PoC proved it. Capability matrix: a run of `ctx-e2e hosts` on this machine.
90 | 
91 | ## Limits (stated)
92 | - "Dummy key" is proven by the request log on a Mac that also has real logins; no clean container was tried.
93 | - Interactive TUI modes were not tested against the fake model (non-interactive only).
94 | - Strict replay depends on the match key; the key (path + tools present + number of tool results so far) is correct for one tool per turn and in-order replay, and is not enough for parallel tool calls or several identical-shape side calls with different answers.
95 | - Codex PostToolUse output contract is only partly documented; the Codex scenario asserts current passthrough, not a Codex compression.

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

Decision: **keep this engine as the base; adopt the candidates' facts and one schema; copy no code.** No candidate replays real CLIs offline with deny-all egress, fault injection, strict tool-result assertions and a config tripwire, and the only Go candidate (a) cannot be imported (`internal/`), (b) leaks egress in replay, (c) passes unconsumed fixtures and (d) needs paid re-recording on every host update. A dependency would add a second proxy beside ours; a fork would mean re-adding everything in the right-hand columns. What is reused:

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

Capability matrix (`ctx-e2e hosts`; "verified" = a run in this branch against the fake model with the dummy key passed, script and replay):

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
2. The forward CONNECT proxy with a per-run CA is **not built** (only the deny-all CONNECT listener; no host needed it). Real-model recording is **refused in code**, so rebinding real tool-call ids is untested.
3. Copilot reports no token usage, so usage assertions skip it.
4. Interactive TUI mode was never run against the fake model; non-interactive only.
5. CI: `task e2e-hosts` needs the host binaries and the klark session; no hosted runner has the pinned installs, so it is local/nightly only.
6. `TestMainBinaryDoesNotLinkToolNexus` was already failing on db2e58b; the branch now carries feat/ctx-shunt's byte-identical fix.
7. Strict replay key is conversation position only: parallel tool calls and several same-shape side calls with different answers are not distinguished (llmreplay's sorted canonical key is the candidate fix).
