# Real use, December 2026: does input compression save? (internal)

Window: **2026-12-15 11:52 to 2026-12-22 12:35 (+05:30)**, one owner's Mac, one user. Raw numbers:
[e2e/results/real-use-2026-12.json](../e2e/results/real-use-2026-12.json); the analysis script is beside it
(`real-use-2026-12.py`). Every byte figure is MB = 10^6 bytes. `usage --compress` prints MiB, so its
"366.1 MB" is the 383.8 MB here. Tokens are bytes / 4, an estimate.

## Answers

- **Claude: somewhere between about zero and about 11 MB (~3M est. tokens) really saved, not 384 MB.** 76.8 MB of
  tool results entered context in the same window. Floor: previews answering the model's own calls saved 0.30 MB and
  reading saved copies back cost 0.44 MB. Ceiling: add 11.2 MB for previews that a script then returned to the model,
  and subtract the same 0.44 MB (net ~11.1 MB). 22.8 MB of logged rows could not be matched and are outside both
  figures. Re-runs could not be measured in code mode. Confidence: high that 384 MB is not a context saving, low on
  where in the range the truth lies.
- **Claude: it breaks scripts.** When a tool call made *inside* a script (REPL-style code mode) is large, the hook
  replaces the script's data with a preview. It also happened three times while writing this report, once silently: a page was written back from a
  preview and only the site build caught it. 73 script errors in 19 sessions were `JSON.parse` failing on the word
  `Original`. See [the accepted ADR](adr/2026-12-22-script-internal-tool-output.md); the fix is unreleased.
- **Devin: not confirmed, no real usage.** 100 Devin transcripts since 12-06, all test fixtures.

## Why the logged figure is not a saving

This user works mostly in code mode: one script calls `Bash` and `Read`, keeps the results in variables, and only what
the script returns reaches the model. The hook fires on each inner call and counts the whole result as saved.

Each compressed row was joined on (session, artifact) to the transcripts, which mark inner calls as virtual:

| who received the preview | rows | logged saving |
|---|---|---|
| a script (never entered context as-is) | 5,769 | 360.7 MB |
| the model directly | 48 | 0.30 MB |
| not found in any transcript | 400 | 22.8 MB |

Some script-held previews were later printed by the script, so they did reach the model: 2,160 rows. In 1,810 of them
the model-facing result was at least as large as the preview, so the preview plausibly arrived whole: **11.2 MB** saved,
assuming the script would otherwise have printed the full result (capped at 30,000 characters each). The other 350 count
as nothing. The loose bound over all 2,160 is 16.1 MB. This analysis session shows the same: many of its large outputs
reached me as previews.

### The outlier session

One session (`e0faf95c`, a long multi-agent research run) is **321.5 MB of the 383.8 MB**. It is not a loop: 647 results
over 100 KB (646 of them `Read`), 511 distinct, the largest 14.1 MB, from subagent scripts reading large public API
catalogues. A 14 MB result could not fit in a context window. Without this session the log says 62.4 MB.

Capping each row at the largest result of that tool ever seen reaching a model in these transcripts
(`Bash` 29,988 B, `Read` 423,666 B) gives 255.7 MB (57.9 MB without the outlier). That cap is generous and still says
nothing about whether the result reached a model.

### Per session

91 sessions. Median logged saving 72 KB. Median saving on the model's own calls **0** (script-returned previews are not
split per session).

## Recoveries and re-runs

- Logged `recovery` rows: 544, 3.9 MB. They carry no session, and many happened inside scripts.
- Model-context results from calls that read a saved copy: 212, 0.44 MB (209 are script results).
- Identical direct call repeated after a preview: 0. **This says nothing about code mode**: script results never start
  with the preview header, so the check cannot see re-runs there.
- Not counted: re-fetching inside a script after a preview broke it.

## Passthroughs: what is left untouched

47,044 rows are `unknown-shape`: the hook rewrites only `Bash`, `Read`, `Grep`, `Glob`, `WebFetch` and text MCP results on
Claude. What actually entered context in the window (test projects excluded):

| tool | results | MB |
|---|---|---|
| `Poll` (delivers script results) | 15,897 | 58.8 |
| `REPL` | 20,866 | 16.1 |
| `Bash` | 494 | 0.77 |
| `WebFetch` | 104 | 0.52 |
| `Read` | 63 | 0.28 |

`Poll` and `REPL` are 98% of the bytes and the hook does not rewrite them. 1,844 of their results are over 10 KB,
33.4 MB in total. Whether Claude Code accepts a replacement for those tools has not been tested, and compressing a
script's own return value has its own risk.

## Large-read gate (shunt)

