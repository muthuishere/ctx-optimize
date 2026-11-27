# ADR 55 implementation: real-hook e2e (2026-11-27)

`CASES='.*-product' bash e2e/images/run.sh` in klark session ctx-optimize0test: the binary is built from this branch, `install --claude --devin --compress` writes the hook entries into a throwaway HOME, real interactive Claude (haiku) and Devin (free plan) read a 1920x1080 PNG. Dims are what the host itself stored. Devin's baseline (no hook) is 1344x756, Claude's 1920x1080 (spike matrix, same folder).

| host | arrival | technique | original | final dims the host stored | original restored | event order |
|---|---|---|---|---|---|---|
| claude | tool | product | 1920x1080 | user:1024x576 | yes | SessionStart UserPromptSubmit PreToolUse PostToolUse Stop |
| claude | atpath | product | 1920x1080 | attachment:1920x1080 | yes | SessionStart UserPromptSubmit Stop |
| devin | tool | product | 1920x1080 | tool:1024x576 | yes | SessionStart UserPromptSubmit PreToolUse PostToolUse x3 Stop |
| devin | atpath | product | 1920x1080 | tool:1024x576 | yes | SessionStart UserPromptSubmit PreToolUse PostToolUse x6 Stop |

Devin tool-read was re-run after tightening the Devin matcher to `read` (the tool name seen in the host's own events): tool:1024x576. Original file sha256 + mtime unchanged in every case. Claude `@path` stays 1920x1080 (the documented limitation: the host attaches before any hook runs).

| host | baseline stored | with hook | image tokens (ceil(w/28) x ceil(h/28)) |
|---|---|---|---|
| Claude Read | 1920x1080 | 1024x576 | 2,691 → 777 (3.5x less) |
| Devin read | 1344x756 | 1024x576 | 1,296 → 777 (1.7x less) |
