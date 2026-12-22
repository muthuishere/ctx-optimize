# 2026-12-22 host parity: opencode and Devin level with Claude

Status: built on branch `feat/host-parity` (owner approved 2026-12-22). Local commits only.

## What changed

1. **opencode workers are cheaper.** Managed agents inherited the lead's model when none was chosen. Now: the user's
   `small_model`; else the newest model of the main model's provider whose id has `flash|mini|haiku|lite|nano|small|luna`
   as a whole word (never a `-fast` variant); else none, and the action list says the workers inherit. OpenCode's model
   list carries no prices, so this is a name rule, not a price rule. `--subagent-model` and per-role models win.
2. **ctx-scout can run the store.** Its shell rule is `ask`, which a non-interactive run rejects. The read verbs
   (`query card change-plan affected path hubs nodes edges deps search boundaries read-lines`) are now `allow`.
3. **Large-read gate on opencode.** The plugin's `execute.before` asks `ctx-optimize hook shunt --host opencode` for
   `read` and `shell`; a deny reason is thrown, which fails the call with that text. Same switch, thresholds, deny-once
   state and audit rows as the other hosts. **Subagents are exempt**: a session with `parentID` is never asked about, and a
   session that cannot be looked up is treated as a subagent. No user-level `agents/ctx-scout.md`, no deny.
   `config shunt on` installs the plugin (under the `hooks` consent).

## Host table

Real-run evidence is in `e2e/results/`; "unit" means hermetic Go tests only. agy is filled by `feat/agy-host`.

| | Claude Code | opencode 2.3.0 | Devin 3000.17.27 (gate: 3000.18.2) | agy |
|---|---|---|---|---|
| Text compression | works (compress-2026-12-06-*; not re-run today) | works: shell, MCP (opencode-2026-12-22-49246) | works: shell, read, grep, MCP, JSON (devin-2026-12-22-49255, STAGE1) | |
| Image shrink | works for tool reads; @path attachments impossible (no tool call, no hook) (images-2026-12-06-40386) | works for `read` (opencode-2026-12-22-49246) | works for tool and @path; pasted images impossible (never a tool call) (images-2026-12-22-64570) | |
| Managed workers on a cheaper model | works (ADR 2026-12-05; not re-run today) | works: 4 of 4 dispatched on the worker model (opencode-agents-2026-12-22-4915) | works, EXPERIMENTAL: ctx-scout dispatched on the 2nd attempt, a flake (devin-2026-12-22-49255 RT1); other three roles: files load, dispatch not run | |
| Large-read gate | works (ADR 2026-12-06-shunt-gate; unit today) | works (opencode-shunt-2026-12-22-19658) | works: SH1-SH4 4/4 on this branch, Devin 3000.18.2 (devin-2026-12-22-39845) | |
| Subagent exemption | `agent_id` in payload | child session `parentID` | run_subagent window (no id exists) | |
| Script-internal calls left alone | worker A (`fix/script-internal`) | works: Code Mode inner calls left alone (opencode-2026-12-22-49246); built-ins cannot be called from a program, so the gate never sees one | not applicable: no script tool | |
| Usage rows name the host | `claude` | `opencode` | `devin` (throwaway store; the owner's log has no Devin rows: no real use) | |
| Install / uninstall | `install --claude`, `delegate claude on|off`, `uninstall` | plugin + `delegate opencode on|off`; uninstall unit-tested | works (D0 cells) | |
| On by default | nothing | nothing | nothing | |

Not built / limits:
- Devin and Claude gate behaviour is unchanged (the shared file gained an opencode case). Claude was not run on a real host here (no free model).
- opencode: a `codemode:true` MCP tool's inner results are never compressed (the program reads them).
- opencode: the gate spawns the binary on each lead `read`/`shell` even while the switch is off (same cost class as
  the existing post-tool call).
- opencode: a repo-level `.opencode/agents/ctx-scout.md` does not count as a worker.

## What the owner would switch on (state read 2026-12-22, nothing changed)

Global config already has compression, image, audit, `all` and shunt routing on.
- **opencode:** compression is on and logging rows. After installing a build with this change: `ctx-optimize delegate
  opencode on` (the installed agents have no `model:` line and no read-verb rules) and refresh the plugin (`ctx-optimize
  install --opencode`), then restart opencode. **Shunt is already on, so the refreshed plugin starts gating opencode.**
- **Devin:** compression hooks are installed; no managed workers exist. `ctx-optimize delegate devin on`, then
  `ctx-optimize config shunt on` to add the gate entry.
- **Claude:** nothing new from this change.

## Evidence

- opencode gate: lead's whole read and `cat` refused, ctx-scout read the whole file, ranged read ran, no worker and
  switch off pass: 13/13.
- Guard: the owner's ctx-optimize config, audit log, Claude, Devin and opencode config hashes unchanged in every run.
- Runners: `e2e/opencode/{run,agents,shunt}.sh`, `e2e/devin/run.sh`, klark session `ctx-optimize0test`, free models only.
