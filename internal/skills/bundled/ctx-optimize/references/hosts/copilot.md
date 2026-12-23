# GitHub Copilot CLI Host Delegation (`ctx-optimize delegate copilot`)

Only read this file when configuring or auditing **GitHub Copilot CLI**.

## 1. Discover ONLY available models & current state
```bash
ctx-optimize delegate copilot models --json
ctx-optimize delegate copilot status
```
- Recommend models **only from what this Copilot account / BYOK provider actually offers** (the list comes from `copilot help config`, `settings.json` and existing agent files). Never invent a model id; a role with no model inherits the lead's.
- Config lives in `$COPILOT_HOME` (default `~/.copilot`): custom agents in `agents/ctx-*.agent.md`, hooks in `hooks/`, usage in `session-state/*/events.jsonl`.

## 2. Apply or revert idempotently
Switching on or off: `ctx-optimize config output-delegate on --copilot` (or `off`). Use `delegate copilot on` to choose models.
```bash
ctx-optimize config output-delegate on --copilot
ctx-optimize delegate copilot on --dry-run
ctx-optimize delegate copilot on [--subagent-model M]
ctx-optimize delegate copilot off
```

## 3. Limits to tell the user
- Start a **new** Copilot session after `on`/`off` (agent files are read per session).
- The agent's `model:` line applies when the lead delegates through the `task` tool (verified on BYOK: the sub-agent's requests carry it). `copilot --agent X` makes X the MAIN session, which on BYOK keeps `COPILOT_MODEL`. Tool scoping (`tools:`) always applies.
- Compression: `ctx-optimize config input-compress on` installs `$COPILOT_HOME/hooks/ctx-optimize-compress.json` (postToolUse for bash/powershell/view/grep/rg/glob/web_fetch; preToolUse for image `view`). OCR card mode degrades to a shrunk image on Copilot; very large `view` text is refused by Copilot itself.
