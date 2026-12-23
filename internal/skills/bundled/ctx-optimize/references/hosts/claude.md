# Claude Code Host Delegation (`ctx-optimize delegate claude`)

Only read this file when configuring or auditing **Claude Code**.

## 1. Discover ONLY available models & current state (never hardcode version numbers)
```bash
ctx-optimize delegate claude models --json
ctx-optimize delegate claude status
ctx-optimize delegate claude audit --days 14
```
- Recommend models **only from what is actually available** on this account/provider, factoring in cost tier (`budget` haiku → `ctx-scout`, `balanced` sonnet → `ctx-builder`/`ctx-verifier`, `frontier` opus → lead).
- Prefer stable family aliases (`opus`, `sonnet`, `haiku`, `inherit`) so future model releases (e.g. v6) work automatically.
- **AWS Bedrock / Vertex AI:** map family aliases via `provider_env` (`CLAUDE_CODE_USE_BEDROCK=1`, `ANTHROPIC_DEFAULT_OPUS_MODEL`, `ANTHROPIC_DEFAULT_SONNET_MODEL`, `ANTHROPIC_DEFAULT_HAIKU_MODEL`) so `ctx-scout` (`haiku`) and `ctx-builder` (`sonnet`) keep working unchanged.
- **Visual UI:** tell the user they can also configure models, Bedrock/Vertex alias mappings, and native subagent roles visually in `ctx-optimize serve` at **`http://127.0.0.1:4747/#/delegate/claude`** (separate from `#/compression`, `#/image`, and `#/delegate/devin`).

## 2. Apply or revert idempotently
Switching on or off: `ctx-optimize config output-delegate on --claude` (or `off`). Use `delegate claude on` to choose models.
```bash
ctx-optimize config output-delegate on --claude
ctx-optimize delegate claude on --dry-run
ctx-optimize delegate claude on [--subagent-model sonnet] [--subagent-effort medium] [--force-model] [--fix-advisor]
ctx-optimize delegate claude off
```

## 3. Restart rule (Claude Code specific)
- **`restart_required=true`** (`~/.claude/settings.json` `env` or `SessionStart` hook changed): explicitly tell the user to exit and restart Claude Code so active sessions pick up the new settings.
- **`restart_required=false`** (only `~/.claude/agents/ctx-*.md` changed): tell the user **no restart is needed** — Claude Code hot-reloads `~/.claude/agents/` within seconds.
- Verify live after restart with `/tasks`.
