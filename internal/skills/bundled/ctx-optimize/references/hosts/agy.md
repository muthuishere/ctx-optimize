# AGY (Google Antigravity CLI): EXPERIMENTAL

- Instructions: reads `AGENTS.md` / `GEMINI.md` (workspace and `~/.gemini`). `ctx-optimize init` already writes the AGENTS.md block.
- Compression: `ctx-optimize config input-compress on` installs a PostToolUse hook (owner `ctx-optimize` in `~/.gemini/config/hooks.json`). A big command or file result arrives as a short preview with `Original: <path>`; read a range with `ctx-optimize read-lines <path> --from N --to M`.
- Delegation: `ctx-optimize config output-delegate on --agy` (or `delegate agy on`) writes ctx-scout, ctx-builder, ctx-researcher and ctx-verifier into `~/.gemini/config/agents`; start one with `invoke_subagent`. New sessions see them.
- Off unless the user asks: image shrink (`config input-compress agy-image on`; no token saving measured) and the large-read gate (`config shunt on`).
- `ctx-optimize uninstall` restores `hooks.json`; `delegate agy off` removes the agents.
