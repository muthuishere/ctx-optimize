# 2026-12-22 host parity: opencode and Devin level with Claude

Status: built on branch `feat/host-parity` (owner approved 2026-12-22). Local commits only. This file was written after the
code, not before it.

## What changed

1. **opencode workers are cheaper.** Managed agents inherited the lead's model when none was chosen. Now: the user's
   `small_model`; else the newest model of the main model's provider whose id has `flash|mini|haiku|lite|nano|small|luna`
   as a whole word (never a `-fast` variant); else none, and the action list says the workers inherit. OpenCode's model
   list carries no prices, so this is a name rule, not a price rule. `--subagent-model` and per-role models win.
2. **ctx-scout cannot run shell commands non-interactively (not fixed, on purpose).** Its rule is `ask`, which
   `opencode run` rejects; an interactive session asks. Allow rules for the store's read verbs were tried and removed:
   OpenCode matches the command without its redirect, so `ctx-optimize search x . > f` wrote a file
   (opencode-scoutshell-2026-12-22-3453-with-allow-rules; guard now: opencode-scoutshell-2026-12-22-38279).
   The name rule in 1 picks within one vendor (`openrouter/<vendor>/`), skips `:variant` ids, orders ids as text
   (`10` sorts before `9`), applies to all four roles including the builder, and can move when `opencode models` changes.
   Dry runs on 2026-12-22: `deepseek/deepseek-reasoner` -> `deepseek/deepseek-flash`, `anthropic/claude-opus-5-6` ->
   `anthropic/claude-haiku-5-5`, `openai/gpt-5.6-sol` -> `openai/gpt-6-luna`. The real dispatch runs pin a free worker.
3. **Large-read gate on opencode.** The plugin's `execute.before` asks `ctx-optimize hook shunt --host opencode` for
   `read` and `shell`; a deny reason is thrown, which fails the call with that text. Same switch, thresholds, deny-once
   state and audit rows as the other hosts. **Subagents are exempt**: a session with `parentID` is never asked about, and a
   session that cannot be looked up is treated as a subagent. No user-level `agents/ctx-scout.md`, no deny.
   `config shunt on` installs the plugin (under the `hooks` consent).

## Host table

Real-run evidence is in `e2e/results/`; "unit" means hermetic Go tests only. agy: `openspec/changes/2026-12-07-agy-host`.

| | Claude Code | opencode 2.3.0 | Devin 3000.17.27 (gate: 3000.18.2) | agy |
|---|---|---|---|---|
| Text compression | works (compress-2026-12-06-*; not re-run today) | works: shell, MCP (opencode-2026-12-22-49246) | works: shell, read, grep, MCP, JSON (devin-2026-12-22-49255, STAGE1) | EXPERIMENTAL. works: command and file reads, counted against agy's own cut text (agy 1.6.2, fake model, agy-2026-12-22-56163) |
| Image shrink | works for tool reads; @path attachments impossible (no tool call, no hook) (images-2026-12-06-40386) | works for `read` (opencode-2026-12-22-18382) | works for tool and @path; pasted images impossible (never a tool call) (images-2026-12-22-64570) | works, off by default behind its own switch and a permission guard; token saving not measured on a real model |
| Managed workers on a cheaper model | works (ADR 2026-12-05; not re-run today) | works: 4 of 4 dispatched on the worker model (opencode-agents-2026-12-22-69010); scout shell refused non-interactively | EXPERIMENTAL. ctx-scout on a cheaper model: works (devin-2026-12-21-66613 RT1/RT2, lead gpt-6-sol-low, worker gpt-6-luna-none). Today: dispatched on the 2nd attempt, same free model for both (devin-2026-12-22-49255). Other three roles: files load, **dispatch not proven** | works for routing: one dispatch per role on its model tier (fake model; quality and cost not measured) |
| Large-read gate | works (ADR 2026-12-06-shunt-gate; unit today) | works (opencode-shunt-2026-12-22-69930) | works: SH1-SH4 4/4 on this branch, Devin 3000.18.2 (devin-2026-12-22-39845) | works, off by default |
| Subagent exemption | `agent_id` in payload (audit row `subagent`) | child session `parentID`, never asked (no audit row) | run_subagent window (no id exists) | conversationId differs from rootConversationId (audit row `subagent`) |
| Script-internal calls left alone | works: inside a script by tool_use_id (scriptinternal-2026-12-22-64338) | works: Code Mode inner calls left alone (opencode-2026-12-22-49246); built-ins cannot be called from a program, so the gate never sees one | not applicable: no script tool | works by transcript: a run_workflow script naming call_tool, or run from a file (`call_tool` itself never observed) |
| Usage rows name the host | `claude` | `opencode` | `devin` (throwaway store; the owner's log has no Devin rows: no real use) | `agy` |
| Install / uninstall | `install --claude`, `delegate claude on|off`, `uninstall` | plugin + `delegate opencode on|off`; uninstall unit-tested | works (D0 cells) | `install --agy --compress`, `delegate agy on\|off`, `uninstall` restores hooks.json byte for byte |
| On by default | nothing | nothing | nothing | nothing |

Not built / limits:
- Devin and Claude gate behaviour is unchanged (the shared file gained an opencode case). Claude was not run on a real host here (no free model).
- The gate was run with only our plugin installed; the owner's opencode loads four others.
- The owner's usage log (read 2026-12-22): opencode 19 compressed and 202 passthrough decisions, no image or gate rows;
  no Devin rows at all.
- Script-internal: opencode and Devin calls are marked `direct` (merged on integrate/2026-12-22).
- opencode: a `codemode:true` MCP tool's inner results are never compressed (the program reads them).
- opencode: the gate spawns the binary on each lead `read`/`shell` even while the switch is off (same cost class as
  the existing post-tool call).
- opencode: a repo-level `.opencode/agents/ctx-scout.md` does not count as a worker.

## What the owner would switch on (state read 2026-12-22, nothing changed)

Global config already has compression, image, audit, `all` and shunt routing on.

**Upgrading alone does not turn the gate on in opencode**: `update` runs `install` without `--compress`, so the installed
plugin (the old one, no gate) stays. It is refreshed by `install --opencode --compress`, `config input-compress on` or
`config shunt on`, and from that moment opencode gates too, because shunt is already on.

- **opencode:** first `ctx-optimize delegate opencode on` (the installed agents have no `model:` line, so they run on the
  lead's model; the new run picks `deepseek/deepseek-flash` for the current main model), then
  `ctx-optimize install --opencode --compress`, then restart opencode.
- **Devin:** compression hooks are installed; no managed workers exist. `ctx-optimize delegate devin on`, then
  `ctx-optimize config shunt on`.
- **Claude:** nothing new from this change.

## Evidence

- opencode gate: lead's whole read, `cat` and `cat` from a `workdir` refused, ctx-scout read the whole file,
  ranged read ran, no worker and switch off pass: 14/14.
- Guard: the owner's ctx-optimize config, audit log, Claude, Devin and opencode config hashes unchanged in every run.
- Runners: `e2e/opencode/{run,agents,shunt,scout_shell}.sh`, `e2e/devin/run.sh`, klark session `ctx-optimize0test`, free models only.
