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

## 2026-12-04 follow-up: Claude text-first, the Devin flakes, the load flake (branch feat/image-ocr)

Final Mac matrix on HEAD, klark session ctx-optimize0test, each case 3 times (`OCR_ONLY=1 REPEAT=3 bash e2e/images/run.sh`; rows in
`e2e/results/images-2026-12-04-19033.ocr.ndjson`):

| host | case | pass | card rows | pixel copies read (per run) | tries needed |
|---|---|---|---|---|---|
| Claude haiku | code | 3/3 | 1,1,1 | none, none, none | 1,1,1 |
| Claude haiku | colour | 3/3 | 1,1,1 | 25%, 25%, 25% | 1,1,1 |
| Claude haiku | full | 3/3 | 1,1,1 | 100%, 100%, 100% | 1,1,1 |
| Devin free | code | 3/3 | 1,1,1 | 50%, 25%, 25%+100% | 1,2,1 |
| Devin free | colour | 3/3 | 1,1,1 | 25%, 25%, 25% | 1,1,1 |
| Devin free | full | 3/3 | 1,1,1 | 100%, 100%, 100% | 1,1,1 |

Before the wording change Claude read the 25% copy on the code question in every run I have rows for (the three 2026-12-03 Mac matrices and the first run today).
Windows (Claude haiku through agentbus, node muthukumara7b6b): NOT re-run, the listener was already stale 5h47m when first checked on 2026-12-04 (`agentbus list`: "none alive"), and still was at the end of the session. The 2026-12-03 Windows rows predate these changes.

1. **Claude read pixels on the pure-text question.** Not the "re-reading the original returns the card" sentence: the card also said "or when exact characters matter
   (OCR can misread)" and "Recommended: the 25% copy (~170 tokens)". Claude's own words: "OCR can misread characters, so I'll check the pixels". With the spike wording
   plus the Recommended sentence the 25% copy was still read; with the same wording minus that sentence, 3/3 runs read no pixels (`CARD_TEMPLATE_FILE` experiment). The
   no-loop note now lives on the full-resolution menu entry. The Claude code case now FAILS the assertion if any copy is read.
2. **Devin colour failure (card rows 0, empty answer).** The harness, not the product: no hook event of any kind (not even SessionStart), 4x `agent_not_found`. Two causes in
   the runner: `klark agent start` answered `agent_pane_busy` while a fresh pane's shell was starting (output was discarded), and `agent_name_taken` (the fixed agent name "a" was held by
   another run in the same session). Fixed: retry the start, unique names, whole-case retries, a case that still never ran is HARNESS. Devin code case afterwards: 5/5 first-try runs on its own, and one retry in the last matrix.
3. **Devin full, card rows = 2.** One assistant turn with two parallel tool calls on the same path, `read(file_path)` and `read(file_path, image_size: "full")` (Devin's session db);
   both got the card. It is not a re-read, so no card wording can prevent it, and the hook cannot tell it from a re-read. A pass-through for `image_size: "full"` was built, then reverted: Devin once set
   `image_size: "full"` on its first read of a plain code question, and the pass-through served ~1,296 tokens of pixels instead of a ~270-token card (a run FAILED with card rows 0). The assertion
   now counts rows inside one 2 s burst as one turn ("2 (parallel)"); a later second card is the loop and still fails.
4. **Load flake in `task ci`.** Wall-clock ceilings, none of them ours: `TestPerf4K` (400 ms for ~130 ms of CPU work: 465 ms to 1.6 s wall under cross-builds, 11 of 12 runs failed under 2x
   CPU oversubscription) and the 100-table mapping tests in internal/sources/connectors (50 ms budget for ~1 ms: 53-125 ms seen, MSSQL and MySQL). The load run's other failure, a 10-minute timeout in
   internal/app, is only `-count=3` on a 200 s package. Fixes: TestPerf4K judges CPU time (187-253 ms under the same load), the mapping tests take the best of five. Under the same load: 48 of 48 runs pass;
   the ADR 56 packages (imgocr, imgcard, app OCR tests) were already stable (12 runs each under 2x oversubscription). I cannot prove which of these tripped in the one original `task ci` run.
5. **Guard trip, unattributed.** In the last matrix the tripwire reported the owner's real `~/.claude/settings.json` changed at 18:16:57 IST (cell devin-ocr-code-r3). All 58 pinned binary calls used stores under the
   run's temp dir; the hosts under test ran with project-only settings; many other Claude processes were live on the machine. The matrix results are unaffected, but the run did not end guard-clean.
