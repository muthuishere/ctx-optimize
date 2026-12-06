# ADR 2026-12-06: OpenCode as a native host (input compression, image optimisation, delegate routing, metrics)

Status: accepted by owner directive (build after the ADR; no sign-off wait). Branch `feat/ctx-opencode`, base db2e58b.
Related: ADR 40 (lifecycle hooks), ADR 55 (image shrink), ADR 56 (OCR card), ADR 2026-11-30-karya-host (third adapter pattern),
ADR 2026-12-05 (host-native subagent routing).

## 1. What OpenCode really offers (primary sources, 2026-12-06)

Sources: `anomalyco/opencode` (the former sst/opencode) `dev` branch (`packages/plugin/src/{effect,promise}/*.ts`,
`packages/core/src/tool.ts`, `tool/runtime.ts`, `tool/plugin/{read,shell,subagent}.ts`, `plugin/hooks.ts`,
`plugin/module.ts`, `plugin/source-directory.ts`), the docs page `plugins.mdx`, the installed `~/.opencode/bin/opencode`
(v2.3.0, 224 MB) probed with `grep -a` only (it was never run as an agent), and `@opencode-ai/plugin` 1.17.5 in
`~/.config/opencode/node_modules`.

**Two plugin generations exist.** The 1.x docs and the installed 1.17.5 types describe an object of hooks
(`tool.execute.before/after`). The v2 runtime (the installed binary) has **no** `tool.execute.after` string (0 hits) and
instead loads a module whose default export is `{ id, setup(ctx) }` and registers hooks with
`ctx.tool.hook("execute.before" | "execute.after", cb)`. Our plugin targets v2 only; the 1.x object form is **not** supported
(documented limitation; nothing we can verify there).

| Question | v2 answer (evidence) |
|---|---|
| Events | `ctx.tool.hook`: `execute.before` {tool, sessionID, agent, messageID, id, input, codemode}; `execute.after` {…, input, status: completed (result) or error (error)}. Also session/shell/permission/aisdk/push hooks and a generic `ctx.event`. |
| **Correction (2026-12-06, real binary)** | The v2.3.0 **binary** sends fewer fields than the source this table was read from: `execute.before` and `execute.after` carry only `tool, sessionID, agent, messageID, id, input` (+ `status, result` after); **no `info` (so no `options.namespace`) and no `codemode`**. Captured with a probe plugin on a real session. MCP is therefore recognised as: the tool's namespace (from `ctx.tool.list()`, items `{name, id, options:{namespace, codemode}}`) is one of the configured MCP servers (from `ctx.mcp.list()`, `{data:[{name,status}]}`; the namespace is the server name with characters outside `[A-Za-z0-9_-]` replaced by `_`) — both read lazily because MCP servers connect after `setup`; a namespace alone is not enough (OpenCode also registers `browser`, `console` and third-party plugin namespaces), and Code Mode inner calls through the in-flight `execute` call of the same `messageID`. Newer builds' `info`/`codemode` fields are honoured when present. In OpenCode's Code Mode (the default route for MCP tools) a program's inner call fires the same hook, and the program reads `output`, so inner calls are left alone. |
| Rewrite tool **input** | Yes: `execute.before` event has a mutable `input`; the event object is what the runtime reads back (`tool.ts beforeExecute` returns the triggered event). It may also fail the call with a `Tool.Error`. |
| Rewrite tool **output** | Yes: `execute.after` event has a mutable `result: {output?, content?, metadata?}`; the runtime then does `normalizeContent(afterEvent.result.content, afterEvent.result.output)` and that array is what the model sees. We replace `content` only and leave the structured `output`/`metadata` (stored for the UI). |
| Replace an **image** | Yes: the read tool returns `content: [{type:"text"}, {type:"file", uri:"data:<mime>;base64,…", mime, name}]`. The after hook can swap that item. OpenCode runs its own `image.normalize` (resize/size limit) **after** our hook, so ours goes first. |
| Failing calls | `status:"error"` carries no result: we never register anything for them, an error always reaches the model whole. A shell command that exits non-zero is still `status:"completed"` with `result.output.exitCode`; we pass the exit code on and the shared decision (as on Devin) keeps the error lines and prints `exit status: N`. |
| Tool names | `shell` (not bash), `read` (input `{path, offset, limit}`, not `file_path`), `glob`, `grep`, `edit`, `write`, `webfetch`, `subagent`. |
| Subagents / agents | A `subagent` tool (`{agent, description, prompt, model?, sessionID?}`, model written `providerID/modelID[#variant]`; always background). Agents are config: markdown files in `<config>/agents/*.md` (frontmatter `description`, `mode: subagent`, `model: provider/model`, `permissions` list; the user already has `advisor.md` of this shape) or `ctx.agent.transform`. Precedence in the tool: explicit `model` input > the agent's model > inherited. |
| Plugin discovery | `<config dir>/plugin|plugins/*.{js,ts}` or directories, loaded at startup, plus `plugin` in `opencode.json`. Config dir = `$OPENCODE_CONFIG_DIR`, else `$XDG_CONFIG_HOME/opencode`, else `~/.config/opencode` (strings present in the binary). |
| Skills | The binary contains `.claude/skills` (8) but **not** `.agents/skills`: it reads the Claude skill directory, so, like Devin and Copilot, it is served by `~/.claude/skills` (one copy per client rule of ADR 42). |
| Session data | SQLite `~/.local/share/opencode/opencode-dev.db` (channel-named). The e2e asserts from it. |

