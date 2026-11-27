# ADR 51 (DRAFT) — smart preview: type-aware, run-collapsing previews for compress

Status: ACCEPTED — owner delegated the open calls 2026-11-27 ("decide, don't wait"). Implemented on feat/smart-preview; local commit only, no push (CLAUDE.md change flow: ADR -> discuss -> openspec final -> code). Builds on ADR 39 (`2026-11-26-recoverable-compression`). Does not change artifact format or read-lines behaviour.

## Problem
ADR 39's preview is shape-blind: first three, middle three, last three, plus whole-word diagnostic lines. That is correct but crude. A 2,000-line "connection refused" loop costs 40+ preview lines of identical text, a `go test` run shows the failing test only if its name happens to match a diagnostic word, and a compiler run shows no grouping by file.

## Decision (proposed)
1. **Shape detection from content, not the command.** A cheap, deterministic classifier over the lines picks one of:
   - `test-run` (go test, jest/vitest, pytest markers such as `--- FAIL:`, `FAIL\t`, `✕`, `FAILED tests/…`, `=== short test summary`): preview = each failing test name + its first assertion/error lines + the pass/fail summary line.
   - `diagnostics` (compilers, linters: `path:line:col: error|warning`): preview = counts per file, then the first N diagnostic lines per file, each verbatim with its original line number.
   - `listing` (ls, find, git log, grep -rn: many lines of the same shape): preview = total count is NOT allowed by ADR 39 (no counts) -> see open question 2; first N and last N lines.
   - `generic`: ADR 39 selection, unchanged.
   Detection is order-fixed and falls back to `generic`; the shape is never trusted over the bytes (a mis-detected shape can only change which lines are shown, never drop a diagnostic line).
2. **Run collapsing.** A run of consecutive lines identical after normalising digits/hex/UUIDs is one preview line: `1204-3203 x2000 | connection refused (host=…)`. Original line range and the repeat count are kept. A run never merges across a diagnostic change.
3. **Verbatim lines with original numbers and the read-lines hint** stay exactly as ADR 39 (the collapsed line is the only non-verbatim form, and it states its range).
4. **Every diagnostic line survives.** A line matching the ADR 39 diagnostic words is either shown verbatim or is a member of a collapsed run whose text is shown with its range. The 40-diagnostic cap of ADR 39 is removed for `diagnostics` shape only if the size table still shrinks.
5. **Never larger than the input.** Sized before writing, as today.
6. **Config opt-out per kind** in the global config: `compress.smart.test_run|diagnostics|listing|collapse` (default on); `off` restores ADR 39 selection exactly.

## Decisions (owner answers, 2026-11-27)
1. A collapsed run keeps its FIRST and LAST line verbatim with original line numbers and a marker `  xN identical, lines A-B`, so a diagnostic inside it is recoverable. Only EXACTLY identical lines collapse (no digit/hex masking in v1); runs of at least 3.
2. No total-lines or omitted-lines counts (ADR 39). A repeat count on a collapsed run is allowed. Listing shape = first 5 + last 5 with original numbers; no total.
3. Fixtures live in `internal/compress/testdata/` (8 files, 2–30 KB each), tested under `go test`, not `task golden`.
4. Each shape has an opt-out in global config: `ctx-optimize config compress.smart.{test_run,diagnostics,listing,collapse} false` (default on).
5. A smart preview is used only when it is smaller than the generic ADR 39 preview and than the input; otherwise the generic one wins.

## Implementation notes
- `internal/compress/smart.go`: `Classify` (test-run > diagnostics > listing > generic; order is fixed, detection is from content only), `SmartKeep` (no diagnostic cap for smart shapes), `Render` (runs collapsed; with collapse off it is byte-identical to ADR 39 `Preview`, tested).
- `Process` builds the smart and generic candidates and keeps the smallest one that is smaller than the input.
- **Not done:** grouping diagnostics by file with per-file counts. A header line would break "every preview line is verbatim with its line number", so diagnostics are kept in original (already file-grouped) order.
- **Known gap:** the ADR 39 generic cap (40 diagnostics) still applies when the generic candidate wins. On `pytest-failing.txt` the smart candidate keeps all 123 diagnostic-word lines, but it is larger than the generic one, so the generic (43 kept) is returned. The owner rule "smaller than generic" wins over "keep every diagnostic"; the owner should decide whether to raise the generic cap instead.

## Size/quality table (`go test ./internal/compress -run Report -v`, fixtures in testdata)
Diagnostics surviving = diagnostic-word lines recoverable from the chosen output (shown verbatim, or inside a collapsed run whose first and last lines are shown).

| fixture | shape | bytes in | bytes out | diagnostic lines | surviving |
|---|---|---|---|---|---|
| refused-loop.txt | generic (collapsed) | 21136 | 630 | 301 | 301/301 |
| gotest-failing.txt | test-run | 9534 | 692 | 3 | 3/3 |
| jest-failing.txt | test-run | 2426 | 734 | 3 | 3/3 |
| pytest-failing.txt | test-run | 5858 | 2676 | 123 | 43/123 (fallback, see known gap) |
| gcc-build.txt | diagnostics | 5947 | 3334 | 34 | 34/34 |
| ls-long.txt | listing | 17756 | 888 | 0 | n/a |
| grep-rn.txt | listing | 30002 | 1023 | 0 | n/a |
| git-log.txt | generic | 17125 | 570 | 0 | n/a |

Every output is smaller than its input. Every preview line is checked verbatim against the original in the tests.

## Verification plan (once agreed)
- Fixtures per shape under `internal/compress/testdata/`, small (< 8 KB each), realistic (go test -v failure, jest failure, pytest short summary, gcc/clang/eslint output, ls -la / find / git log / grep -rn, connection-refused loop).
- Size/quality table in this ADR: bytes in, bytes out, every diagnostic line survived (yes/no), per fixture.
- `task ci` green; independent read-only reviewer on `git diff main...HEAD`.

## Size/quality table
TBD — filled after implementation, from the fixtures. No numbers are claimed before they are measured.
