# Real-history output-token profile (Claude Code + Devin), 2026-11-29

Read-only mining of the owner's own session history. **Aggregates only**: no prompts, paths, file contents or project names. Per-run detail is in the gitignored `marketing/evidence/`. Script: `real-logs.mjs <claude-projects-dir> <devin sessions.db> <out.json> [private.json] [since-date]` (no data inside; re-runnable).

## Method, and what can and cannot be trusted
- **Window.** Claude Code keeps transcripts 30 days by default (`cleanupPeriodDays` is not set here), and the file dates confirm it: of 4,592 files only about 175 were last written before 2026-10-26, nearly all the rest in the last 4 weeks. Older weeks hold only sessions that were later resumed, so **there is no trend to read from the weekly series** (an earlier draft called it "output got big in November"; that was retention, not behaviour). Headline numbers below use the dense window **2026-11-02 to 2026-11-28 (3.8 weeks, 199,480 assistant messages)**; the all-history run (223,761 messages, from 2026-08-10) gives the same shares within about 2 points.
- Messages are de-duplicated by message id (a message is logged once per content block) **globally across files** (3,517 repeated ids from resumed/forked sessions dropped; per-file dedupe alone would overcount by 1.6%). Per-message usage = max over its rows.
- **Category split is apportioned.** The API gives one output total per message. Each block is weighted by size / calibrated chars-per-token (text 2.8, Write/Edit JSON 2.25, other tool input 2.4 + 8 tokens overhead; measured on 18,711 single-text and 474 single-Write messages), thinking at text/3.0 or signature/6.5, then scaled to the logged total. Check: only 0.9% of messages (>=50 tokens) have a block estimate more than 3x off the logged total. Thinking is a weaker estimate here than in the new harness runs (where it is exact).
- **Bash split.** heredoc-to-file (`cat > f <<EOF`, tee, long redirects) = a file write; heredoc into an interpreter (python/node stdin) and commit/PR message bodies are reported separately; other Bash = commands. Interpreter stdin often writes files too (and so do `REPL` script calls), which this split cannot see, so file writing is a **lower bound**.
- **Prices** (USD per MTok: input, 5m cache write, 1h cache write, cache read, output) from the Claude pricing docs page, fetched 2026-11-29: haiku-5-5 0.1/0.125/0.2/0.01/0.5; sonnet-5-5 2/2.5/4/0.1/10; sonnet-5 2/2.5/4/0.2/10; sonnet-4-6 3/3.75/6/0.3/15; opus-5-5 4/5/8/0.2/20; opus-5 5/6.25/10/0.5/25; opus-4-8 5/6.25/10/0.5/25; fable-5-2 8/10/16/0.2/40; fable-5-1 10/12.5/20/0.25/50; fable-5 10/12.5/20/1/50. Haiku 5.5 is the <=100k-prompt tier. Cache creation uses the transcript's own 5m/1h split. These are list-price equivalents, not what a subscription billed.
- Unit "run" = one transcript file (a main session or one subagent run). Sidechain = `isSidechain`.
- Devin: `sessions.db` `message_nodes` (per-message `metrics.output_tokens`, tool_calls, thinking). Free models, no USD. Devin is tiny next to Claude (565,326 output tokens vs 161,546,731).

## a. Output tokens per message and per run (dense window)
| host / model | messages | p50 | p90 | p99 | max |
|---|---|---|---|---|---|
| Claude all | 199,480 | 393 | 1,755 | 6,855 | 74,736 |
| Claude main thread | 79,247 | 413 | 1,351 | 4,508 | 21,734 |
| Claude subagent | 120,233 | 379 | 2,081 | 8,060 | 74,736 |
| Claude sonnet-5-5 | 28,900 | 381 | 2,171 | 8,482 | 37,332 |
| Claude opus-5-5 | 159,310 | 386 | 1,608 | 5,700 | 44,331 |
| Claude haiku-5-5 | 1,971 | 372 | 1,344 | 7,418 | 13,802 |
| Claude fable-5-2 | 5,015 | 627 | 4,882 | 19,044 | 74,736 |
| Claude opus-4-8 | 3,955 | 718 | 3,233 | 7,952 | 15,643 |
| Devin all (all history) | 3,039 | 109 | 494 | 909 | 2,452 |
| Devin swe-1-6-slow | 1,203 | 108 | 605 | 825 | 1,772 |
| Devin swe-2-flash-medium | 1,834 | 110 | 323 | 968 | 2,452 |

