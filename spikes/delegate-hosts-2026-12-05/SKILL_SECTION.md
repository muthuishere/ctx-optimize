## Auto-Configuring Host Delegation (inside Claude Code)

When the user asks to configure subagent routing, keep Opus high locally while delegating other work, or audit subagent token burn:

1. **Discover host & live models first (never guess version numbers):**
   ```bash
   ctx-optimize delegate hosts
   ctx-optimize delegate claude models
   ctx-optimize delegate claude status
   ctx-optimize delegate claude audit --days 14
   ```
2. **Apply or customize idempotently:**
   - Default tiered setup (Opus high lead + Haiku `ctx-scout` + Sonnet `ctx-builder`/`ctx-researcher`/`ctx-verifier`, default `CLAUDE_CODE_SUBAGENT_MODEL=sonnet`, `CLAUDE_CODE_SUBAGENT_EFFORT=medium`):
     ```bash
     ctx-optimize delegate claude on --dry-run
     ctx-optimize delegate claude on
     ```
   - Custom model (alias or any future version ID):
     ```bash
     ctx-optimize delegate claude on --subagent-model sonnet --subagent-effort medium
     ```
   - Clean revert at any time:
     ```bash
     ctx-optimize delegate claude off
     ```
3. **Always report restart status clearly:**
   - If `restart_required=true` (`settings.json` `env` or `SessionStart` hook changed): **explicitly tell the user to exit and restart their Claude Code session** so the active session picks up the new `CLAUDE_CODE_SUBAGENT_MODEL`, `CLAUDE_CODE_SUBAGENT_EFFORT`, and `SessionStart` pointer.
   - If `restart_required=false` (only `~/.claude/agents/ctx-*.md` changed): tell the user **no restart is needed** — Claude Code hot-reloads `~/.claude/agents/` automatically within seconds.
