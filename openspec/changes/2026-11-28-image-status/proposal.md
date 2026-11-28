# Image copies in status, the size cap and stats; Devin with Claude-only hooks (gap 4, 2026-11-28)

Builds on ADR 55 (image shrink, accepted) and ADR 2026-11-28-devin-double-hook. Owner request 2026-11-28 (via the CEO). ADR 52 (install design: --purge, status) is NOT accepted, so nothing here depends on it.

## Problem
ADR 55 rule 8 was left undone: shrunk copies in `<store>/artifacts/images/` are not shown in `status`, not counted by `compress.max_store_mb`, and image decisions are not in `compress.ndjson`. Also (found live in gap 1): with only the Claude hooks installed, Devin gets no shrink, because Devin matches matchers case-sensitively and the Claude entry matches `Read`, not Devin's `read`.

## Decision
1. **Status** prints `shrunk images: N files, X MB in <dir>` and `status --json` has an `images` block (files, bytes, dir). Absent when there are none; nothing is created.
2. **Cap.** `compress.max_store_mb` counts the whole artifacts directory including `images/`. When over, the oldest first go (text artifacts and images in one age order). Anything under 1 minute old, and the copy just made, stays. After a shrink the hook (and `image shrink`) runs the same enforcement. Age (`keep_days`) already applied to images and still does.
3. **Purge.** No purge or clean verb exists today (the `--purge` of draft ADR 52 is not accepted). **No new verb is added.** Copies leave by age, by the cap, or with the store (`store delete`).
4. **Stats.** One numbers-only `compress.ndjson` event per image read, `kind: "image"`: `from_w/from_h`, `to_w/to_h`, `tokens_before`, `tokens_after` (estimate ceil(w/28)*ceil(h/28)), `reason` = shrunk | small | unsupported | error, plus host and session. Never a path. Reads of non-images produce no row; gif/webp/bmp/tiff/heic reads are `unsupported`. `usage --compress` (text and `--json`) and the `/api/usage` `compress.images` block (and the dashboard compression card) show totals, reasons and the last 10 rows.
5. **Devin with only the Claude hooks.** The Claude entry's matcher becomes `Read|read`. Devin runs it on its `read`. An older `Read` entry of ours is upgraded in place on the next `install`. With Devin's own flagged entry installed too, the existing guard (`--host devin`, ADR devin-double-hook) makes the Claude entry a no-op under Devin, so there is one decision and one stats row. Claude never calls a tool named `read`, so its behaviour is unchanged.

## Not done
- A purge verb (see 3).
- Pasted images and Claude `@file.png` (ADR 55 rules 3 and 4).

## Proof
Unit tests: cap evicts images oldest first and spares fresh ones; stats rows have the right dims and tokens and no path; matcher migration is idempotent. Live (klark session ctx-optimize0test): Claude haiku and Devin read a 1920x1080 PNG; Devin with Claude-only hooks gets 1024x576.