**What OpenCode lacks (limitations to document):** no `PostToolUseFailure`-style replace for errors; no hook can see a
tool result before OpenCode has produced it, so the shell output spill file and the model-facing truncation OpenCode
applies itself are upstream of us; background shell results (`shellID`/`status:"running"`) are notices, not final output,
and are left alone; the 1.x `tool.execute.*` object form and Code Mode programs' inner calls are not compressed (see the correction row above: detected from the in-flight `execute` call, not from a flag the 2.3.0 binary does not send).

## 2. Decision

OpenCode becomes the fourth host. **One thin embedded plugin, one shared decision.**

1. **Plugin** (`internal/skills/hooks_opencode.go` + embedded `opencode_plugin.js`): installed to
   `<opencode config dir>/plugins/ctx-optimize.js` with a managed marker (never overwrites a user file; `uninstall` removes
   only ours). The plugin contains no logic: it builds a Claude/Karya-shaped payload, runs
   `ctx-optimize hook post-tool|pre-tool --host opencode` (spawnSync, 15 s cap, **fail open** on any error), and applies the
   reply. No credential, no network, no LLM, deterministic like every other host.
2. **Input compression**: `execute.after` → `hook post-tool --host opencode`. The payload is exactly the Karya shape
   (`tool_response:{output,isError}`, `capabilities:["updatedToolOutput"]`, `cwd`, `session_id`) plus `exit_code` and
   `status`; the Go side reuses `hookPostToolKarya` parameterised by host (`karya`|`opencode`), so the decision is the same
   `compress.Decide`, the same switches (`input-compress`, `audit`), same artifacts. Reply `updatedToolOutput` becomes
   `result.content = [{type:"text", text}]`.
3. **Image optimisation (ADR 55 shrink, ADR 56 OCR card)**: `execute.after` for `read`. The plugin calls
   `hook pre-tool --host opencode` with the original `path`; the Go side answers with `updatedInput.path` = the shrunk copy
   or the OCR card (same code, same modes, same recording). The plugin reads that file itself and substitutes it into the
   result (image → new `data:` item; card → text item replaces the image item). This deliberately does **not** rewrite the
   input in `execute.before`: a rewritten path would point into `~/ctxoptimize/<repo>/artifacts`, outside the project, and
   OpenCode's own permission flow for external directories could prompt or refuse; reading the copy from the plugin
   sidesteps it. `hookHost` returns `opencode`; `read`/`path` is already matched by `isImageReadTool` and the `path` key.