Per session id: Claude p50 241, p90 44,762, p99 2,904,240, max 10,752,136 output tokens; by dominant model, sonnet-5-5 sessions p50 205 vs opus-5-5 4,963. Devin per session: p50 928, p90 3,076, max 35,522.

Concentration: messages of at least 2,000 output tokens carry 43.8% of all output tokens; at least 4,000 (5,821 messages) 25.2%; at least 8,000 (1,384) 10.3%. A typical message is small (p50 393); the volume is in a thin tail.

## b. The top 1% of messages by output (1,995 messages, each >= 6,855 tokens, 13.1% of all output)
write_new 50.0%, edit 0.4%, bash_heredoc_write 26.5%, bash_interpreter_stdin 2.9%, bash_other 0.7%, subagent_prompt 1.0%, thinking 15.3%, text 0.6%, other_tool 2.7%. **File writing (Write 50.0% + heredoc-to-file 26.5% + Edit) is about 76.8% of the top 1%**; thinking 15.3%. Devin top 1% (31 messages >= 909 tokens): write_new 44.3%, edit 1.0%, bash_heredoc_write 0.0%, bash_interpreter_stdin 0.0%, bash_other 0.0%, subagent_prompt 0.0%, thinking 40.9%, text 10.1%, other_tool 3.6%.

## c. All output by category, with cost shares (Claude, dense window)
Total 161,546,731 output tokens; list-price cost **$16,931**: output $3,158 (18.6%), cache read $8,317 (49.1%), cache write $5,453 (32.2%), fresh input $2. **Output is under a fifth of the bill; cache read + write is about 80%.**

| category | output tokens | share of output | output cost | share of output cost | share of TOTAL cost |
|---|---|---|---|---|---|
| write_new | 25,359,595 | 15.7% | $530 | 16.8% | 3.1% |
| edit | 3,125,622 | 1.9% | $64 | 2.0% | 0.4% |
| bash_heredoc_write | 23,251,335 | 14.4% | $432 | 13.7% | 2.5% |
| bash_interpreter_stdin | 16,572,063 | 10.3% | $310 | 9.8% | 1.8% |
| bash_other | 25,766,898 | 16.0% | $504 | 15.9% | 3.0% |
| subagent_prompt | 2,650,158 | 1.6% | $60 | 1.9% | 0.4% |
| thinking | 41,701,995 | 25.8% | $812 | 25.7% | 4.8% |
| text | 13,844,869 | 8.6% | $275 | 8.7% | 1.6% |
| other_tool | 9,091,546 | 5.6% | $169 | 5.4% | 1.0% |

Largest tool inputs inside bash_other/other_tool by apportioned output tokens: Bash 28,706,358; SendMessage 4,400,949; REPL 3,057,360; other_tool 680,849; Read 572,139; WebFetch 354,801; Monitor 239,292; WebSearch 146,385 (`Bash` = commands, `SendMessage` = messages to other agents, `REPL` = script calls, which can contain file writes).
Devin (all history): write_new 12.3%, edit 1.3%, bash_heredoc_write 1.5%, bash_interpreter_stdin 0.0%, bash_other 6.9%, subagent_prompt 0.0%, thinking 56.1%, text 13.6%, other_tool 8.3%; thinking dominates there and Devin's writes are small.

## d. Writing, focused (dense window; owner: multi-file and large-file writing)
- All file writing (Write + Edit + heredoc-to-file): **32.0% of output tokens, 32.5% of output cost, 6.1% of TOTAL cost** ($1,026). 44.9% of those tokens go through Bash heredocs, not Write.
- Large single writes (>= 100 lines) are 65.0% of write tokens.
- **Multi-file runs** (a run that writes >= 3 distinct files; 642 of 1100 runs that write at all): 66.1% of write tokens = 21.2% of all output tokens = 4.2% of total cost.
- Write sizes: Write p50 84 lines (4,034 B), p90 355, p99 890; Edit new text p50 5 lines, p90 27. Files per writing message: p50 1, p99 5: **agents write one file per turn**, so multi-file work is many sequential turns, each re-sending everything before it. File types (calls / output tokens): code 8,227 / 15,173,451; test 3,047 / 8,167,023; docs 2,919 / 4,531,768; config 231 / 191,963; data 3 / 3,475; markup_style 60 / 181,043; other 96 / 236,493. Devin: 323 write+edit calls, Write p50 14 lines, p99 62.

