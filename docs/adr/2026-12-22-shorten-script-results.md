# ADR 2026-12-22: Shorten what a script returns (REPL and Poll results)

- **Status:** Draft. Nothing built; needs owner discussion.
- **Date:** 2026-12-22
- **Builds on:** [script-internal tool output](2026-12-22-script-internal-tool-output.md), [docs/real-use-2026-12.md](../real-use-2026-12.md)

## Context

In Claude code mode the only text that reaches the model is what `REPL` and `Poll` return. The real-use report puts them at 98%
of the bytes that entered context. We no longer compress inside scripts, so this is where any text saving would have to come from.
In one run on 2.1.355 a sentinel put in place of a `REPL` result and of a `Poll` result reached the model (`updatedToolOutput`
honoured). What that run showed, **observed once and not yet pinned by fixtures**:

- `PostToolUse` on `REPL` fires when the script **settles**, also when the call had only answered `(dispatched #N)`. Its input has
  `tool_input.code` and the response's `result`, `stdout`, `stderr`.
- A replacement there is what the model then gets, as the `<log>` and `<result>` of the script's event, whichever `Poll` delivers it.
- A `Poll` the harness adds itself (id `poll_...`) fired **no** hook.

A second measurement, local transcripts of the last 8 days (674 files, subagents included, so wider than the report's scope;
sizes and categories only):

| | results | MB | over 10 KB | MB over 10 KB | median bytes |
|---|---|---|---|---|---|
| `REPL` | 34,979 | 26.0 | 639 | 11.4 | 17 |
| `Poll` | 26,995 | 93.0 | 2,389 | 42.4 | 1,282 |

Of the 3,028 over 10 KB, 2,610 are plain output (46.3 MB). The rest have errors or stderr, failure text, images, or a message
from a person or agent.

## Proposal

A `PostToolUse` hook on `REPL` only, **off by default**, that cuts the middle of long plain output. `Poll` is left alone: cutting
at `REPL` needs no parsing of the event envelope (its nonces, tags, messages from people and agents are never touched), needs no
map from an event back to its script, and covers events that a harness-added `Poll` delivers.

**What may change:** the `result` and `stdout` strings, each when over the threshold. Kept lines are byte for byte, head and tail,
with line numbers and a `read-lines` pointer to the saved full text, as today. Other response fields are returned as received.

**Never touched** (the whole result):

1. a script that reported an error, anything in `stderr`, or failure markers (`FAIL`, `panic:`, a traceback);
2. results with images;
3. a recovery: `tool_input.code` runs `read-lines` or reads a saved artifact, or the model can never see the full text;
4. a script that asks for it (an opt-out comment in its code);
5. anything under the threshold, and anything whose full copy could not be saved.

## What it could save

Upper bounds for the 8 days, plain output only, before any recovery (tokens = bytes / 4, an estimate). These count delivered
`REPL` and `Poll` results, a stand-in for what the `REPL` hook would see. The sizes were recorded **while scripts still received
previews**, so returns after that fix are likely larger and these figures are not a forecast:

| threshold / kept | results cut | MB removed | ~tokens |
|---|---|---|---|
| 10 KB / 4 KB | 2,808 | 38.8 | 9.7M |
| 20 KB / 8 KB | 813 | 15.7 | 3.9M |

(The count in the first row is per part kept as plain, slightly wider than the 2,610 above.) Of 119 MB, that is at most about a
third, and 13% with the cautious setting. **The real figure will be lower, and can be negative:**

- A script's return value was chosen by the model. Cutting it is more likely to force a second look than cutting raw command output.
- A recovery is a new turn, which re-reads the whole context (median 147k to 185k tokens per turn in the report). With `s`
  tokens removed, `N` turns left in the session and context `C`, it pays only while the share of cut results that get recovered
  stays under `s*N/C`. For `s` = 3.5k, `N` = 30, `C` = 164k that is 0.64; near the end of a session it is close to zero.

## Before building

1. **Shadow mode:** log what would be cut (sizes only) and, from transcripts, whether the model's later turns used any removed
   line. That gives the recovery rate without touching a result.
2. Then a paired on/off study on real work (the session holdout). Ship only if net is positive.

## Open questions

- A second run and fixtures for the three observations above, with a real-host check that fails when they change.
- What a script that **failed** reports to the hook (`PostToolUseFailure` cannot replace output).
- Claude Code already caps each returned part at about 30,000 characters, which bounds both the gain and the harm.

## Alternative

Do nothing in the hook and tell the model to return less (one fixed line in the routing pointer). No risk to the envelope or to
exact lines; effect unmeasured.