4. **Delegate / subagent routing**: a `delegatehost.OpenCodeAdapter` (`ctx-optimize delegate opencode on|off|status|models|audit`)
   writes managed `ctx-*.md` agent files (marker, `mode: subagent`, `model: provider/model`, read-only roles get a
   `permissions` deny-list) into `<config>/agents/`; same ledger/idempotence/user-file refusal as the Claude adapter. Models are
   discovered, never hard-coded (`opencode.json` model + agent models + `opencode models` when on PATH, 5 s cap); a role
   with no model inherits the lead's model (OpenCode's own rule). No effort field (OpenCode has `variant`, written as
   `#variant` only if the user supplies it).
5. **Metrics**: nothing new: rows carry `host:"opencode"` into the same `compress.ndjson`; `usage`, `status` and the dashboard
   already group by host string.
6. **Wiring**: `install --opencode`, `agentTargets`, detection (`opencode` on PATH or the config dir), `config input-compress on`
   writes the plugin when the `hooks` setting allows it (same gate as Claude/Karya), `uninstall` removes it. Like Karya in
   its first release, the user-facing text stays minimal; docs/hooks.md carries the full table and the limitations.

Rejected: a custom OpenCode tool or MCP (adds tool-definition tokens every turn; the repo's own finding: tools cost more
than hooks); rewriting `input.path` in `execute.before` (external-directory permission risk, see 3); porting the logic to JS
(forks the decision; the whole point is one `compress.Decide`).

## 3. Shared files touched (small, additive; coordinator to be told)

`internal/app/hook.go` (route `--host opencode` to the karya function, parameterised), `internal/app/hook_karya.go` (host
parameter, `shell` tool, `exit_code`/`status` fields), `internal/app/hook_pretool.go` (`hookHost`), `internal/app/flagcheck.go`
(`agentTargets`), `internal/app/config_switches.go` / `app.go` (install/uninstall loops), `internal/skills/{install,detect,hooks}.go`,
`internal/delegatehost/adapter.go` (registry), `internal/testpin/testpin.go` (pin `OPENCODE_CONFIG_DIR`), `docs/hooks.md`,
`docs/delegate.md`, `CHANGELOG.md`. Claude Code and Devin code paths are not edited, only branched around.

## 4. Success checks

- Unit: plugin payload/reply golden tests (Go, against a table of real v2 result shapes); installer idempotence, user-file
  refusal, uninstall; adapter Apply/Remove/Status with a temp config dir; `hook post-tool|pre-tool --host opencode` for shell,
  read text, read image, non-zero exit, background shell, code-mode, errors.
- Plugin JS: executed under `node` against a fake `ctx` (no OpenCode needed) to prove the hook wiring and fail-open.
- `task ci` green; existing Claude/Devin/Karya hook tests untouched and green; `task golden` not needed (no extract/query change).
- Real host (klark `ctx-optimize0test` only; the 2026-12-06 evidence ran in the `ctx-optimize-test` stand-in): a real `opencode run` on a free local model; assertions from OpenCode's own DB:
  the shell tool part the model saw is the compressed text; the read part carries the shrunk image; `compress.ndjson` has
  `host:"opencode"` rows. **Status: done 2026-12-06, 19 of 19 (evidence below).**

## 5. Evidence: real-host e2e (2026-12-06)

`e2e/opencode/run.sh`, klark session `ctx-optimize0test` (the first 15 checks ran in the `ctx-optimize-test` stand-in), OpenCode v2.3.0, model `ollama/qwen3:30b-a3b-instruct-2507-q4_K_M` (local, free;
no paid API), commit `bdc15f9` (the committed tree). Result file: `e2e/results/opencode-2026-12-06-55895.md` (19 of 19; re-run after the re-review finding that MCP was never detected on the real event shape). The guard
confirmed the real `~/ctxoptimize` config, audit log and the Claude/Devin settings were unchanged.

