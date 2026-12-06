# ADR 2026-12-06 e2e-adapter: a cross-agent E2E adapter and test runner (`ctx-e2e`), engine first, ctx-optimize scenarios second

Status: PROPOSED, built as ONE vertical slice on branch feat/ctx-e2e-adapter (the 2026-12-06 task brief stands in for the owner sign-off on direction; the slice is local commits only: no push, no PR, no merge, no release). Results are appended under "Measured" when the slice has run.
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
| **script** | host -> localhost proxy -> in-process scripted simulator | yes | none (in process) | child gets a deny-all CONNECT proxy in HTTP(S)_PROXY; anything not loopback is refused and listed |
| **replay** | host -> proxy -> tape. Strict: no upstream, a request with no fixture is an HTTP 599 and a FAILURE, an unconsumed fixture is a FAILURE, optionally the normalised tool-result text must equal the recorded one | for CI regression | none | as above |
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
- Tripwire: before and after a run the engine hashes each adapter's real config paths (Claude settings, `~/.codex/{config.toml,hooks.json}`, `~/.copilot/hooks`, `~/.config/opencode`, `~/.karya/karya.json`, devin config) and fails the run if one changed. Same idea as `e2e/lib/guard.sh`, in Go and per adapter.
- Timeouts: every host process runs in its own process group with a hard timeout (research gap G10: Claude does not bound a stalled stream by `API_TIMEOUT_MS`) and the whole group is killed on timeout or on cancellation; the temp root is removed unless `--keep`.
- Real-host and interactive runs: only inside klark session `ctx-optimize-test` (`KLARK_SESSION` exported explicitly), never from `go test`.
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
- `task e2e-hosts` (new name; `task e2e` is already defined twice in Taskfile.yml, research gap G9, left alone): real hosts, replay mode from committed tapes, **`$0`**, a few seconds per host. Runs in the klark `ctx-optimize-test` session locally; on a CI runner only where the host binaries are installed and pinned (`claude install <ver>`, `npm i -g @openai/codex@<ver>`, `npm i -g @github/copilot@<ver>`; OpenCode pin method unchecked) with the macOS/Linux matrix. Nightly, not per PR, until the pins are verified on a runner.
- Drift alarm: a nightly script-mode run re-records each host's request projection and diffs against the committed tape; a diff means the host changed shape.
- Real-model smoke stays in `e2e/*` (Claude haiku, Devin free plan) before a release.

## Verification
Hermetic Go tests (stdlib, `t.TempDir`, no network beyond loopback): tape round trip and scrub (a credential-shaped string is never stored; request headers never stored); wire projection for both protocols; simulator turn logic and schema-driven tool resolution; proxy replay strictness (miss -> 599 + failure, unconsumed -> failure, strict tool-result mismatch -> failure); every fault kind observed by a plain HTTP client; deny-all CONNECT listener records and refuses; isolation (env allowlist, secrets-name scan, tripwire detects a changed file); runner timeout kills a process group (a child that sleeps); import-direction and main-binary tests; scenarios parse and validate. A full fake-host run covers the happy path in script, record and replay.
Real-host runs (klark `ctx-optimize-test`, isolated temp HOME, dummy key): the four verified hosts x the two scenarios in script and replay, plus one fault cell per host where the PoC proved it. Capability matrix: a run of `ctx-e2e hosts` on this machine.

## Limits (stated)
- "Dummy key" is proven by the request log on a Mac that also has real logins; no clean container was tried.
- Interactive TUI modes were not tested against the fake model (non-interactive only).
- Strict replay depends on the match key; the key (path + tools present + number of tool results so far) is correct for one tool per turn and in-order replay, and is not enough for parallel tool calls or several identical-shape side calls with different answers.
- Codex PostToolUse output contract is only partly documented; the Codex scenario asserts current passthrough, not a Codex compression.
