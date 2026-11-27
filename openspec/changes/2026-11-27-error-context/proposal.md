# ADR 53: error context and a 100-line preview budget

Status: ACCEPTED 2026-11-27. The owner set the budget as a global config value, default 100; the open questions take the proposed defaults. Owner direction 2026-11-27: "start, middle and final, and errors across, with line numbers; we can send 100 lines total". Builds on ADR 39 and ADR 51; the artifact format and read-lines are unchanged.

## Model (unchanged)
Command output is what the model receives. The full output is saved byte-for-byte as an artifact. The model gets a preview: the start, the middle and the end, plus the errors from anywhere in the output, every line verbatim with its original line number, "..." where lines were omitted, and the read-lines hint.

## Problem
- An error line is kept alone. The cause just before it and the stack trace just after it are lost (only a failing test keeps its next 6 lines, smart.go:191).
- Warnings, and even "passed"/"success" lines, count the same as errors (compress.go:51). The cap keeps the first 20 and last 20 of those lines, so warnings can push a real error out.
- "The smaller preview always wins" drops errors: a failing pytest keeps 43 of its 123 error lines.

## Decision (proposed)
1. **A budget of 100 preview lines** (global config `ctx-optimize config compress.max_lines N`, default 100; audited like every config set), instead of the 40-diagnostic cap. The size gate stays "smaller than the input". It is no longer "smaller than the generic preview".
2. **Fill order, until the budget is spent:**
   1. Start 3, middle 3 and end 3 (always kept).
   2. Error blocks, each with 3 lines before and 4 after, extended over a following stack trace (indented lines, `at …`, `File "…"`, `goroutine`, `Caused by`) up to 20 lines per block. Error words: error, fatal, panic, exception, traceback, failed, failure, segfault, aborted, assertion, denied, refused, timeout; plus compiler `path:line: error`.
   3. Warning blocks: the line plus 1 after. Identical warnings collapse to their first line plus "xN identical, lines A-B".
   4. Verdict lines (passed, succeeded, success, summary).
3. **Over budget:** keep whole error blocks, the first and last ones first (cause and verdict), then fill the rest from the middle outward. Never cut a block in half. The omitted ranges are visible through "..." and line numbers, and are recoverable with read-lines.
4. Overlapping blocks merge. Lines stay in original order.
5. The type-aware shapes (ADR 51) use the same budget and block rules.
6. **Rare lines fill what is left (owner, 2026-11-27).** After the start/middle/end lines and the error, warning and verdict blocks are placed, the remaining budget goes to the RAREST lines of this output, not more of the middle. Each line is tokenized into words with numbers, hex, UUIDs and timestamps normalized (digits become `#`, a long hex run one `#h` token) so counters do not make every line unique; lines identical after that normalization count once. A line scores the mean IDF of its tokens over the distinct lines of this output; the top lines by score are kept (ties to the lower line number), then everything is printed in original order. Pure arithmetic over the text: deterministic, no model, no dependency (the tokenizer is local to `internal/compress`, not `internal/query`: it needs the normalization and must not pull the graph packages in).
7. **Warning forms** (owner, 2026-11-27), whole words, any case: warn, warns, warning, warnings, deprecated, deprecation, `[WARN]`, `level=warn`, `severity: warning`, `npm WARN`, rust `warning[E…]`, compiler `path:line: warning`, any `*Warning` word (DeprecationWarning, UserWarning) and logcat `W/Tag(`. A line with an error word is an error, not a warning.
8. **Budget counts content lines.** The 100 counts preview lines that show original text. The "..." gap lines, "xN identical" markers and the hint are not counted.

## Tests
- Fixtures (all in `internal/compress/error_context_test.go`): a go panic with a goroutine trace, a Python traceback, a Java "Caused by" chain, a compiler run with 200 warnings and 1 error, and pytest-failing (the 123-line case).
- Assertions:
  - each error's 3 before and 4 after are present
  - the error survives 200 warnings
  - the preview is at most 100 lines (plus the hint) and always smaller than the input
  - the output is deterministic
  - CPU time is no worse than the current main on the 900k / 500k / 1M benchmark inputs
- For every fixture: each `N | text` equals line N of the saved artifact (read through the read-lines code path), and read-lines over every "..." gap returns exactly the omitted lines, none of which is shown. The first gap is the one the hint names.
- Warning forms fixture (all forms of decision 7, plus false-positive lines), the 200-identical-warnings collapse, a 500-line "connected ok" log with one odd line that must be kept (decision 6), and a numbers/hex/timestamps log where the rare line wins.
- The word scanner is pinned against the regexps it replaced (`diag_oracle_test.go`).
- `task golden` runs on top of that.

## Consequences
- A tool result under about 100 lines of short lines no longer compresses: the preview would be the whole output, so it passes through ("smaller than the input" is the only gate).
- Measured CPU (best of 3, same machine, load ~5.8): 900k unique log lines 5.7 s on main, 1.2 s here (a hand-written scanner replaces three regexps); 500k cycling lines 0.62 s, 0.055 s; 1M identical lines 8-10 ms on both.

## Settled defaults
1. 100 is a hard ceiling. One error block is capped at 20 lines.
2. A warning gets its own line plus 1 after.