| check | observed |
|---|---|
| plugin loads in a real v2 host | `execute.after` fired for every call; rows with `host:"opencode"` in `compress.ndjson` |
| large shell result | `seq 1 20000` and the exit-3 call: 22,394 bytes handed to the hook in total, 1,205 shown (2 rows); artifacts saved; the preview (with `Original:` and the `read-lines` hint) is what OpenCode's own session DB holds |
| shell result shape (as observed) | a call is `content:[{text: output},{text:"Exit code: N"}]`, `metadata:{status:"completed",exit:N,truncated}`; the plugin sends `exit_code` from `result.output.exitCode` |
| failing command | `sh -c 'seq 1 3000; exit 3'` is a **completed** call; compressed, preview prints `exit status: 3` |
| OpenCode's own cap | OpenCode keeps only the last 2000 lines of a shell result (full text in its `shell/*.out`) **before** `execute.after`; the artifact therefore holds ~2000 lines, not 20,000. Documented in hooks.md |
| image read | 1920x1080 PNG (877,779 bytes) became 1024x576 (463,080 bytes), one `image` row, reason `shrunk`; the original is not in the session DB |
| artifact-path permission (review finding 3) | with no `external_directory` rule set, `opencode run` read `~/ctxoptimize/<repo>/artifacts/...` with its read tool (output contains the requested lines) and no permission record was created; `ctx-optimize read-lines` through the shell also worked. Interactive TUI prompts were not exercised, so the hint keeps `read-lines` as the first choice |
| MCP, direct tool | zero-cost local stdio server (`e2e/compress/mcp_server.py`) as `e2edirect` with `codemode:false`: the event has no `info`/`codemode`; the plugin finds `e2edirect_mid_text` through `ctx.tool.list()`; one `tool:"mcp"` row, outcome compressed; OpenCode's stored result is the preview (the middle rows are absent) |
| MCP, Code Mode | same server as `e2ecode` (default route): the model's program `tools.e2ecode.mid_text({})` fires the hook for its inner call; left alone (the only `mcp` row is the direct call) and the program printed `LINES=700`, i.e. it saw all the data |
| failure: binary missing | `CTX_OPTIMIZE_BIN` pointing nowhere: run exit 0, the model got OpenCode's own result uncompressed, no metrics row |
| failure: bad config | store `config.json` = `{not json`: run exit 0, result left uncompressed |
| failure: tool error | `cat /nonexistent` and a read of a missing file: both errors reached the model unmodified, run exit 0 |

Regression of the existing hosts, same session: `e2e/compress/run.sh` (real Claude Code haiku with MCP, Grep, Glob, Read; real Devin) 16 of 16,
`e2e/results/compress-2026-12-06-3064.md`. That runner predated the dark-by-default switches (v0.18.0) and recorded zero rows on any commit; it now
turns compression and audit on in its throwaway store first (`e2e/compress/run.sh`, 3 lines, no other change).

Findings that changed the script, not the product: the pane shell's PATH can resolve an older 1.x `opencode` (Homebrew), so the script runs the
v2 binary by absolute path; an isolated config does not auto-discover the ollama provider, so the script declares it; completion is detected
by a file marker, not by scraping the pane (the typed command contains the marker text).

## 6. Known gaps (accepted for now, follow-up)

Found in review, none breaks fail-open or corrupts a result; each errs toward leaving a result uncompressed or toward a smaller saving:

- **Code Mode entry dropped early.** The in-flight `execute` entry is cleared when an event for the same session arrives with a different `messageID`
  (and an event without ids cannot be tracked). A program whose session emits such an event while it still runs loses its protection for the rest of
  that program: a later inner call could be compressed.
- **TTL is not refreshed.** A program running longer than 15 minutes loses its entry at the TTL (same effect as above).
- **Server status is ignored.** `ctx.mcp.list()` rows are matched by name only; a failed or disabled server still counts as a configured server.
- **A server named `opencode`.** Its namespace collides with OpenCode's own built-in namespace; its tools are matched as MCP only through the server list
  and would be indistinguishable from the built-ins by namespace.
