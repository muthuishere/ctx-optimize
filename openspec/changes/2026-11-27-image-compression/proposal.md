# ADR 55 (DRAFT): smaller images for the model (Claude Code and Devin)

Status: ACCEPTED 2026-11-27 (owner: "yes please work on it"; defaults: edge 1024, OCR later, paste feature handed to klark as a separate proposal). Evidence: spike-devin-images.md in this folder (30 real interactive cases through klark, e2e/images/run.sh). Cost reference (Anthropic vision docs): tokens = ceil(w/28) x ceil(h/28), at most 4,784 on Claude 4.7+, where a long edge over 2,576 px is downscaled first. A 1920x1080 image costs about 2,691 tokens; at 1024x576 it costs about 777 (3.5x less).

## Decision (proposed)
1. **The agent reads an image file (Claude Read, Devin read/view_image).**
   - A PreToolUse hook rewrites `updatedInput.file_path` to a resized copy in `<store-root>/artifacts/images/<sha>-<edge>.png` (VERIFIED on both hosts).
   - The user's file is never touched, so no in-place swap is needed (the spike's own recommendation).
   - The copy is resized only when the long edge is over `compress.image_max_edge` (default 1024, global config).
   - Pure Go (image/png, image/jpeg, x/image/draw CatmullRom). PNG stays PNG. JPEG is re-encoded at quality 85. GIF and WebP pass through unchanged.
   - It is deterministic: the same input and edge give the same bytes, cached by sha.
2. **Devin `@file.png`.** Devin doesn't attach the file itself; the model calls read after the hook runs, so rule 1 covers it (VERIFIED: 960x540).
3. **Claude `@file.png`: not possible.** Claude attaches the file before any hook runs (LIMITATION, verified). Documented, with the advice "ask the agent to read the file instead of @-mentioning it".
4. **Pasted images: not possible in ctx-optimize.** No hook sees the bytes on either host. The only working point is replacing the clipboard before Ctrl+V (VERIFIED: 960x540 on both). That is a KLARK feature, proposed separately to the klark repo:
   - remote mode already intercepts Ctrl+V (src/client/clipboard_images.rs)
   - local panes would need the same interception
   - it would call `ctxo image shrink <png>` so the same resize rule applies
5. **New verb `ctxo image shrink <file> [--edge N]`**:
   - prints the path of the resized copy
   - it is the shared primitive for the hook, klark and scripts
6. **Not used:**
   - PostToolUse replacement. Claude ignores it for Read; Devin removes the image entirely, which loses it.
   - deny. It loses the image.
7. **OCR is not in v1.**
   - It loses diagrams and layout, and the only offline engines (tesseract, macOS Vision) are external.
   - It could come later as an opt-in companion-side step that adds the text next to the smaller image.
8. **Saved copies** follow ADR 54 rule 7: keep_days, the size cap, status, and --purge.

## Implementation (2026-11-27)
Shipped in internal/imgshrink (stdlib only: x/image is not in go.mod, so no dependency was added; an exact integer area-average filter instead of CatmullRom, because integer math is byte-identical across platforms), internal/app/hook_pretool.go, internal/app/image.go, internal/skills/hooks_image.go. Real-host numbers: product-e2e.md. Not done: the `--purge` and `status` parts of rule 8 (copies age out after compress.keep_days); per-decision stats lines for images.

## Tests
- Go unit tests: resize bounds, aspect ratio, deterministic bytes, pass-through under the edge, GIF/WebP untouched, a corrupt file passes through.
- Hook payload tests per host.
- e2e/images/run.sh extended so the real product hook (not the spike hook) gives the expected dims on both hosts.
- A perf pin: a 4K PNG resized in well under 200 ms.

## Open questions for the owner
1. Default edge 1024? Devin's own floor is 1024; text-heavy screenshots may need 1280-1568.
2. Should I hand the paste feature (rule 4) to the klark agent now?
3. OCR later, or not at all?
