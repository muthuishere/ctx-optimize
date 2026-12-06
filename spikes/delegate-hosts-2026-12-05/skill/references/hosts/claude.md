# Claude Code Host Delegation (`ctx-optimize delegate claude`)

Only read this file when configuring or auditing **Claude Code**.

## 1. Discover live models & current state (never hardcode version numbers)
```bash
ctx-optimize delegate claude models
ctx-optimize delegate claude status
ctx-optimize delegate claude audit --days 14
```
- Prefer stable family aliases (`opus`, `sonnet`, `haiku`, `fable`, `inherit`) so future model releases (e.g. v6) work automatically without config edits.
- Exact model IDs from `models` or any custom string are also accepted.
- If `status` warns about an inverted `advisorModel` (e.g. `fable` under `opus`), surface it to the user.

## 2. Apply or revert idempotently
- Preview first, then apply:
  ```bash
  ctx-optimize delegate claude on --dry-run
  ctx-optimize delegate claude on [--subagent-model sonnet] [--subagent-effort medium] [--force-model]
  ```
- Clean revert (restores pre-existing env keys, deletes only `<!-- ctx-optimize:managed:delegate-host -->` agents and our `SessionStart` hook):
  ```bash
  ctx-optimize delegate claude off
  ```

## 3. Restart rule (Claude Code specific)
- **`~/.claude/settings.json` (`env` or `SessionStart` hook) changed (`restart_required=true`):** tell the user to exit and restart Claude Code so the active session picks up `CLAUDE_CODE_SUBAGENT_MODEL`, `CLAUDE_CODE_SUBAGENT_EFFORT`, and the `SessionStart` pointer.
- **Only `~/.claude/agents/ctx-*.md` changed (`restart_required=false`):** no restart needed — Claude Code hot-reloads `~/.claude/agents/` within seconds.
- Verify live after restart with `/tasks` in Claude Code.
