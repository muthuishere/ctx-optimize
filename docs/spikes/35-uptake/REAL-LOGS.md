# Real-history output-token profile (Claude Code + Devin), 2026-11-29

Read-only mining of the owner's own session history. **Aggregates only**: no prompts, paths, file contents or project names are in this file. The per-run detail lives in the gitignored `marketing/evidence/` dir. Script: `real-logs.mjs <claude-projects-dir> <devin sessions.db> <out.json> [private.json]` (contains no data; re-runnable).

## Method and caveats
- Claude: every `*.jsonl` under the projects dir, including `subagents/` transcripts (4598 files, 227,158 assistant messages, 2,050 session ids, 2026-08-10 to 2026-11-28 = 15.8 weeks). A message is logged once per content block, so rows are de-duplicated by message id; per-message usage = max over its rows (streamed rows carry partial `output_tokens`; about 3% of multi-row messages differ, so tokens are a slight undercount at worst). `<synthetic>` messages dropped.
- **Category split = apportioned by serialized size of each block** (thinking text, text, tool_use name+JSON input). Thinking blocks with no text use 0.5 x the signature length. This is an estimate, not a measurement: the API gives one output total per message. Bash is "heredoc/file write" when the command has a heredoc or a redirect-to-file with a long body (heuristic), else "bash other" (ordinary commands).
- Unit "run" = one transcript file = a main-thread session or one subagent run. Sidechain = `isSidechain` (subagent).
- Prices: the Claude pricing docs page (about-claude/pricing), fetched 2026-11-29, USD per MTok [input, 5m cache write, cache read, output]: fable-5-2 [8,10,0.2,40]; fable-5-1 [10,12.5,0.25,50]; fable-5 [10,12.5,1,50]; opus-5-5 [4,5,0.2,20]; opus-5 [5,6.25,0.5,25]; opus-4-8 [5,6.25,0.5,25]; opus-4-6 [5,6.25,0.5,25]; sonnet-5-5 [2,2.5,0.1,10]; sonnet-5 [2,2.5,0.2,10]; sonnet-4-6 [3,3.75,0.3,15]; haiku-5-5 [0.1,0.125,0.01,0.5]. Haiku 5.5 uses the <=100k-prompt tier. All cache creation is priced at the 5m rate (1h writes would cost more). Costs are API-list equivalents, not what was billed to a subscription.
- Devin: `sessions.db` `message_nodes` (assistant rows, `metadata.metrics.output_tokens`, tool_calls, thinking). The Devin models are free, so no USD; Devin's own sessions are tiny next to Claude (556,040 output tokens in total vs 182,392,112).

## a. Output tokens per message and per run
| host / model | messages | p50 | p90 | p99 | max |
|---|---|---|---|---|---|
| Claude all | 227,158 | 394 | 1,725 | 6,778 | 128,000 |
| Claude main thread | 95,910 | 412 | 1,341 | 4,501 | 21,734 |
| Claude subagent (sidechain) | 131,248 | 379 | 2,070 | 8,118 | 128,000 |
| Claude sonnet-5-5 | 30,203 | 379 | 2,145 | 8,334 | 37,332 |
| Claude opus-5-5 | 177,257 | 385 | 1,594 | 5,697 | 128,000 |
| Claude haiku-5-5 | 1,977 | 374 | 1,400 | 7,808 | 13,802 |
| Claude fable-5-2 | 5,088 | 620 | 4,924 | 19,324 | 74,736 |
| Claude opus-5 | 5,002 | 424 | 1,461 | 5,894 | 16,227 |
| Claude opus-4-8 | 3,989 | 719 | 3,211 | 7,952 | 15,643 |
| Claude fable-5-1 | 3,120 | 484 | 1,901 | 9,134 | 34,767 |
| Devin all | 2,977 | 109 | 500 | 909 | 2,452 |
| Devin swe-1-6-slow | 1,203 | 108 | 605 | 825 | 1,772 |
| Devin swe-2-flash-medium | 1,772 | 110 | 323 | 972 | 2,452 |

Per session id (all its transcripts): Claude p50 224, p90 27,433, p99 2,393,136, max 10,749,139 output tokens. Devin per session: p50 908, p90 3,260, max 35,522.

Concentration: messages of at least 2,000 output tokens are 18,640 (8.2% of messages) and carry 43.2% of all output tokens; at least 4,000: 6,493 messages, 24.9%; at least 8,000: 1,539, 10.2%.

