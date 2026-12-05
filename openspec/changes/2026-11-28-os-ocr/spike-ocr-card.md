# Spike: OCR card + variant menu (ADR 56, 2026-12-03)

Run: `CARD_ONLY=1 bash e2e/images/run.sh` (**ran in klark session muthuoss, NOT ctx-optimize0test**: this shell had KLARK_SESSION=muthuoss exported, and run.sh honours it. The results stand; the session rule was broken. Later runs pin KLARK_SESSION=ctx-optimize0test. branch spike/image-ocr-card). Hook: e2e/images/hook.py mode `pre_card`. It runs `aos ocr --json` (0.56 s on a 1920x1080 PNG), makes 25% gray, 25%, 50% and recommended variants with magick, writes card.md, and rewrites the Read to it. Variant paths pass through. Image: 1920x1080 with the text "IMG-NNNN" and a red circle.

| host | question | what happened | answer | pixels stored |
|---|---|---|---|---|
| Claude haiku | the code in the image | read the card only | IMG-8832, correct | none (0 image tokens; baseline 2,691) |
| Claude haiku | the colour of the circle | read the card, said "OCR only picked up text, I need the pixels", then read the 25% colour variant itself (the hook passed it through) | red, correct | 476x280 (~170 tokens; baseline 2,691) |
| Devin SWE-2.1 Medium (free) | the code in the image | read the card, said "The OCR only found a title", read the card again, then read the 50% copy | IMG-9882, correct | 952x532 (~646 tokens; baseline 1,296) |
| Devin SWE-2.1 Medium (free) | the colour of the circle | read the card, said "I need the pixels", read the 25% colour copy itself (passed through) | red, correct | 476x280 (~170 tokens) |

## Findings
- (a) The card reaches Claude through PreToolUse updatedInput, and Claude answers from the OCR text alone.
- (b) Claude picks a variant on its own when the text isn't enough. It chose the colour copy over the gray one, and the pass-through rule worked (no loop).
- The recommended scale bottomed out at 25%, because the 146 px text needs only 10%. So the floor needs its own setting, and the recommended entry must merge with an equal menu entry (the card listed "25% (recommended)" twice: a spike bug).
- Devin did NOT trust OCR text alone for the code question. It treated the single line as a "title" and read the pixels anyway. So the card's wording decides how much is saved, which supports the configurable template. The default text should say plainly that the OCR is the full text of the image.
- Devin's first case flaked once: klark reported agent_not_found because detection lagged. It passed on the rerun.
- **Windows (muthukumara7b6b, amd64, through agentbus), Claude Code 2.1.319 haiku, `claude -p`, OCR = Windows.Media.Ocr through aos v0.21.0 (release zip, sha256 matched checksums.txt), run from a temp dir; nothing installed:**
  - code question: the card reached the model (OCR read "IMG-7319" exactly), and it answered IMG-7319 with **no pixels read**. It called Read on img.png twice and got the card both times.
  - colour question: card, then it read v25.png itself (passed through), and answered red.
  - The hook ran under Windows Claude's hook runner with `python hook.py` relative to the project directory. The first two runs failed only because of a format-string bug in the spike's hook.
  - Same result as on the Mac, so the PreToolUse card redirect works on macOS and Windows.

## Library spike: `github.com/muthuishere/aos/ocr` v0.21.0 as a Go import (2026-12-03)
- **API:** `ocr.RecognizeFile(path, ocr.Options{}) ([]Line, error)`. Each Line has Text plus a box (X, Y, W, H), which gives the minimum line height the recommended size needs. It returns ErrUnsupported on Linux outside WSL.
- **Builds:** CGO_ENABLED=0 builds work for darwin/arm64, darwin/amd64, windows/amd64 and linux/amd64 (a probe binary of about 4 MB each).
- **Runs, with no aos installed:**
  - Mac (Vision): "IMG-4242", 234-319 ms
  - Windows (Windows.Media.Ocr, through agentbus): "IMG-7319", 215-238 ms
- **Cost in ctx-optimize:** a temporary probe import made the main binary 54,670,530 → 54,889,394 bytes (+214 KB, +0.4%). New modules: ebitengine/purego v0.11.3, muthuishere/aos v0.21.0, golang.org/x/image v0.24.0; x/sys was already a dependency. The probe was reverted and go.mod/go.sum restored.
- **Verdict:** import the library and don't copy the code. Users install nothing on macOS or Windows; only WSL needs aos.exe on the Windows side.

## Card wording re-run (Devin)
The card header changed to "this is the COMPLETE text in the image, read by OCR; answer text questions from it".
- Devin still looked at pixels for the code question, but chose the 25% copy (~170 tokens) instead of the 50% copy (~646).
- Claude didn't need any pixels with either wording.
- So the wording reduces Devin's cost but doesn't remove it. This is why the template must be configurable per host. The A/B should try a host-specific default for Devin.
