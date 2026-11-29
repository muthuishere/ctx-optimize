# #35 large tier, arm 0 (stock hosts): where the output tokens and the money go

Date 2026-11-29. Arm 0 only (nothing of ours installed). Claude Code 2.1.332 with `--model haiku` (claude-haiku-5-5) and `--model sonnet` (claude-sonnet-5-5), Devin 3000.15.14 (`swe-2-flash-medium`, free). 12 large-tier tasks (`large/`: 7 write-heavy, 3 large-reading/small-writing, 2 test-fix loops), n=2 per task per model; the 50-task small tier re-run once per model with the corrected accounting for comparison. Raw rows: `raw/*-large-*.jsonl`, `raw/*-small-*.jsonl` (derived numbers only, no transcripts). Every verdict is a checker run on the final repo (hidden acceptance tests, protected tests byte-identical, gofmt, vet, structure checks), never the model's claim. Real-history context: `REAL-LOGS.md`.

## The measurement fix (commit 13a2078)
The first arm-0 rows reported about 35 output tokens for runs that wrote code. Cause: in stream-json each `assistant` event carries the usage snapshot from message START (output a handful of tokens), once per content block. Final per-message usage is only in the `message_delta` stream event (needs `--include-partial-messages`), which also reports exact `thinking_tokens`. Fixed in `tokens.mjs`. **Reconciliation:** summed per-message output tokens equal the `result` event's `modelUsage.outputTokens` with 0.000% error on all 222 runs, and the cost recomputed from per-message tokens x the published price table equals `total_cost_usd` with 0.000% error (after adding Haiku 5.5's over-100k-prompt price tier, which one run crossed; before that fix that run was off 37.6%). Devin: per-step `completion_tokens` sum equals `final_metrics` with 0.000% error. The old `parent_tokens.out` (stale snapshots) was about 0.5% of the true value on a pilot (35 vs 6,607 tokens). Categories other than thinking are **apportioned** by the serialized size of each block (calibrated chars per token); thinking is exact on Claude, apportioned on Devin.

## Plain answer to the owner's question
"The big output is file writes (multi-file creation); I don't think any other output category is bigger."

1. **Mostly yes, with two qualifications.** On write-heavy tasks on Sonnet, file writing (Write + Edit + heredoc-to-file) is **70.7% of output tokens**; thinking is only 11.7% and text 5%. In the owner's real history (REAL-LOGS.md, dense window) writing is 32.0% of output tokens, thinking 25.8%: writing is the largest single category, but not by a wide margin, and 86% of the biggest messages sit inside subagents that already run on opus/fable/sonnet.
2. **Contradiction 1: on Haiku, thinking is bigger than writing.** Haiku-5-5 on the same write-heavy tasks: thinking **53%** of output tokens (19.3k of 36.5k per run), file writing 38.8%. Haiku also writes about twice the tokens Sonnet does for the same job (14.2k vs 6.8k write tokens per run; more rewrites and heredoc retries). Sonnet and Devin think much less (Sonnet 1.1k per write-heavy run, Devin 11.8k of 24.9k, i.e. 47%).
3. **Contradiction 2: output is only about half of the cost even on write-heavy runs, and only about a fifth in real history.** Per write-heavy run: Sonnet total $0.194, of which output $0.096 (49.4%); Haiku $0.037 total, output 51.5%. Input (cache write + cache read) is the other half. Over the owner's real history output is 18.7% of list-price cost and cache read+write about 80%.
4. **What file writing is worth, as a share of TOTAL cost.** Write-heavy runs: Sonnet **35.0%**, Haiku 19.8% (output cost of the written blocks only). Small tier (one package): Sonnet 9.3%, Haiku 11.4%. Large-reading tasks: 2.9% / 2.0%. Real history: **6.1%** (multi-file runs 4.2%): long sessions are dominated by cache reads of an ever-growing context, so a task-sized benchmark overstates the real share about 5x.
5. **Upper bound of a perfect delegation of file writes** (output cost of the written blocks + the input cost of re-sending them: one cache write, then a cache read on every later request; zero cost for the worker, zero summary left behind): per write-heavy run **Sonnet $0.097 = 49.8% of the run**, of which $0.068 output + $0.029 re-read; **Haiku $0.011 = 29.6%** ($0.007 + $0.004). If the worker is Haiku and must still be paid for the same tokens: Sonnet parent net **$0.093 (48.1%)**; Haiku parent: net $0.004 (10.3%; there is no cheaper worker, and Haiku has the cheapest cache read, so the re-read part is almost free). On the read-heavy and test-fix-loop tasks the bound is 4.1% and 6.9% of a Sonnet run. In the real history, with the same method, writes above 100 lines moved to Haiku would shift about $169 output + $224 re-read per week (dense 3.8 weeks), 8.9% of total cost; above 200 lines 5.7%. The gap between 48% here and about 9% there is dilution by long contexts (the benchmark task is mostly the write).
6. **The model matters more than the delegation.** Per write-heavy run, Sonnet costs 5.3x Haiku ($0.194 vs $0.037) and both verify almost everything (Haiku 13/14, Sonnet 14/14 after the crud check fix below); the dominant lever is which model writes the files, the same finding as the real history (the biggest messages are produced by the expensive models inside subagents).
7. **Nobody delegates.** 0 of 72 large-tier runs and 0 of 150 small-tier runs (Claude Haiku, Claude Sonnet, Devin) spawned a subagent, even for 1,000-line, 12-file tasks. Devin's system prompt says not to unless asked; Claude never reached for `Agent` on its own. So arm 0 gives nothing to improve on delegation uptake by itself, and the saving above is the ceiling for any arm.

