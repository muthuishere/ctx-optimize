# ADR 2026-12-22: Shorten what a script returns (REPL and Poll results)

- **Status:** Draft. Nothing built; needs owner discussion.
- **Date:** 2026-12-22
- **Builds on:** [script-internal tool output](2026-12-22-script-internal-tool-output.md), [docs/real-use-2026-12.md](../real-use-2026-12.md)

## Context

In Claude code mode the only text that reaches the model is what `REPL` and `Poll` return. The real-use report puts them at 98%
of the bytes that entered context. We no longer compress inside scripts, so this is where any text saving would have to come from.
Claude Code **does honour** `updatedToolOutput` for both (verified 2.1.355, sentinel test).

A second measurement, local transcripts of the last 8 days (674 files, subagents included, so wider than the report's scope;
sizes and categories only):

| | results | MB | over 10 KB | MB over 10 KB | median bytes |
|---|---|---|---|---|---|
| `REPL` | 34,979 | 26.0 | 639 | 11.4 | 17 |
| `Poll` | 26,995 | 93.0 | 2,389 | 42.4 | 1,282 |

Of the 3,028 over 10 KB, 2,610 are plain output (46.3 MB). The rest have errors or stderr, failure text, images, or a message
from a person or agent.

## Proposal

A `PostToolUse` hook on `REPL` and `Poll`, **off by default**, that cuts only the middle of long plain output.

**What may change:** the text inside a `<log>` or `<result>` of a settled `repl-eval` event (`Poll`), or the `result`/`stdout`
strings (`REPL`), when the part is over the threshold. Kept lines are byte for byte, head and tail, with line numbers and a
`read-lines` pointer to the saved full text, as today.

**The envelope is never edited:** the first `<system>` line that names the nonces, every `<event>` open and close tag with its
attributes, `<tools-used-before-summary>`, the order of events, and the response's other fields (`eventCount`,
`remainingWakeCount`, `provenance`, `toolsUsed`). Event authenticity rests on those nonces. If the content does not parse
exactly as expected, pass it through.

**Never touched** (the whole result):

1. any event that is not a settled `repl-eval`: user messages, peer or `klark msg` messages, task notifications, scheduled
   prompts, `repl-status`, and anything unrecognised;
2. `<error>` elements, `[stderr]` lines, `is_error` results, and output with failure markers (`FAIL`, `panic:`, a traceback);
3. results with images;
4. a recovery: output of a script that ran `read-lines` or read a saved artifact, or the model can never see the full text;
5. a script that asks for it (an opt-out comment in its code);
6. anything under the threshold, and anything whose full copy could not be saved.

## What it could save

Upper bounds for the 8 days, plain output only, before any recovery (tokens = bytes / 4, an estimate):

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

- `Poll` delivers output of an earlier script. Rules 4 and 5 need the event's `eval="N"` tied to that script's code; the hook
  would have to keep that map, and the response of a `REPL` call that only dispatched was not captured.
- The `REPL` and `Poll` response shapes and the event format are undocumented; they need fixtures and a real-host check that
  fails when they change.
- Claude Code already caps each returned part at about 30,000 characters, which bounds both the gain and the harm.

## Alternative

Do nothing in the hook and tell the model to return less (one fixed line in the routing pointer). No risk to the envelope or to
exact lines; effect unmeasured.
