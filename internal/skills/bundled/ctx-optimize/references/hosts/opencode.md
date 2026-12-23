# OpenCode Host Delegation (`ctx-optimize delegate opencode`)

Only read this file when configuring or auditing **OpenCode** (v2).

## 1. Discover ONLY available models & current state
```bash
ctx-optimize delegate opencode models --json
ctx-optimize delegate opencode status
```
- OpenCode model IDs are **provider-qualified** (`provider/model`) and nothing is hard-coded: `models` lists what is already named in `opencode.json` (`model`, `small_model`, per-agent), in your agent files, your custom models, and `opencode models` when the CLI is present. Pick from that list; never invent an ID.
- A role with **no model inherits the lead's model** (OpenCode's own rule: explicit `model` input > the agent's model > inherited). `--subagent-model provider/model` sets one default; `--force-model` applies it over every role's own choice. There is no effort setting in OpenCode.
- Agents are managed files `<config>/agents/ctx-*.md` (`mode: subagent`); read-only roles deny the edit tools. `<config>` = `$OPENCODE_CONFIG_DIR`, else `$XDG_CONFIG_HOME/opencode`, else `~/.config/opencode`.

## 2. Apply or revert idempotently
Switching on or off: `ctx-optimize config output-delegate on --opencode` (or `off`). Use `delegate opencode on` to choose models.
```bash
ctx-optimize config output-delegate on --opencode
ctx-optimize delegate opencode on --dry-run
ctx-optimize delegate opencode on --subagent-model provider/model
ctx-optimize delegate opencode off
```
`on` refuses to overwrite a user-authored agent of the same name; `off` removes only the files it wrote.

## 3. Restart rule (OpenCode specific)
- Report `restart_required=true` after `on`/`off`: agent files are read when a session starts and hot reload is not verified. Tell the user to start a new OpenCode session.
- `audit` reports nothing (OpenCode sessions are SQLite, which the main binary has no driver for); say so rather than guessing.
