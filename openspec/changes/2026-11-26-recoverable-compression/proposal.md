# ADR 39 — recoverable deterministic compression of large tool outputs (issue #24)

Status: ACCEPTED — owner direction 2026-11-26 ("start implementing issues #24, #25, #26 now"). Local commits only; push is the owner's call.

## Problem
A tool result of thousands of lines costs context an agent rarely needs in full, and truncating it loses the one
line that mattered. A model summary would be a model call and a second source of truth.

## Decision
`ctx-optimize compress` (stdin or `--file`) and `read-lines`, one implementation (`internal/compress`) that the
post-tool hook of issue #26 calls too. No model, no per-command parser, no external compression dependency.
- Passes through unchanged: output of at most `lines` lines (default 25) AND at most `bytes` (default 8192; the guard
  for very long lines); every `ctx-optimize` command (matched per simple command, so `cd x && ctx-optimize q | head`
  counts) however large; a result that already names one of our artifacts (no recursion); binary output (a NUL byte or invalid UTF-8); a newline counts as a command separator when matching `ctx-optimize`; a preview that would not be
  smaller than the input (sized before anything is written, so no artifact is created for it); any storage error.
- Otherwise the exact original is saved byte for byte to `<store root>/artifacts/<sha256[:16]>.txt` (dir 0700, file
  0600, content-addressed so the same output is one file, files untouched for `keep_days` (7) removed on write) and the
  result becomes: first three, middle three, last three lines plus every diagnostic line (error, warning, exception,
  failed, passed, success ... whole-word, case-insensitive; at most 40, first and last half kept), each as
  `N | verbatim text` with its original line number, `...` between omitted regions, no counts or prose, then
  `exit status: N` only when the caller supplied the real status (never inferred), `Original: <path>` and one
  `read-lines` command for the first omitted range (or the whole text when only a long line was clipped), always printed. A preview line over `line_bytes` (400) is clipped at a rune
  boundary with `…`; the exact line stays recoverable.
- `read-lines <artifact> --from N [--to M]` returns exact lines with numbers, never recompressed, and reads only
  files inside the artifact directory (symlinks and `..` refused): it is a recovery verb, not a file reader.
- Tuning: global config `compress.lines|bytes|line_bytes|keep_days` (`ctx-optimize config compress.lines 40`);
  flags override per call. Artifacts hold the command output verbatim and stay local; telemetry is unchanged
  (counts only, never content).

## Rejected
A summary or any model step (out of scope); a per-tool parser framework; compressing `ctx-optimize` output (the graph
answers are already filtered); a total-lines or omitted-lines count (the issue forbids it).

## Verification
internal/compress tests: first/middle/last/diagnostics on the issue's 1000-line example, overlap dedupe, threshold
boundary, long-line guard with multibyte runes, exact byte recovery, exit status stated not inferred, ctx-optimize
bypass forms, no recursion, storage failure returns the original, path-escape and symlink refusal, pruning;
internal/app tests drive the verbs end to end. `task ci` green.