**When it got big.** Weekly output tokens (Claude): 09-28: 3.2M (109 msgs >=4k, writing 35.4%); 10-05: 4.0M (124 msgs >=4k, writing 33.9%); 10-12: 1.5M (50 msgs >=4k, writing 38.0%); 10-19: 2.9M (51 msgs >=4k, writing 34.0%); 10-26: 6.4M (249 msgs >=4k, writing 40.9%); 11-02: 26.6M (1008 msgs >=4k, writing 47.4%); 11-09: 40.7M (1803 msgs >=4k, writing 45.7%); 11-16: 59.1M (2155 msgs >=4k, writing 38.7%); 11-23: 36.0M (877 msgs >=4k, writing 29.8%). Before the week of 09-28 it never exceeded ~1M/week; from 11-02 it is 26-59M/week. The jump is volume (many more subagent runs), and the share of output spent on writing files (Write/Edit/heredoc) rose from about 0.30 to about 0.45.

## b. The top 1% of Claude messages by output tokens (2,272 messages, each >= 6,778 tokens; they hold 13.2% of all output)
Category share of their output tokens (apportioned): write_new 47.8%, edit 0.4%, bash_heredoc_write 27.1%, bash_other 0.8%, subagent_prompt 1.0%, thinking 18.2%, text 2.7%, other_tool 2.0%. For messages >= 4,000 tokens (6,493): write_new 40.1%, edit 0.5%, bash_heredoc_write 30.3%, bash_other 1.4%, subagent_prompt 1.6%, thinking 20.3%, text 3.3%, other_tool 2.6%. So **file writing (Write + heredoc) is about 75% of the top 1%** and thinking about 18%. Devin's top 1% (30 messages >= 909 tokens): write_new 45.3%, edit 1.1%, thinking 40.8%, text 9.2%, other_tool 3.7%.

## c. All output tokens by category, and cost shares (Claude, whole history)
Total 182,392,112 output tokens. API-list cost of the whole history: **$18,908** = output $3,683 (19.5%), cache read $9,640 (51.0%), cache write $5,582 (29.5%), fresh input $3. **Output is about one fifth of the bill; cache read + write is about 80%.**

| category | output tokens | share of output tokens | output cost | share of output cost | share of TOTAL cost |
|---|---|---|---|---|---|
| write_new | 27,228,746 | 14.9% | $581 | 15.8% | 3.1% |
| edit | 3,150,019 | 1.7% | $65 | 1.8% | 0.3% |
| bash_heredoc_write | 41,492,640 | 22.8% | $803 | 21.8% | 4.3% |
| bash_other | 28,271,591 | 15.5% | $571 | 15.5% | 3.0% |
| subagent_prompt | 2,940,996 | 1.6% | $68 | 1.8% | 0.4% |
| thinking | 53,625,409 | 29.4% | $1,077 | 29.2% | 5.7% |
| text | 16,599,760 | 9.1% | $339 | 9.2% | 1.8% |
| other_tool | 9,082,951 | 5.0% | $178 | 4.8% | 0.9% |

Writing files by Write/Edit/heredoc = 39.4% of output tokens and 7.7% of total cost (output side only). **Thinking is the largest single category (29.4%) and bigger than Write alone**, but writing in all its forms is bigger together. Devin output: write_new 12.3%, edit 1.2%, bash_heredoc_write 1.6%, bash_other 6.8%, subagent_prompt 0.0%, thinking 56.1%, text 13.8%, other_tool 8.2% (thinking dominates; Devin writes are small).

## d. Write/Edit shape
15,779 Write+Edit calls (9,116 Write, 6,663 Edit/MultiEdit). Write size: p50 84 lines / 4,005 B, p90 345 lines, p99 874, max 2,318. Edit new-text size: p50 5 lines, p90 27, p99 91. Files per writing message: p50 1, p90 2, p99 5, max 25 (agents write one file per turn; parallel multi-file turns are rare).
File types (calls / output tokens): code 8,942 / 16,147,604; test 3,157 / 8,373,783; docs 3,206 / 5,075,034; config 275 / 234,818; data 9 / 23,749; markup_style 93 / 292,015; other 97 / 231,762. Devin: 317 write+edit calls, Write p50 14 lines, p99 62.

Shapes of write-heavy runs (rules on paths: tests = most written lines in test files; docs = most in docs; scaffold = >=6 new files across >=6 paths; migration = >=25 edits over >=10 files with edits > 2x new files; bash_heredoc_only = writing only via Bash heredocs, files unknown):