Shapes of runs that write (rules: tests = most written lines in test files; docs = most in docs; scaffold = >=6 new files across >=6 paths; migration = >=25 edits over >=10 files with edits > 2x new files; bash_heredoc_only = writes only through heredocs):

| shape | runs | write output tokens | lines p50 / p90 | files p50 / p90 |
|---|---|---|---|---|
| scaffold_many_files [subagent run] | 240 | 15,596,844 | 2,209 / 5,181 | 15 / 43 |
| bash_heredoc_only [subagent run] | 763 | 10,298,575 | 0 / 0 | 0 / 0 |
| few_new_files [subagent run] | 236 | 5,640,940 | 582 / 1,798 | 2 / 5 |
| tests [subagent run] | 209 | 5,164,778 | 410 / 2,058 | 3 / 11 |
| scaffold_many_files [main thread] | 29 | 4,238,334 | 2,446 / 6,069 | 19 / 38 |
| docs [main thread] | 72 | 3,711,263 | 147 / 891 | 3 / 19 |
| docs [subagent run] | 130 | 2,718,855 | 148 / 1,389 | 1 / 7 |
| migration_or_refactor_edits [subagent run] | 40 | 2,479,677 | 1,928 / 4,505 | 25 / 39 |
| bash_heredoc_only [main thread] | 105 | 565,377 | 0 / 0 | 0 / 0 |
| few_new_files [main thread] | 80 | 537,355 | 12 / 498 | 1 / 5 |

## e. Already inside a subagent?
60.3% of messages and 67.3% of output tokens are sidechain. **87.0% of the top-1% messages and 88.9% of Write/Edit output tokens are already inside subagents.** Top-1% by model and thread: opus-5-5 (sidechain) 917; sonnet-5-5 (sidechain) 487; fable-5-2 (sidechain) 326; opus-5-5 (main) 99; opus-4-8 (main) 66; sonnet-5-5 (main) 42; fable-5-2 (main) 34. The workers that do the big writes are mostly opus-5-5 and fable, then sonnet-5-5; haiku-5-5 is 23 of 1995. **So the real saving is the price gap between the worker model and a cheap one, not main-thread vs subagent.**

## f. Upper bound: Write/Edit/heredoc-file writes above N lines produced by haiku-5-5 instead (dense window, 3.8 weeks)
"Output moved" = (own output price - haiku output price) x tokens. "Re-read" = tokens x later requests in the same transcript x the original model's cache-read price, plus the one cache write; an UPPER bound (ignores compaction, and a delegating parent still carries a summary plus the worker's result).

| N | calls | output tokens | output cost moved | re-read + first cache write | per week: output / re-read | share of total cost |
|---|---|---|---|---|---|---|
| >50 lines | 9,963 | 40,118,704 | $776 | $1,132 | $202 / $295 | 11.3% |
| >100 lines | 6,449 | 33,485,721 | $648 | $859 | $169 / $224 | 8.9% |
| >200 lines | 3,283 | 23,527,446 | $463 | $507 | $121 / $132 | 5.7% |

All multi-file runs: delegating every write to haiku would move $693 of output cost (of $711) plus up to $1,714 of re-read/cache-write input.

## Consequences for the large task tier
- Big output = **file writing**: scaffolds of 6-40 files and 2,000+ lines in subagent runs, test files (about 400 lines per run), docs, and 25-file edit migrations; often through heredocs. Agents write one file per turn.
- The tier in `tasks.json` mirrors those shapes at a smaller scale (500 to 1,500 lines per task) to keep the spend inside the cap; the real heavy runs are 2-4x larger.
- Thinking stays on the big model and is reported as its own category, not as a delegation target.
