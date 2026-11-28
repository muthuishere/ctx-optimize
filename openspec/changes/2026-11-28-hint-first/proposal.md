# Hint first: every preview leads with its pointer (gap 3b)

Status: accepted (owner brief, 2026-11-28). Extends ADR 39/51/53/54 and 2026-11-28-json-outline-wider.

## Problem

Claude Code re-saves a Bash result whose ORIGINAL output passed its own 30,000-char limit
and shows the model only the head of whatever the PostToolUse hook returned:

```
<persisted-output>
Output too large (3.4MB). Full output saved to: …/tool-results/<id>.txt
Preview (first 2KB):
<first ~2,000 bytes of our answer, cut at a line end>
...
</persisted-output>
```

The generic line preview (ADR 39/51/53, which includes the error-context preview) and the
one-line-JSON outline put `Original:` and `Read specific lines:` LAST, so a preview over
~2 KB lost both and the model could not recover anything.

## Measured (Claude Code 2.1.332, haiku, transcript JSONL = what the model saw)

| original | hook answer | model saw |
|---|---|---|
| 10.1 / 20.0 / 25.1 / 29.1 KB Bash | ~1.3 KB | whole answer |
| 31.1 / 40.0 / 60.1 KB Bash | ~1.3 KB | wrapped in `<persisted-output>`, whole (fits 2 KB) |
| 87 KB / 439 KB / 880 KB / 3.55 MB Bash | 2.0 / 2.2 / 2.5 / 4.1 KB | first 1,947–2,005 bytes incl. wrapper tail, cut at a line end; the 3.55 MB case lost its error line |
| 3.78 MB Grep (content) | 3.5 KB | whole answer, no wrapper |
| 87 KB Read | 2.0 KB | whole answer, no wrapper |

Threshold: the Bash ORIGINAL over 30,000 chars, i.e. exactly when Claude spills the output
and the hook sees `persistedOutputPath` (our `spilled` flag). The hook's answer size does
not matter. Grep and Read are not clipped. MCP: not measured (no MCP server in the probe).
Devin (live proof, 4 MB log): Devin's hook saw a 22,063-byte head of a 3,998,788-byte overflow,
our 4,114-byte answer reached the model unclipped (it found the error on line 37 of it), so Devin
is not budgeted.

## Decision

1. Every preview kind starts with the pointer: `Original: <path>`, `Read specific lines: …`,
   then `exit status: N` and the host note, then the preview body. One-line JSON keeps its
   three pointer lines (Original, Pretty copy, Read specific lines) first.
2. When the hook knows the host shows only the head (Claude Bash, `spilled`), the compressor
   gets `Input.HeadBytes = 1800` and the line preview halves its line budget (and clips lines
   at 160 bytes) until the whole answer fits, down to a 3-line floor (at the floor a very long
   path or note can still overshoot; the pointer is first, so it survives the cut). budgetKeep already ranks error lines first, so
   the error survives. 1,800 leaves room under the measured ~1,980 visible bytes for a long
   artifact path. A 40,000-line log with one error: 1,466 bytes, error line included.
3. Docs that said a preview "ends with `Original:`" now say "starts with".

## Not changed

Structured previews (NDJSON, pretty JSON, one-line JSON outline) are pointer first but not
budgeted: their body can still be cut, the pointer cannot. Devin's note path is unchanged.