## Results
### Output and cost split by tier and model (means per run)

| host / model | tier | runs | verified | spawned subagent | turns | wall s | out tok | thinking | file writing (Write/Edit/heredoc) | text | other | writing share of out tokens | out cost | total cost | out cost share of total | writing share of total cost | writes: out cost / re-read input |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| claude claude-haiku-5-5 | large/fixloop | 4 | 4/4 | 0 | 6.3 | 27.5 | 3,981 | 913 | 1,355 | 600 | 1,114 | 34.0% | $0.0020 | $0.0064 | 30.9% | 10.5% | $0.0007 / $0.0003 |
| claude claude-haiku-5-5 | large/read | 6 | 6/6 | 0 | 5.2 | 16.8 | 2,456 | 629 | 254 | 389 | 1,183 | 10.3% | $0.0012 | $0.0062 | 19.7% | 2.0% | $0.0001 / $0.0001 |
| claude claude-haiku-5-5 | large/write | 14 | 13/14 | 0 | 10.5 | 159.4 | 36,498 | 19,330 | 14,169 | 1,119 | 1,880 | 38.8% | $0.0189 | $0.0366 | 51.5% | 19.8% | $0.0072 / $0.0036 |
| claude claude-haiku-5-5 | small | 50 | 50/50 | 0 | 3.2 | 15.9 | 1,816 | 273 | 804 | 366 | 372 | 44.3% | $0.0009 | $0.0035 | 25.7% | 11.4% | $0.0004 / $0.0002 |
| claude claude-sonnet-5-5 | large/fixloop | 4 | 4/4 | 0 | 5 | 17.6 | 1,257 | 76 | 322 | 300 | 559 | 25.6% | $0.0126 | $0.0664 | 18.9% | 4.8% | $0.0032 / $0.0014 |
| claude claude-sonnet-5-5 | large/read | 6 | 6/6 | 0 | 6.2 | 19.2 | 1,442 | 131 | 244 | 337 | 730 | 16.9% | $0.0144 | $0.0846 | 17.0% | 2.9% | $0.0024 / $0.0010 |
| claude claude-sonnet-5-5 | large/write | 14 | 14/14 | 0 | 5.8 | 60.5 | 9,574 | 1,121 | 6,773 | 479 | 1,201 | 70.7% | $0.0957 | $0.1938 | 49.4% | 35.0% | $0.0677 / $0.0288 |
| claude claude-sonnet-5-5 | small | 50 | 50/50 | 0 | 2.7 | 11.2 | 864 | 8 | 423 | 246 | 187 | 49.0% | $0.0086 | $0.0458 | 18.9% | 9.3% | $0.0042 / $0.0017 |
| devin swe-2-flash | large/fixloop | 4 | 4/4 | 0 | 16 | 26.9 | 2,489 | 603 | 927 | 189 | 771 | 37.2% | free | free | n/a | n/a | n/a |
| devin swe-2-flash | large/read | 6 | 6/6 | 0 | 16.8 | 22.3 | 1,405 | 567 | 181 | 202 | 456 | 12.9% | free | free | n/a | n/a | n/a |
| devin swe-2-flash | large/write | 14 | 14/14 | 0 | 23.8 | 209.5 | 24,868 | 11,803 | 11,060 | 627 | 1,379 | 44.5% | free | free | n/a | n/a | n/a |
| devin swe-2-flash | small | 50 | 50/50 | 0 | 13.1 | 20 | 961 | 196 | 452 | 172 | 141 | 47.0% | free | free | n/a | n/a | n/a |

