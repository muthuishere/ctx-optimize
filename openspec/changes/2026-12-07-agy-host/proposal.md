# ADR 2026-12-07: AGY (Google Antigravity CLI) as a native host — EXPERIMENTAL

Status: proposed, spike done (agy 1.5.25, 2026-12-06). Owner go for build given 2026-12-06 ("we need agy and opencode both working and configured").

## Evidence (real agy 1.5.25, isolated HOME, fake Gemini-wire model; payloads in `internal/app/testdata/agy/1.5.25/`)

AGY ships its own hook documentation inside the binary (`hooks-doc.md` here is that text, extracted with `strings`). Facts below were each seen on a real run unless marked DOC.

- **Config home.** Global hooks: `~/.gemini/config/hooks.json`; settings `~/.gemini/antigravity-cli/settings.json`; MCP `~/.gemini/config/mcp_config.json`; per-project `~/.gemini/config/projects/`. Workspace hooks and rules also load from `.agents/`. Hook files are keyed by an OWNER name at the top level: `{"<owner>": {"<Event>": [...]}}` (klark and herdr already live there as owners). A file with one top-level key named `hooks` is rejected ("Name each hook at the top level instead").
- **Events (DOC + observed).** SessionStart, UserPromptSubmit, PreInvocation, PostInvocation, PreToolUse, PostToolUse, Stop. SessionStart, PreInvocation, PostInvocation, Stop, PreToolUse and PostToolUse were observed to fire.
- **Two shapes.** Tool events (PreToolUse, PostToolUse) are GROUPED: `[{"matcher":"*|regex on tool name","hooks":[{"type":"command","command":"…","timeout":N}]}]`. The others are FLAT. A flat entry under PreToolUse never fires (measured).
- **Tool names** are lower-case step types: `run_command`, `view_file`, `grep_search`, `list_dir`, `write_to_file`, `replace_file_content`, `read_url_content`, `invoke_subagent`, `browser_subagent`, `command_status`, `find_by_name`.
- **PreToolUse in**: `toolCall{id,name,args}`, `stepIdx`, `conversationId`, `rootConversationId`, `cwd`, `transcriptPath`, `modelName`, `lastUserInput`. **Out**: `{"decision":"allow|deny|ask|force_ask","reason":…,"overwrite":{top-level arg keys replaced}}`. A bare `{}` is NOT an allow: with it the tool result came back as a 72-byte non-result (measured), so every PreToolUse reply must carry a decision. Failures (non-zero exit, timeout, bad JSON) fail OPEN.
- **PostToolUse in**: the same plus `result` (string) and `error`. **Out**: `{"overwriteResult":"…"}` replaces what the model sees (DOC; the changelog says it landed with the hook-input fix in 1.5.2x). Several matching hooks: the last wins.
- **Context injection** (DOC): SessionStart / PreInvocation / PostInvocation accept `injectSteps` (`systemMessage`, `userMessage`).
- **Subagent tell-apart** (changelog + payload): `rootConversationId` is in every payload, including inside subagents; a subagent has `conversationId != rootConversationId`. DOC only for subagents, not run here.
- **Large results.** AGY truncates a long tool output itself BEFORE PostToolUse: `result` is a notice, "The tool's output was truncated … full output in a file at file://<brain>/<conversation>/.system_generated/steps/<N>/output.txt", then a preview with the middle cut. The command exit code is in the text ("Command exited with code N."). So the full original is on disk in AGY's own brain dir and can be followed, the same lane as Copilot's spill stub.
- **Instructions file.** AGY loads `~/.gemini/GEMINI.md` and `~/.gemini/AGENTS.md` (and the `config/` counterparts) globally, and `GEMINI.md` / `AGENTS.md` in the workspace. `CLAUDE.md` strings exist in the binary but its role was not shown; we do NOT rely on it. Skills: `.agents/skills/<name>/SKILL.md` and `~/.gemini/skills`.
- **Subagents.** `--agent`, `agy agent(s)` list, `invoke_subagent`, a `CustomAgent` spec. The model list includes Claude and Gemini families, so a per-agent model pin is plausible; NOT proven here.
- **Cost.** Every run here used the fake model through `AGY_LLM_GATEWAY_URL` with a dummy key. Nothing paid.

## What AGY can support

| capability | AGY | how |
|---|---|---|
| tool-result compression | yes | PostToolUse `overwriteResult` with `compress.Decide`; follow AGY's own truncation spill for the whole original |
| image shrink | partly | PreToolUse `overwrite` on `view_file` (path arg) to a shrunk copy. The prior e2e saw AGY return TEXT for an image read, so this must be proven on a real image before it is claimed |
| shunt / deny to a cheaper route | yes | PreToolUse `deny` with a reason (model sees it) |
| graph hint / pointer | yes | SessionStart `injectSteps.systemMessage`, plus the GEMINI.md block |
| instruction block | yes | `~/.gemini/GEMINI.md` managed block |
| delegation (delegate agy …) | not claimed | no native "delegate to X" setting found; stays out until a pinned-model subagent is shown |

## Design

- One new adapter `internal/app/hook_agy.go` reading AGY's payloads and calling the same `compress.Decide` as every host; rows carry `host: agy`. No logic of its own. It never denies anything for compression, and a PreToolUse reply is always `{"decision":"allow"}` (plus `overwrite` for an image).
- Install writes ONE owner entry `ctx-optimize` into `~/.gemini/config/hooks.json` (grouped PostToolUse / PreToolUse, flat none), merging with other owners (klark, herdr) untouched; a second run is byte-identical; `off` / uninstall removes only the `ctx-optimize` owner key. Gated on `agy` on PATH, like Copilot. The instruction block goes in `~/.gemini/GEMINI.md` between our managed markers.
- Switches: the existing `input-compress`, `text`, `audit`; no new keys.

## Honest limits

- EXPERIMENTAL. One AGY version (1.5.25), fake model only; the real-host path through Google auth was not exercised.
- AGY already truncates big outputs itself, so the gain is on the part it hands to the model, not the raw command output.
- `overwriteResult` is proven by docs + changelog, to be proven on a real run in phase 2 before it is called working.
- agy fails the strict-replay egress guard (known, docs/e2e.md); real-host runs use `--no-egress-guard`.
- Delegation and routing hooks are not built.