The log counts 99 denials and "~3.77M lead tokens not read whole". In the transcripts, 83 of 88 `Read` results carrying
the denial message were reads inside scripts, which need not have entered the lead's context. Treat that figure as
unsupported. It also blocked this analysis script from loading its own result file.

## Images

415 images, 350 shrunk, hook estimate 726,652 -> 166,012 tokens (~560k saved, `ceil(w/28)*ceil(h/28)`). Images read from
scripts are attached to the result, so this is plausibly real, but it was **not** checked against transcripts.

## Whole sessions: before and after (observational, no attribution)

| | 11-08..12-05 | 12-06..12-14 | 12-15..12-22 |
|---|---|---|---|
| sessions | 333 | 126 | 89 |
| assistant turns | 155,600 | 41,522 | 26,132 |
| fresh tokens (input + cache write + output) per turn | 6,094 | 5,896 | 5,580 |
| cache-read tokens per turn | 228k | 157k | 172k |
| median context per turn | 185k | 147k | 164k |
| total tokens per model-issued tool call | 222k | 98k | 117k |
| share of model-issued calls that are `REPL` | 19% | 52% | 56% |

Turns got smaller. **This cannot be credited to compression**: its verified effect is about zero, the share of code-mode
calls nearly tripled (which alone changes what one "call" is), and tasks and model mix differ. No comparable control
exists. The controlled measurement is still [savings.md](savings.md): no net saving on short tasks (the full product
cost 6% more prompt tokens and 7% more at list price). The CHANGELOG's -67.9% is one run of a forced fan-out task; it is not typical.

## Subagent routing

Since 12-06: 1,314 `Agent` dispatches. Model asked for: sonnet 671, opus 294, none 309, haiku 39, fable 1. The installed
`ctx-*` agents default to Sonnet (scout: Haiku). The lead passed a higher model in 171 of 395 of their dispatches:

| agent (default) | runs | above default | list-price cost by model that ran | total |
|---|---|---|---|---|
| `ctx-builder` (Sonnet) | 75 | 37 on Opus | Opus $597, Sonnet $48 | $645 |
| `ctx-verifier` (Sonnet) | 258 | 106 on Opus | Opus $341, Sonnet $88 | $429 |
| `ctx-researcher` (Sonnet) | 35 | 6 on Opus | Sonnet $4.80, Opus $2.50 | $7 |
| `ctx-scout` (Haiku) | 27 | 22 on Sonnet | Sonnet $5.70, Haiku $0.10 | $6 |

All subagent runs together: about $1,958 at list price (not necessarily what was paid). The cheap default was overridden
upward in about four dispatches in ten, and the two expensive agent types ran mostly on Opus by cost. For `ctx-scout`
alone, the same tokens on Opus 5.5 would cost $14.30 against $5.74, about $9 or 0.4% of subagent cost, assuming identical
token use and ignoring the brief and report. **Whether routing saved or cost money overall is not measurable from this
data**: there is no record of what the lead would have done instead.

## Devin

- Usage: the transcript directory holds exactly 100 files, which looks like a cap, so older ones may be gone. The kept
  ones run from 12-06 (72 on 12-06, 13 on 12-15, 15 on 12-21), all in temporary test-fixture directories, and the real log
  has no Devin row in the window. **No real use**, so no real-use number.
- Hooks are installed in `~/.config/devin/config.json`: `ctx-optimize hook post-tool --host devin` (matcher `*`) and
  `ctx-optimize hook pre-tool --host devin` (matcher `read`).
- The installed binary (v0.21.1-6-gde64722) does log `host: devin`: a synthetic `exec` payload into a temporary store gave one
  `compressed` and one `below-threshold` row. Temporary test stores hold 46 Devin rows. **No logging bug found**: the real
  log has zero Devin rows because test runs write to their own stores.

## Method and limits

- Snapshot of `~/ctxoptimize/compress.ndjson` (174,714 rows). Audit was switched on 12-06 but the rows start 12-15
  because **the log is pruned to `keep_days`, default 7** (`compressstats.Record`), and `keep_days` is not set here. **A
  month of data will never be in this file**: snapshot it weekly or raise `compress.keep_days`.
- `~/ctxoptimize/config.json` had no before-hash (a wrong path was hashed first). Its mtime is 12-20 19:59, before this
  work, and `audit.ndjson` gained no rows during it.
- Transcripts from all four Claude config directories, subagent files included; usage deduplicated by message id;
  temporary and test projects excluded; this analysis session excluded.
- One user, one working style. Someone who does not use code mode could see a very different result.
- "Not found in any transcript" rows are unclassified, not assumed either way.
- One other host logged 1,916 rows, all passthrough; it is not analysed.
- Config hashes before and after the work: `~/.claude-cys/settings.json`, `~/.claude/settings.json` and
  `~/.config/devin/config.json`, see the JSON.
