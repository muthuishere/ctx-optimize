---
name: ctx-optimize-delegate
description: >-
  Hand a substantial, well-specified coding job (multi-file implementation,
  refactor, test writing, OpenSpec apply) to a cheaper configured worker model
  and verify the result. Skip for chat, small edits and anything unspecified.
---

# Delegate implementation work

Use only when the work is large, the acceptance check is runnable, and a worker
model is configured (`ctx-optimize delegate status`). Otherwise do the work yourself.

1. Write the handoff: goal in 1-3 sentences, the file paths that matter, the
   acceptance criteria as commands that exit 0 (tests, build, lint).
2. `ctx-optimize delegate run --task-file <f> --workspace .` (add `--resume <id>`
   to send only the missing requirements to the same worker session).
3. Read the compact report. The worker's own claim is not proof: run the
   acceptance commands yourself.
4. Missing pieces: resume the same session with only what is missing. After 2
   retries, finish it yourself.

Detail on demand: `ctx-optimize delegate help handoff|resume|openspec`.
Nothing here spends money unless the user configured a model.
