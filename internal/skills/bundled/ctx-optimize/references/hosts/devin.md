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
Switching on or off: `ctx-optimize config output-delegate on --devin` (or `off`). Use `delegate devin on` to choose models.
```bash
ctx-optimize config output-delegate on --devin
ctx-optimize delegate devin on --dry-run
ctx-optimize delegate devin on
ctx-optimize delegate devin off
```

## 3. Restart rule (Devin specific)
- If `restart_required=true` (`~/.config/devin/config.json` changed), tell the user to start a new Devin session.

## 4. Routed workers (EXPERIMENTAL: Devin labels custom subagents experimental)
- `delegate devin on` writes `~/.config/devin/agents/ctx-scout.md`, `ctx-builder.md`, `ctx-researcher.md`, `ctx-verifier.md` (user level, marker-managed, tools scoped per role, model pinned to a DISCOVERED model, never hard-coded) and sets `agent.subagent_model` (the previous value is restored by `off`). Then it checks the result with `devin doctor --json`.
- Dispatch with Devin's `run_subagent` tool: `profile: "ctx-scout"` for read-only search and log reading, `ctx-builder` for bounded edits, `ctx-researcher` for web/doc research, `ctx-verifier` for tests and review. Add `is_background: true` to keep working, then `read_subagent` for the result. Give the worker the 4-field brief (goal, scope, constraints, done-when) and ask for a short report, not file dumps.
- If `subagents_enabled` is `false` in Devin's config nothing is installed; tell the user.

## 5. The shunt gate (opt-in)
- `ctx-optimize config shunt on` makes the FIRST whole read of a big file (the `read` tool, or `exec` with `cat`) come back as `Tool rejected: …` with a reason that points to the ctx-scout worker. Read the reason: dispatch ctx-scout with the question, or do a ranged read (`read` with offset/limit, `sed -n`, `grep`). Reading the same file whole a second time is allowed, and a worker's own reads are never blocked. No worker installed means no gate.
- Limits: the worker is recognised by a per-session window, not by an id (Devin sends none), so a lead's read during a foreground subagent, or while a background subagent runs, may pass.