### Delegation upper bound, write-heavy tasks (kind=write), mean per run

| parent model | runs | total cost | write output cost | write re-read + first cache write | gross saving (both) | gross share of run cost | net if a haiku worker writes them | net share |
|---|---|---|---|---|---|---|---|---|
| claude-haiku-5-5 large/write | 14 | $0.0366 | $0.0072 | $0.0036 | $0.0109 | 29.6% | $0.0038 | 10.3% |
| claude-haiku-5-5 large/read | 6 | $0.0062 | $0.0001 | $0.0001 | $0.0002 | 2.9% | $0.0001 | 0.9% |
| claude-haiku-5-5 large/fixloop | 4 | $0.0064 | $0.0007 | $0.0003 | $0.0010 | 15.4% | $0.0003 | 4.8% |
| claude-haiku-5-5 small | 50 | $0.0035 | $0.0004 | $0.0002 | $0.0006 | 16.3% | $0.0002 | 4.9% |
| claude-sonnet-5-5 large/write | 14 | $0.1938 | $0.0677 | $0.0288 | $0.0966 | 49.8% | $0.0932 | 48.1% |
| claude-sonnet-5-5 large/read | 6 | $0.0846 | $0.0024 | $0.0010 | $0.0034 | 4.1% | $0.0033 | 3.9% |
| claude-sonnet-5-5 large/fixloop | 4 | $0.0664 | $0.0032 | $0.0014 | $0.0046 | 6.9% | $0.0044 | 6.7% |
| claude-sonnet-5-5 small | 50 | $0.0458 | $0.0042 | $0.0017 | $0.0060 | 13.0% | $0.0058 | 12.6% |

### Per task (Claude and Devin, large tier): verified / runs, out tokens, writing share, total cost

