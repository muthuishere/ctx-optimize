# Devin CLI Host Delegation (`ctx-optimize delegate devin`)

Only read this file when configuring or auditing **Devin CLI**.

## 1. Discover ONLY available models & current state
```bash
ctx-optimize delegate devin models --json
ctx-optimize delegate devin status
```
- Recommend models **only from what is actually available** on this Devin account, using the parsed cost tiers (`free` → `budget` → `balanced` → `frontier`).
- Devin configures models via `~/.config/devin/config.json` (`agent.model`, `agent.preferred_family_models`), skills in `~/.config/devin/skills/`, and hooks carrying `--host devin` (ADR 2026-11-28 double-hook guard).
- **Visual UI:** users can also pick available Devin models and manage `preferred_family_models` visually in `ctx-optimize serve` at **`http://127.0.0.1:4747/#/delegate/devin`** (separate from `#/compression`, `#/image`, and `#/delegate/claude`).

## 2. Apply or revert idempotently
```bash
ctx-optimize delegate devin on --dry-run
ctx-optimize delegate devin on
ctx-optimize delegate devin off
```

## 3. Restart rule (Devin specific)
- If `restart_required=true` (`~/.config/devin/config.json` changed), tell the user to start a new Devin session.
