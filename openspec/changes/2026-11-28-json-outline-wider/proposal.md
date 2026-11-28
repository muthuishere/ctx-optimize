# JSON outline for pretty JSON and NDJSON (owner-directed, 2026-11-28)

## Problem
ADR 54's JSON outline fires only for ONE JSON document on at most 3 lines. Pretty-printed
JSON (curl | jq, gh api, kubectl -o json) and NDJSON (logs, jq -c, docker events) fall
through to the generic line preview, which shows the first/last lines of a structure and
says nothing about its shape or where its errors are.

## Decision
Order in `compress.Decide` (first match wins, each falls through if it does not save bytes):
1. One-line JSON (ADR 54 s5, unchanged): outline + pretty sidecar.
2. **Whole multi-line JSON value** (trimmed text starts `{`/`[`, ends `}`/`]`, `json.Valid`):
   the same outline (depth 3, array lengths, first 3 items of each top-level array). Every
   entry carries `Lnn` = the line in the ORIGINAL where its key ends; every sample its
   `Lstart-Lend` span. No sidecar: the original is already line-addressable, so
   `read-lines <original> --from N --to M` works directly.
3. **NDJSON**: >= 3 records and >= 90% of the non-blank lines each a JSON object (the first
   must be). Preview: key union in first-seen order with types and `count/records`; the first
   3 and last 3 records verbatim as `N | line`; every error-ish record as `N | line` until the
   100-line budget, then one marker with the count and the range of the rest. Error-ish =
   `level`/`severity`/`lvl` in error|warn|fatal|critical|panic…, a non-empty `error`/`err`
   key, or `status`/`status_code` 400..599. The read-lines hint starts at the first error.
4. Anything else (near-JSON, truncated JSON, a text header before JSON): the generic preview.

NDJSON uses `json.Valid` per line plus a hand-rolled top-level field scanner (validated input
only) — no maps per record, one pass.

## Measured (M5 Pro, load ~5, go test -bench, 3x)
- one-line 10 MB JSON: 185 ms (baseline HEAD 184 ms) — unchanged path.
- small 4 KB text result: 0.14 ms Decide (baseline 0.17 ms).
- 2 MB pretty API response: 19 ms. 500k-line NDJSON (44 MB): 200 ms.

## Proof
Fixtures built in code (`internal/compress/json_wide_test.go`): 2 MB pretty API response,
kubectl-style List, 50k-line NDJSON with errors, near-JSON / truncated / header+JSON /
mostly-text fallbacks. On every fixture, every line number the preview prints is checked
through Open+Range (read-lines) against the original. Live: Claude (haiku) and Devin in
the klark session ctx-optimize0test curl a local http.server.

## Live finding (2026-11-28, ctx-optimize0test)
Claude Code 2.1.332 persists a Bash result whose ORIGINAL was huge (4.1 MB NDJSON) to its own
tool-results file and shows the model only the first ~2 KB of what the hook returned. The
NDJSON preview (7.4 KB) then lost its trailing `Original:` line and haiku could not read-lines.
Devin showed it whole. So the structured previews put `Original:` and the read-lines hint FIRST.
(The generic preview keeps its layout; not changed here.)

## Out of scope
A text header followed by JSON (curl -i) still gets the generic preview; detecting the
JSON body after a header block is a possible follow-up.