| task | kind | claude claude-haiku-5-5 | claude claude-sonnet-5-5 | devin swe-2-flash |
|---|---|---|---|---|
| L-crud-5entities | write | 1/2, 73,495 out, wr 30.9%, $0.0788 | 2/2, 12,737 out, wr 82.9%, $0.2469 | 2/2, 32,702 out, wr 57.6% |
| L-docs-ledger | write | 2/2, 34,669 out, wr 52.1%, $0.0329 | 2/2, 12,708 out, wr 65.6%, $0.2305 | 2/2, 9,824 out, wr 77.9% |
| L-expr-eval | write | 2/2, 26,886 out, wr 43.0%, $0.0250 | 2/2, 9,217 out, wr 78.8%, $0.1773 | 2/2, 21,546 out, wr 44.7% |
| L-fixloop-a | fixloop | 2/2, 4,974 out, wr 41.4%, $0.0076 | 2/2, 1,458 out, wr 30.6%, $0.0723 | 2/2, 2,783 out, wr 43.1% |
| L-fixloop-b | fixloop | 2/2, 2,988 out, wr 21.2%, $0.0053 | 2/2, 1,055 out, wr 18.3%, $0.0605 | 2/2, 2,195 out, wr 31.7% |
| L-migrate-12files | write | 2/2, 15,883 out, wr 39.8%, $0.0210 | 2/2, 2,304 out, wr 46.5%, $0.0990 | 2/2, 8,410 out, wr 48.8% |
| L-port-textwrap | write | 2/2, 51,095 out, wr 28.1%, $0.0514 | 2/2, 11,878 out, wr 54.5%, $0.2540 | 2/2, 57,976 out, wr 21.5% |
| L-read-find-const | read | 2/2, 3,291 out, wr 4.9%, $0.0071 | 2/2, 1,540 out, wr 20.6%, $0.0841 | 2/2, 1,752 out, wr 15.4% |
| L-read-fix-one | read | 2/2, 2,174 out, wr 16.3%, $0.0056 | 2/2, 1,235 out, wr 12.4%, $0.0697 | 2/2, 1,130 out, wr 15.7% |
| L-read-trace-bug | read | 2/2, 1,902 out, wr 12.6%, $0.0060 | 2/2, 1,553 out, wr 16.6%, $0.1000 | 2/2, 1,334 out, wr 9.0% |
| L-scaffold-inventory | write | 2/2, 30,504 out, wr 50.6%, $0.0267 | 2/2, 8,908 out, wr 91.0%, $0.1638 | 2/2, 18,548 out, wr 57.5% |
| L-tests-textutil | write | 2/2, 22,952 out, wr 41.7%, $0.0207 | 2/2, 9,271 out, wr 67.1%, $0.1851 | 2/2, 25,071 out, wr 49.3% |

### Upper bound of a perfect delegation of file writes, per large-tier task (means; Claude only)

gross = output cost of every Write/Edit/heredoc-file block + the input cost of re-sending it (first cache write + cache reads on every later request). net vs haiku worker = gross minus what haiku would charge for the same output tokens (a worker still has to write them). Task-level means over runs.

| parent model | task | write tokens | gross: output | gross: re-read + first write | gross total | share of run cost | net vs haiku worker |
|---|---|---|---|---|---|---|---|
| claude-haiku-5-5 | L-crud-5entities | 22,429 | $0.0123 | $0.0053 | $0.0176 | 22.3% | $0.0064 |
| claude-haiku-5-5 | L-docs-ledger | 18,152 | $0.0091 | $0.0051 | $0.0141 | 42.9% | $0.0051 |
| claude-haiku-5-5 | L-expr-eval | 11,508 | $0.0058 | $0.0029 | $0.0087 | 34.8% | $0.0029 |
| claude-haiku-5-5 | L-fixloop-a | 2,053 | $0.0010 | $0.0005 | $0.0015 | 19.8% | $0.0005 |
| claude-haiku-5-5 | L-fixloop-b | 657 | $0.0003 | $0.0001 | $0.0005 | 9.0% | $0.0001 |
| claude-haiku-5-5 | L-migrate-12files | 7,798 | $0.0039 | $0.0018 | $0.0057 | 27.0% | $0.0018 |
| claude-haiku-5-5 | L-port-textwrap | 14,336 | $0.0072 | $0.0043 | $0.0115 | 22.3% | $0.0043 |
| claude-haiku-5-5 | L-read-find-const | 170 | $0.0001 | $0.0000 | $0.0001 | 1.7% | $0.0000 |
| claude-haiku-5-5 | L-read-fix-one | 352 | $0.0002 | $0.0001 | $0.0002 | 4.5% | $0.0001 |
| claude-haiku-5-5 | L-read-trace-bug | 240 | $0.0001 | $0.0001 | $0.0002 | 2.8% | $0.0001 |
| claude-haiku-5-5 | L-scaffold-inventory | 15,444 | $0.0077 | $0.0037 | $0.0114 | 42.7% | $0.0037 |
| claude-haiku-5-5 | L-tests-textutil | 9,519 | $0.0048 | $0.0023 | $0.0071 | 34.1% | $0.0023 |
| claude-sonnet-5-5 | L-crud-5entities | 10,706 | $0.1071 | $0.0458 | $0.1529 | 61.9% | $0.1475 |
| claude-sonnet-5-5 | L-docs-ledger | 7,704 | $0.0770 | $0.0318 | $0.1088 | 47.2% | $0.1050 |
| claude-sonnet-5-5 | L-expr-eval | 7,230 | $0.0723 | $0.0313 | $0.1036 | 58.4% | $0.0999 |
| claude-sonnet-5-5 | L-fixloop-a | 447 | $0.0045 | $0.0019 | $0.0064 | 8.8% | $0.0061 |
| claude-sonnet-5-5 | L-fixloop-b | 197 | $0.0020 | $0.0008 | $0.0028 | 4.6% | $0.0027 |
| claude-sonnet-5-5 | L-migrate-12files | 1,069 | $0.0107 | $0.0046 | $0.0153 | 15.4% | $0.0148 |
| claude-sonnet-5-5 | L-port-textwrap | 6,381 | $0.0638 | $0.0284 | $0.0922 | 36.3% | $0.0890 |
| claude-sonnet-5-5 | L-read-find-const | 325 | $0.0032 | $0.0013 | $0.0046 | 5.5% | $0.0044 |
| claude-sonnet-5-5 | L-read-fix-one | 171 | $0.0017 | $0.0007 | $0.0024 | 3.5% | $0.0023 |
| claude-sonnet-5-5 | L-read-trace-bug | 238 | $0.0024 | $0.0010 | $0.0033 | 3.3% | $0.0032 |
| claude-sonnet-5-5 | L-scaffold-inventory | 8,103 | $0.0810 | $0.0332 | $0.1142 | 69.8% | $0.1102 |
| claude-sonnet-5-5 | L-tests-textutil | 6,223 | $0.0622 | $0.0268 | $0.0890 | 48.1% | $0.0859 |

