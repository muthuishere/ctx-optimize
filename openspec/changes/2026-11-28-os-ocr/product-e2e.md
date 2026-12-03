# ADR 56 product e2e: the PRODUCT hook in image-mode ocr on real hosts (2026-12-03)

Built from branch feat/image-ocr. The real `ctx-optimize hook pre-tool` (not the spike's hook.py) runs with `image-mode ocr`, the
OS OCR engine, audit on, one throwaway store per case. Mac: `OCR_ONLY=1 bash e2e/images/run.sh` in klark session ctx-optimize0test
(Claude Code haiku, Devin free plan); the guard line says the owner's real config, audit log and Claude/Devin settings were UNCHANGED.
Windows: `bash e2e/images/run-windows.sh` (windows/amd64 binary, Claude Code haiku `-p`, through agentbus, nothing installed there).
Verdicts come from `e2e/images/ocr_assert.py`, from the hook's own compress.ndjson rows (numbers only), the host's stored dims and the answer.

Pass rule per case: exactly ONE card row (a second one is the loop), no fallback to shrink; code: the code is in the answer;
colour: "red" in the answer and a copy was read; full: the code is in the answer, the 100% copy was read, and the host stored a full-resolution
image (Claude 1920 wide; Devin at least its own cap, 1344).

## Mac, Claude Code haiku (final run)

| case | verdict | card rows | copies read | stored dims | OCR ms |
|---|---|---|---|---|---|
| code | PASS | 1 | 25% | 476x280 | 412 |
| colour | PASS | 1 | 25% | 476x280 | 352 |
| full | PASS | 1 | 100% | 1920x1080 | 428 |

## Mac, Devin free (SWE-2.1 Medium)

| case | verdict | card rows | copies read | stored dims | OCR ms |
|---|---|---|---|---|---|
| code | PASS | 1 | 100% | 1344x756 | 499 |
| colour | PASS | 1 | 25% | 476x280 | 342 |
| full | PASS | 1 | 100% | 1344x756 | 286 |

## Windows (windows/amd64 binary, Windows.Media.Ocr in-process, Claude haiku)

| case | verdict | card rows | copies read | OCR lines | recommended |
|---|---|---|---|---|---|
| code | PASS | 1 | 25% | 1 | 25% |
| colour | PASS | 1 | 25% | 1 | 25% |
| full | PASS | 1 | 100% | 1 | 25% |

(The card's OCR ms is absent there: the runner calls `image card` first, so the hook reuses the cached card. `ocr-check` on that PC: 183 ms.)
The windows/arm64 binary also passed the code case natively on that PC (it is ARM hardware; the amd64 runs are emulated).

## What the runs showed
- The card reaches both hosts and Claude/Devin answer from it; Devin, as in the spike, does not trust OCR text alone: on the code question it still read a copy (50% in the first run, 100% in the last).
- First Devin full run: 2 card rows: the model re-read the original path (it knows it from the prompt), got the card again, then opened the 100% copy. No infinite loop, but one wasted read.
  Both default templates now say "reading the original file again only returns this card: the full-resolution picture is the last entry". After that, 1 card row.
- Two Devin cases once returned an empty answer with 0 rows: the agent never ran (the known first-prompt detection lag); they passed on a rerun. Not a product failure, but not hidden either.
- Devin's own stored cap varied between runs (1344x756, 1568x882), so the assertion is "at least 1344 wide", not exact.
- Not verified: WSL (no WSL on any machine here).
