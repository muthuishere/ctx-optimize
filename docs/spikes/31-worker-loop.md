# Spike #31 — ToolNexus full worker loop and bounded tool access

Status: API inventory and design for independent review. **No production code and no prototype run yet.** Builds on #25 (`internal/model`, companion binary `ctx-optimize-adapters`) and ToolNexus Go v0.30.0 (`github.com/muthuishere/toolnexus/golang`, read from the module cache). V = read in source, L = limitation or not exercised.

## 1. What ToolNexus already gives (V; no new SDK or framework needed)
| Need (#31) | ToolNexus v0.30.0 |
|---|---|
| Full agent loop | `CreateClient(ClientOptions)` + `Client.Run / RunWithHistory / Ask(prompt, toolkit, id)`; `RunResult{Text, Messages, ToolCalls, Turns, Usage, Model, Status, Limit}` |
| User-picked or self-hosted model | `ClientOptions{BaseURL, Style(openai or anthropic), Model, APIKeyEnv}`: any compatible endpoint; the key comes from an env-var NAME and is only sent to its own host |
| Read/search/write/edit/shell | the builtin source (`BuiltinsConfig`), on by default; per-tool switch `Tools map[string]bool`, `Disabled`, `Shell` argv, `BaseDir` |
| Workspace boundary | `BaseDir` + `ConfineToBaseDir`: refuses canonical paths outside BaseDir (symlinks and junctions too) in the **file builtins**. **Not a sandbox: `bash` still reaches the whole filesystem** (the library says so, ADR 0034 D3). The biggest limit, section 3 |
| Tool allowlist | `Options.DisableTools` (final names across sources), `BuiltinsConfig.Tools`, `SkillsFilter`; `Hooks.BeforeTool` can deny (return `ToolOverride{Result}` to short-circuit) or rewrite `Args` |
| Agent skills and MCP clients | `Options{SkillsDir, Skills, McpConfig}`: the worker can use existing MCP tools and SKILL.md skills; we add no MCP server |
| Budgets | turns `MaxTurns` (default 10; hitting it returns `Status:"incomplete", Limit:"maxTurns"`, never a silent done); wall time `TimeoutMs`; tokens via `Usage` per run and `OnMetric`/`AfterLLM` per call, so a token or cost cap is **a hook we write** (the library has no token cap); `Retries` |
| Cancellation | the `context.Context` given to Run; `KillGraceMs` for shell process groups |
| Resume the same session | `Ask(prompt, tk, id)` with a `ConversationStore` (in-memory by default; a file store persists across processes) |
| Malformed calls | `StopRecovery` answers a malformed tool call with a corrective message once |
| Context limits | `CompactOnOverflow`, `BeforeLLM` trimming; overflow surfaces as a typed error |
| No recursion | the `agents` runtime has `task` sub-agents with pools; we never register it or a `delegate` tool in the worker toolkit |

## 2. Proposed interface (after review)
`ctx-optimize delegate run --task-file F --workspace DIR [--resume ID] [--openspec CHANGE] [--max-turns N] [--timeout 20m] [--max-tokens N] [--json]`, plus `delegate status|help|cancel`. Implemented in the **companion binary** (as #25: the main binary links no model code); main execs it through the existing bridge.
- Config: the #25 `~/ctxoptimize/config.yaml` gets a third optional section `worker` (model, base_url, style, `api_key_env` NAME or exec argv, tool allowlist, budgets, `confine: true` default, `allow_shell: false` default). No default model or endpoint; no section means `delegate status` says "not configured" and nothing runs.
- Status contract, one JSON object: `{state: done|incomplete|blocked|failed|cancelled, turns, usage{prompt,completion,cache_read,cache_write}, changed_paths[], commands[{cmd,exit}], limit, session, report_ref}`. `done` means only "the worker stopped"; **verification is separate and belongs to #32** (self-report is never proof).
- Output goes through #24: the raw transcript is an artifact, the report is compact with original numbered lines, recoverable with `read-lines`; compression never recurses on our own command (already bypassed).

## 3. Security stance (the part the reviewer should attack)
0. **Review amendments (independent review, 2026-11-26), binding:**
   - The library never sets `cmd.Env`, so `bash` and MCP stdio servers **inherit the whole process environment, including a key read through `APIKeyEnv`**. Fix: resolve the key ourselves and pass it as `APIKey`; `os.Clearenv()` (then restore only a fixed allowlist) before the toolkit is built; `Shell = {"env","-i","PATH=...","sh","-c"}`; test that `printenv` in the worker shell is empty.
   - The ten default builtins are `bash, read, write, edit, grep, glob, webfetch, question, apply_patch, todowrite` (`websearch`, `notebook_edit`, `bash_output`, `kill_shell` exist only when configured). **`webfetch` is on by default** (unrestricted `http.DefaultClient`: it can reach localhost and metadata endpoints) and `question` ends a run `pending` without `WaitFor`: **both are disabled explicitly** via `BuiltinsConfig.Tools`.
   - The token cap cannot use a plain `AfterLLM` error (a hook error aborts with an error, no `incomplete/limit`; only the timeout path returns a partial result with `Limit:"timeout"`). Use a sentinel error or context cancel and build the status object from the partial `RunResult`.
   - With `write` plus `go test`/`npm test` the worker runs **its own code with the user's privileges**. The shell allowlist is therefore a **convenience filter, not a boundary**; shell stays off by default and this is stated wherever it is documented.
   - `apply_patch` carries paths inside `patchText`: the deny check parses `*** Add/Update/Delete File:` lines and canonicalises them. In-workspace `.env` is readable by `grep`/`glob` unless denied by path or filtered in `AfterTool`.
   - Resume transcripts are plaintext (file store: `<root>/<id>.json`, mode 0600, dir 0700) and contain file contents: kept under the store root with a retention rule and deleted by `delegate cancel`.
   - Doctrine: CLAUDE.md says the companion dials "ONLY inside add/up/capture". A model-calling worker changes that sentence; an ADR plus openspec change amends it **before code** (change flow).
   - Missing from the first draft, added to acceptance: a secure `config.yaml` example (`worker` section, env NAME only), pinned evidence (library version, mock server, command output committed), an MCP/skills authorisation test, and `completion.max_tokens` (#25) noted as a per-request cap, not a run cap.
1. **Shell is the escape hatch.** `ConfineToBaseDir` does not constrain `bash`. Default `allow_shell: false`: the worker has read/search/write/edit confined to the workspace and no shell, so acceptance runs stay with the parent. A useful test-fix loop needs shell, so: (a) opt-in `allow_shell` with a **command allowlist** enforced in `BeforeTool` (argv-prefix match such as `go test`, `go vet`, `npm test`; no pipes, `;`, `&&`, backticks or `$()`; a fixed scrubbed environment; cwd = workspace; per-command timeout), or (b) an OS sandbox (sandbox-exec, bwrap), which is platform-specific work not proposed for slice one. Recommendation: (a), documented as a guardrail and **not a sandbox**; whoever needs isolation runs it in a container or VM.
2. **Secrets.** The API key never enters model context or argv (env NAME or exec resolver as #25; `scrubErr` on every error path). Shell commands get a fixed allowlisted environment, so `printenv` shows nothing sensitive. `.env`, `.git/config`, `~/.ssh` and our config file are denied to the file tools by a canonical-path check in `BeforeTool`, as defense in depth.
3. **Prompt injection.** Task file, OpenSpec files and repo contents are untrusted data and the worker system prompt says so; the allowlist and budgets bound the damage if it is ignored. `webfetch` is disabled explicitly (see 0), `websearch` only exists if configured; MCP servers only from an explicit `worker.mcp` list.
4. **No recursion.** Neither the delegate command nor the `agents` runtime is in the worker toolkit; `CTX_OPTIMIZE_DELEGATE_DEPTH=1` is set in the worker environment and `delegate run` refuses when it sees it.
5. **Hard budgets.** `MaxTurns`, `TimeoutMs`, token cap enforced in `AfterLLM` (cancel the context); a cost cap only when the user supplies per-token prices in config (we never ship prices).
6. No default paid endpoint, no network call at install (unchanged from #25).

## 4. Prototype plan (not run; needs the review's go)
A mock OpenAI-compatible server (stdlib `httptest`, scripted tool calls) drives a real multi-file edit plus `go test` in a temp workspace: no real model, no spend. Acceptance tests: (1) multi-file coding with tests passes through the loop; (2) a malformed tool call is corrected once; (3) `../`, absolute and symlink paths outside the workspace are refused; (4) reading `.env` is refused; (5) off-allowlist shell commands refused, and pipes and `$()` refused; (6) turn, time and token caps end the run `incomplete` with the right `limit`; (7) cancel stops a running shell process group; (8) resume with the same id continues the same transcript; (9) a key echoed by the mock server is scrubbed from all output; (10) the recursion guard; (11) graph and compress commands unchanged (`task golden`, `task ci`); (12) context overflow returns a typed failure; (13) `printenv` in the worker shell is empty; (14) `webfetch` and `question` are absent from the toolkit; (15) `apply_patch` into a denied path is refused; (16) a token-cap breach ends `incomplete` with `limit: tokens`; (17) only allowlisted MCP servers and skills are reachable; (18) `delegate cancel` removes the transcript.

## 5. Limitations and open questions
- No OS sandbox in slice one; the shell allowlist is a guardrail only (3.1).
- A token cap needs our hook; under Anthropic style `PromptTokens` excludes cache tokens (library comment), so cost estimates must add cache read and write explicitly.
- Persisted resume needs a file `ConversationStore`; its on-disk format and whether the transcript (file contents) needs protection must be checked before use.
- Tool-calling quality of self-hosted models varies; #34 measures it, this spike does not.
- Windows: the library detects a builtin shell, but our allowlist matching must handle `cmd`/PowerShell quoting, or shell is refused on Windows in slice one.