| shape | runs | write output tokens | lines p50 / p90 | files p50 / p90 |
|---|---|---|---|---|
| scaffold_many_files [subagent run] | 268 | 18,243,461 | 2,155 / 5,049 | 14 / 41 |
| bash_heredoc_only [subagent run] | 1073 | 15,622,191 | 0 / 0 | 0 / 0 |
| scaffold_many_files [main thread] | 45 | 9,341,152 | 1,936 / 4,803 | 14 / 36 |
| few_new_files [subagent run] | 259 | 7,527,197 | 522 / 1,698 | 2 / 5 |
| tests [subagent run] | 218 | 7,078,738 | 405 / 2,045 | 2 / 11 |
| docs [main thread] | 75 | 4,752,372 | 115 / 891 | 2 / 19 |
| docs [subagent run] | 161 | 3,593,373 | 152 / 948 | 1 / 7 |
| migration_or_refactor_edits [subagent run] | 42 | 2,673,543 | 2,115 / 4,116 | 25 / 37 |
| bash_heredoc_only [main thread] | 128 | 1,098,978 | 0 / 0 | 0 / 0 |
| few_new_files [main thread] | 83 | 750,327 | 12 / 502 | 1 / 5 |
| implement_then_iterate [subagent run] | 18 | 451,070 | 521 / 1,975 | 8 / 13 |
| edit_only_small [subagent run] | 26 | 268,137 | 15 / 55 | 1 / 4 |
| migration_or_refactor_edits [main thread] | 2 | 164,901 | 3,021 / 3,021 | 26 / 26 |
| edit_only_small [main thread] | 4 | 110,133 | 28 / 200 | 3 / 5 |
| implement_then_iterate [main thread] | 3 | 101,328 | 428 / 654 | 3 / 7 |
| tests [main thread] | 14 | 94,492 | 67 / 356 | 2 / 5 |

Top 10% of runs by writing (242 runs): median 12 files and 2,366 lines written; writing is a median 55.2% of those runs' output.

## e. Already inside a subagent?
57.8% of messages and 65.1% of output tokens are sidechain. **86.0% of the top-1% messages and 87.5% of Write/Edit output tokens are already inside subagents** (the owner already delegates; the big output is produced by workers, not the main thread). Top-1% by model: opus-5-5 (sidechain) 1030; sonnet-5-5 (sidechain) 497; fable-5-2 (sidechain) 338; opus-5-5 (main) 131; opus-4-8 (main) 67; sonnet-5-5 (main) 45; fable-5-1 (sidechain) 41; opus-5 (sidechain) 36. The workers are mostly the expensive models themselves (opus-5-5 and fable), with sonnet-5-5 second; haiku-5-5 is 10+19 of the top 1%.

## f. Upper bound: Write/Edit calls above N lines produced by haiku-5-5 instead
Over the 15.8-week history (activity is back-loaded; the last 4 weeks run about 3.5x the average). Heredoc writes are NOT included (their line counts are not measurable), so this under-counts. "Moved" = (own output price - haiku output price) x tokens; "re-read" = tokens x later requests in the same transcript x cache-read price of the original model, plus its one cache write; an upper bound (ignores compaction and the summary a delegating parent would still carry).

| N | calls | output tokens | output cost moved | re-read + first cache write | per week (avg) output / re-read | share of total cost |
|---|---|---|---|---|---|---|
| >50 lines | 6,270 | 25,340,846 | $531 | $842 | $33.64 / $53.33 | 7.3% |
| >100 lines | 4,058 | 21,306,067 | $448 | $676 | $28.4 / $42.86 | 5.9% |
| >200 lines | 1,986 | 14,866,404 | $315 | $411 | $19.98 / $26.04 | 3.8% |

## What this means for the large task tier
- Big output is **file writing, mostly one file per call**, in **subagent runs that scaffold 6-40 files / 2,000+ lines** (p50 2,155 lines, 14 files), then **test files** (p50 about 400 lines per run), **docs**, and **many-file migration edits** (25 files). A large share is written through Bash heredocs, which the Write-only view misses.
- Thinking is the second big category (about 29% of Claude output overall), so tasks must also record it.
- The tier built in `tasks.json` therefore mirrors these shapes at a smaller scale (500 to 1,500 lines per task) for cost reasons; the real heavy runs are 2-4x bigger.