- **Name rewrite collisions.** OpenCode rewrites characters outside `[A-Za-z0-9_-]` in a server name to `_`; two servers (`a.b`, `a_b`) share one
  namespace and cannot be told apart.
- **Unknown version.** When `opencode --version` cannot be read (timeout, failure, no version printed) the plugin is installed with a warning; it does
  nothing on a 1.x runtime, so the worst case is a plugin that sits unused.

## 7. Parallel direct MCP call next to a Code Mode program (release-blocker fix, 2026-12-06)

**Symptom.** The real-host e2e passed 19/19 on bdc15f9 and failed the three MCP checks on origin/main: the direct MCP call came back to the model
whole, no `mcp` row was written, and the Code Mode inner-call check failed with it (reproduced by ctx-copilot twice, and on a pristine export).

**Root cause (measured, not the registry timeout).** The plugin was instrumented on the real host (OpenCode 2.3.0, local ollama model qwen3-30b).
In the failing session every registry read settled in 1 ms (no timeout), and the direct call was dropped one step earlier: the model emitted the
direct call and the `execute` program in the SAME message, so the "an `execute` of this message is in flight" rule (section 3) classified the
direct call as a Code Mode inner call and left it alone. 0ada9b4 only touched the registry read; `insideCodeMode` is byte-identical at bdc15f9,
0ada9b4 and main. The 19/19 run happened to get sequential calls from the model; whether a model parallelises is not under our control.

**Fix.** A Code Mode program can only reach tools registered with `options.codemode: true`. Observed on 2.3.0: inside a program `tools` holds
`opencode`, `browser` and the codemode:true servers; a `codemode: false` server (`tools.e2edirect.mid_text`) and the built-ins (`tools.shell`) answer
"Unknown tool". `ctx.tool.list()` already returns the flag (`{id, options: {namespace, codemode}}`). So with an `execute` in flight, a call whose
registry entry says `codemode: false` is a DIRECT call the model reads whole and is compressed; `codemode: true`, or an entry the registry cannot
place (unknown tool, read timed out), is still left alone (the conservative side). The registry is refreshed (shared read, at most once a second)
when the flag is not yet known. The 2 s bound on each list read stays: the failure was not a slow list, and a list that never settles must not hang calls.

**Tests.** `TestOpenCodePluginParallelDirectCallIsNotAnInnerCall` (failed before the change: a parallel `codemode:false` MCP call and a parallel shell
call were left alone); real host: e2e/opencode/run.sh.

**Known gap (codemode:true tool called directly).** A `codemode:true` tool is registered for programs, and OpenCode does not offer it as a direct tool: asked
to call `e2ecode_mid_text` directly, the local model used the `codemode:false` `e2edirect_mid_text` instead, and every `e2ecode_mid_text` event seen on the real host
had an `execute` in flight. Not observed on 2.3.0, so no direct call of such a tool has been seen. If a build ever lets the model call one directly in the same
message as a program, it is indistinguishable from the program's inner call and stays uncompressed by design (the conservative side). With no `execute`
in flight it is compressed as any other call.

(Runner isolation, research finding G4, is carried by feat/ctx-copilot f7a8185, not by this change.)

**Evidence.** Before the fix, on 101c3d5 plus debug logging only (not committed): e2e/opencode/run.sh 16/19, the three MCP checks failing, the plugin log
showing `onAfter e2edirect_mid_text completed inCM true` and the registry read settled in 1-2 ms. After the fix, rebased onto feat/ctx-copilot f7a8185 and
run with its isolated runner, on the committed tree 3875cec, with the local ollama model qwen3:30b-a3b-instruct-2507-q4_K_M (the default free model is
unavailable on this machine), in klark session ctx-optimize0test: 20/20 (`e2e/results/opencode-2026-12-06-20397.md`), owner's service PID 13093 on
127.0.0.1:49374 the same before and after, guard "real ~/ctxoptimize config, audit log, Claude and Devin settings UNCHANGED"; `task ci` green. Model ordering
varies run to run (parallel or sequential calls); the unit test pins the parallel case deterministically.
