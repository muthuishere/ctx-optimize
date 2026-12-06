# Devin CLI Host Delegation (`ctx-optimize delegate devin`)

Only read this file when configuring or auditing **Devin CLI** *(Phase 2 adapter — not yet wired in Phase 1 Claude spike)*.

## 1. Discover live models & current state
```bash
devin models
ctx-optimize delegate devin status
```
- Devin does **not** use Claude's `~/.claude/agents/*.md` or `CLAUDE_CODE_SUBAGENT_MODEL`.
- Devin configures models via `~/.config/devin/config.json` (`agent.model`, `agent.preferred_family_models`), skills in `~/.config/devin/skills/`, and hooks with `--host devin` (ADR 2026-11-28 double-hook guard).

## 2. Apply or revert idempotently
```bash
ctx-optimize delegate devin on --dry-run
ctx-optimize delegate devin on
ctx-optimize delegate devin off
```
- Keep installed Devin skill descriptions ≤ 256 chars (`#35` per-turn resend budget).
- Any Devin `SessionStart` hook MUST carry `--host devin` so the Claude-settings hook steps aside via `DevinHasOwnHook(...)`.

## 3. Restart rule (Devin specific)
- If `~/.config/devin/config.json` (`hooks` or `agent.preferred_family_models`) changed (`restart_required=true`), tell the user to start a new Devin session so the updated config loads.
