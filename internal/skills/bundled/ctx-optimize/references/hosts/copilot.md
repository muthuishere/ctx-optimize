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
```bash
ctx-optimize delegate copilot on --dry-run
ctx-optimize delegate copilot on [--subagent-model M]
ctx-optimize delegate copilot off
```

## 3. Limits to tell the user
- Start a **new** Copilot session after `on`/`off` (agent files are read per session).
- In a **BYOK** session the agent's `model:` line is not applied; say so rather than promising a cheaper model. Tool scoping (`tools:`) does apply.
- Compression: `ctx-optimize config input-compress on` installs `$COPILOT_HOME/hooks/ctx-optimize-compress.json` (postToolUse for bash/powershell/view/grep/rg/glob/web_fetch; preToolUse for image `view`). OCR card mode degrades to a shrunk image on Copilot; very large `view` text is refused by Copilot itself.
