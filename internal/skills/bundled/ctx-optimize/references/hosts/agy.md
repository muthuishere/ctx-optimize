# AGY (Google Antigravity CLI) — EXPERIMENTAL

- Instructions: reads `AGENTS.md` / `GEMINI.md` (workspace and `~/.gemini`). `ctx-optimize init` already writes the AGENTS.md block.
- Compression: `ctx-optimize config input-compress on` installs a PostToolUse hook (owner `ctx-optimize` in `~/.gemini/config/hooks.json`). A big tool result arrives as a short preview with `Original: <path>`; read a range with `ctx-optimize read-lines <path> --from N --to M`.
- AGY already cuts very long outputs itself and keeps the whole in its own brain directory; the preview is made from that whole output.
- Not available on AGY today: image shrink, routing/shunt, delegation. Do not expect them.
