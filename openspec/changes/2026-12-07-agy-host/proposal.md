# ADR 2026-12-07: AGY (Google Antigravity CLI) as a host: EXPERIMENTAL

Status: built on branch feat/agy-host; owner approved the change on 2026-12-22. Verified on **agy 1.6.2** (the installed
1.6.1 updated itself during the work) against a scripted fake Gemini-wire model: no login, nothing billed.
Real-host result: `e2e/results/agy-2026-12-22-35160.md` (47/47). The draft of this revision was written after the first
build of the code, not before it. Notes and limits: `e2e/results/agy-1.6.2-notes.md`.

## Capability table

| capability | verdict on agy 1.6.2 | evidence / why |
|---|---|---|
| text compression | **works** | PostToolUse `overwriteResult`. agy cuts a long result to about 10240 B itself before the hook; savings are counted against that cut text (10239 → 426 B, not against the spill file). A failing command keeps its exit status. |
| image shrink | **works, off by default** | PreToolUse `overwrite` of `read_file.Path`: the model received 1024×683 instead of agy's own 2000×1333. Token saving **not measured on a real model**, for Gemini or Claude models. |
| large-read gate (shunt) | **works, off by default** | PreToolUse `deny` + reason: the model received it; repeat allowed; a worker's own read not blocked. `read_file` already returns at most 800 lines / 46080 B and compression cuts that further, so the gate adds little while compression is on. |
| subagent routing (delegate) | **works (routing only)** | `~/.gemini/config/agents/*.md` with a model tier. One delegated run per agent ran on its tier and executed a tool. **Not** evidence of answer quality or cost. No routing hook: agy lists the agents to the lead itself. |
| usage logging, host "agy" | **works** | `compress.ndjson` rows carry `host: agy`; `usage --compress` reports them. Image rows carry bytes and no token numbers. `delegate agy audit` reports nothing (no log reader built). |
| install / uninstall | **works** | One owner key in `hooks.json`; uninstall restores the user's bytes exactly. Delegation agents are removed by `delegate agy off`, not by `uninstall` (same as the other hosts). |
| doctor | **not built** | ctx-optimize has no doctor verb. `delegate agy status` lists managed and user agents. `agy plugin validate` covers plugins only. |
| calls inside a script (code mode) | **mode exists; the hook cannot tell** | `run_workflow` runs a Python script. Where agy enables `call_tool` for it the script reads the result; the payload has no origin field. `call_tool` was not enabled in any configuration reachable here (NameError), so those calls were never observed. Guard: once a conversation starts a workflow whose script names `call_tool` (or is a file), results are left whole. |

## Re-verification of the 1.5.25 draft

| 1.5.25 claim | on 1.6.2 |
|---|---|
| global hooks in `~/.gemini/config/hooks.json`, keyed by owner name | confirmed |
| tool events use the grouped shape (matcher + hooks) | confirmed for PreToolUse and PostToolUse; "flat never fires" not re-run |
| SessionStart / PreInvocation / PostInvocation / Stop fire; `injectSteps` | not re-verified (not used) |
| tool names `view_file`, `grep_search`, … | **changed**: the model's file tool is `read_file`; the old matcher missed it. Old names are kept in the matcher |
| a PreToolUse reply of `{}` is not an allow and kills the result | **no longer**: an empty reply and `{}` are neutral |
| hook failures fail open | documented by agy, not re-run |
| PostToolUse `overwriteResult` (was docs only) | confirmed |
| long results are cut before PostToolUse, full output in a brain-dir file, exit code in the text | confirmed (10240 B) |
| a subagent has `conversationId != rootConversationId` (was docs only) | confirmed |
| `GEMINI.md` / `AGENTS.md` load from home and workspace; `CLAUDE.md` not relied on | confirmed (`CLAUDE.md` did not load) |
| a per-agent model pin is plausible, not proven | **proven**, as a tier: `inherit`, `flash_lite`, `flash`, `pro`; other values make agy skip the agent; the file's tier wins over `invoke_subagent`'s `Model` |
| an image read returns text, so no image lane | **wrong on 1.6.2**: the image bytes are sent, already downscaled by agy to 2000 px |
| a deny reason reaches the model | confirmed |
| agy fails the strict-replay egress guard | not re-verified |

## Design

- Hooks, one owner entry `ctx-optimize`: PostToolUse always; PreToolUse only when the image switch is on (`read_file`) or the
  gate was switched on (`read_file|run_command`). Commands: `hook post-tool --host agy`, `hook pre-tool --host agy`.
- Compression: the shared `compress.Decide`. A preview not smaller than agy's own cut text is dropped.
- Image: `config input-compress agy-image on` (machine only, default off) on top of the image switch. The reply is
  `{"overwrite":{"Path":copy}}` with **no decision**, so it approves nothing.
  **agy checks permission rules against the rewritten path**: measured, a `deny` on the original did not stop the copy.
  So the lane fails closed. It stays off when any config scope holds a deny or ask rule that is not clearly about
  commands, MCP, writes or URLs; when a config cannot be read or parsed; when `toolPermission` is `strict`; when a running
  agy's command line has any flag outside a short allow-list of harmless ones, or cannot be read for certain (a path that
  may contain a space); or when the path, symlinks resolved, is outside the workspace.
  Not visible to a hook: organisation rules pushed from the cloud and rules added by plugins.
- Gate: the shared shunt thresholds, deny-once memory and audit reasons (`config shunt on`).
- Delegation: `delegate agy on|off|status`. scout `flash_lite` (high-volume search the lead checks), builder `flash`
  (bounded edits that tests check), researcher `flash` (reading and summarising), verifier `inherit` (a check must not be
  weaker than the author). agy has no per-agent permission rules: a role with `run_command` can still write.
- Call origin (ADR 2026-12-22-script-internal-tool-output): for agy, `toolCallOrigin` says script when the transcript shows
  a workflow that may call tools, otherwise direct. Script calls are neither rewritten nor denied and log `script-internal`.

## Honest limits

- EXPERIMENTAL. One version (1.6.2), fake model, headless `-p`. Google-login runs, the interactive TUI's approval prompts
  and real token cost were not exercised. Model ids behind each tier were seen under API-key gateway auth only.
- agy updates itself; a tool rename would silently stop matching.
- The hook entry is not verified on older agy: 1.5.25 treated a PreToolUse reply without a decision as a block.

## Not in scope (written down, not built)

SessionStart hint, `UserPromptSubmit` pointer, agy log reader for `delegate audit`, a doctor verb.