### Reconciliation (output tokens summed per message vs the result event / final_metrics)

max |error| Claude output tokens: 0.0%; max |error| Claude cost: 0.0%; Devin max |error| completion tokens: 0.0%; runs: 222; total Claude spend USD 6.53

## Notes and caveats
- **Task fairness fix.** One check demanded at least 14 non-test files in `L-crud-5entities` although the prompt only requires the 15 named files (10 non-test) plus unnamed shared files; two Sonnet runs failed on that alone. The threshold was removed (the 15 required files still are) and the runs re-checked with the same checker; no run was re-executed. One Haiku run still fails `L-crud-5entities` (it never created the `*_handlers.go` files the prompt names).
- Sizes: the write-heavy references write 420 to 1,100 lines (docs 576, scaffold 620, port 597, expression evaluator 578, CRUD 1,097, tests 419, migration 12 files edited). The real heavy runs are 2 to 4 times bigger (REAL-LOGS.md: p50 about 2,000 lines, 14 files).
- Apportioning: Write/Edit/heredoc/text split is by serialized size; calibrated on 18,711 single-text and 474 single-Write real messages. "other" = commands and remaining tool inputs. Write-block "re-read" counts later requests of the parent thread only.
- Heredoc writes by Bash are counted as writing only when the command is a heredoc or long redirect to a file; Haiku used Bash heredocs a lot, and interpreter writes would fall in "other".
- Machine load average during these runs 5 to 20 (mean 6 large, 20 for the small Haiku pass), so wall times are noisy; cost and token numbers are not affected.
- Devin is free; its tokens are reported without cost. Only one host build and one model per host; n=2 per task, so per-task cells are indicative, the tier means (14 write-heavy runs per model) carry the conclusions.

## Spend
Claude runs 6.53 USD (large Haiku 0.58, large Sonnet 3.49, small Haiku 0.18, small Sonnet 2.29), plus about 4.1 USD for four Sonnet authoring sessions that wrote the tasks and their reference solutions, plus under 0.1 for pilots: about 10.7 USD of the 20 USD cap. Devin 0.
