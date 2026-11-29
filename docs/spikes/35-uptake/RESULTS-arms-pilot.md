# #35 trigger-arms pilot: which way of asking gets a premium parent to hand file-writing to a cheap agent

Date 2026-11-29. Claude Code 2.1.332, parent `sonnet` (claude-sonnet-5-5) unless a row says haiku; child is the `ctx-worker` native agent pinned to `haiku` (claude-haiku-5-5). Devin 3000.15.14, parent and child both the free `swe-2-flash-medium` (the cheapest pin Devin allows; so Devin cannot show a saving here, only uptake). Pilot = 6 write-heavy tasks (`pilot-tasks.json`, built by `arms/pilot-gen.mjs`: 8-file Go service from a spec, 300-line table-driven test file, CRUD for 4 entities, port of a Python module, symbol-checked docs, 10-file migration) + 6 negative controls from tasks.json, n=2 per task per arm per host (n=12 write-heavy, n=12 negative per cell). Every verdict is a command run on the final repo plus a byte-compare of the protected seed files (hidden accept tests), never the model's claim. Kit and one command per arm: `arms/README.md`. Derived rows (no transcripts, no paths): `raw/arms-pilot/`. Full tables: `arms/pilot-table.md`.

Numbers are means per run; n=12 per cell is small (run-to-run cost noise is roughly +-10%), so a 3-6% difference is not a difference. Delegated = an `Agent` call to `ctx-worker` (no other agent type was ever spawned, 0 everywhere). Cost = `total_cost_usd`; the parent/child split is from the result event's per-model cost.

## Answer in one paragraph
Two things cause delegation on a Sonnet parent: **the rule line in CLAUDE.md (R1: 11/12, -21% cost, 12/12 verified, 0/12 false triggers)** and **a hook that injects the same sentence framed as a standing project rule (H1x: 10/12, -21%)**. Everything else tested (agent description alone, a hook that merely suggests, jevx deciding, a post-write nudge, the sentence in the system prompt) delegated **0/12** and cost the same as stock. The deny-new-files arm (W1) works only if shell file-writes are denied too, and then costs **31% more** than stock. On a Haiku parent delegation works (12/12) but is **30-35% worse than stock**, because the writer is the same model. On the large tier R1 saves **27%** of the cost of write-heavy runs (bound 48%), all 24 runs verified.

## Claude, Sonnet parent (write-heavy n=12 / negatives n=12)
| arm | what | delegated write-heavy | delegated negatives | verified | cost/run | vs arm 0 | parent out tok | child (haiku) out tok | first-request tokens |
|---|---|---|---|---|---|---|---|---|---|
| 0 | stock | 0/12 | 0/12 | 11/12 | 0.107 | | 4,457 | 0 | 18,938 |
| N2 | agent, "Use proactively ..." description only | 0/12 | 0/12 | 12/12 | 0.104 | -3% (noise) | 4,305 | 0 | 19,023 (+85: the agent listing) |
| **R1** | N2 + one rule line in CLAUDE.md | **11/12** | 0/12 | 12/12 | **0.085** | **-21%** | 1,564 | 12,455 | 19,254 (+316) |
| R1L | R1 line inside a 149-line CLAUDE.md | 11/12 | 0/12 | 12/12 | 0.101 | -6% | 1,836 | 16,299 | 21,049 (+2,111, the file) |
| H1 | hook: rule decides, injects a suggestion naming the agent | 0/12 | 0/12 | 11/12 | 0.111 | +4% (noise) | 4,612 | 0 | 19,123 (+185) |
| **H1x** | hook: same rule, injects the exact R1 sentence as a standing project rule | **10/12** | 0/12 | 12/12 | **0.085** | **-21%** | 1,617 | 11,654 | 19,136 (+198) |
| H2 | hook: jevx decides (yes fired 12/12 positives, 0/12 negatives; 175 ms per decision) | 0/12 | 0/12 | 10/12 | 0.107 | 0% | 4,429 | 0 | 19,131 |
| H3 (Write/Edit only, as specified) | PostToolUse after a >80-line write | 0/12 | 0/12 | 12/12 | 0.110 | +3% | 4,627 | 0 | 19,022 |
| H3b (+ shell heredoc/tee/redirect, fixed) | same, fires on Bash file-writes too | 0/12 (fired in 8 of 12 runs) | 0/12 | 12/12 | 0.105 | -2% | 4,344 | 0 | 19,028 |
| A1 | R1 sentence via --append-system-prompt | 0/12 | 0/12 | 12/12 | 0.107 | 0% | 4,421 | 0 | 19,102 (+164) |
| W1 (deny Write, as specified) | PreToolUse denies the parent a new-file Write | 0/12 | 0/12 | 10/12 | 0.094 | n/a | 4,537 | 0 | 19,026 |
| W1b (+ deny shell file-writes) | also denies the parent's heredoc/tee file-writes | 11/12 | 0/12 | 12/12 | **0.141** | **+31% worse** | 5,382 | 13,221 | 19,026 |

Cost split of the winners (positives): R1 parent 0.0753 + child 0.0096 = 0.0849 (stock 0.1075); H1x 0.0761 + 0.0090 = 0.0851; R1L 0.0878 + 0.0128 = 0.1006; W1b 0.1307 + 0.0102 = 0.1409. The parent keeps 15-30% of the stock output tokens (planning, spec, review) and the haiku child writes 11-16k tokens for them.

### Why the hook (H1) was ignored but the CLAUDE.md sentence was followed
The injected context **does reach the model**. In the H1 transcripts Sonnet writes, in its final answer, "I wrote the files directly instead of handing them to the `ctx-worker` agent the hook suggested, because the whole job was small" (first H1 run; it is the only one of the 12 final answers that mentions the hook, the others just report the files). So it read the hint as optional advice and used its own judgment ("the whole job was small"). The identical sentence given as a standing rule worked in two channels: CLAUDE.md (R1 11/12) and the hook with the sentence framed as "Project rule (standing instruction from the repo owner, applies to this task): ..." (H1x 10/12). What I could not separate: A1 put the same sentence in the system prompt WITHOUT that framing and got 0/12, so the difference between A1 and H1x is channel and framing together; the evidence says the "this is a rule, not a suggestion" framing and its position next to the task matter, not that CLAUDE.md is magic. I did not capture the request body (no capture proxy), so I cannot say how the hook text is wrapped on the wire; the hook API only offers `additionalContext` text (a `decision: block` would discard the prompt), so H1x is the strongest legitimate form.

### Other findings
- **Lone line vs realistic file (R1 vs R1L).** The rule still triggers inside a 149-line CLAUDE.md (11/12, 0/12 false triggers), so it is not just the easy case. The saving shrinks (-21% to -6%) but the two parent costs differ by 0.0125 USD, more than the 2.1k extra cached tokens explain (about 0.004), so part of the gap is noise at n=12; treat R1L as the honest expectation and R1 as best case.
- **W1 as specified never fired.** Sonnet writes new files with Bash heredocs (12 of 12 runs, 0 Write calls), so a Write deny is a no-op. With shell file-writes denied too (W1b) the parent adapts by delegating (11/12) but flails: 17 tool errors (vs 3-5), parent cost +74% over R1, 1 parent re-read/rewrite of a child file, wall time up. It works, but it is worse than stock.
- **H3 as specified missed the way Sonnet writes** (fired in 1 of 12 runs). The fixed version fires in 8 of 12 but the nudge is again a suggestion and is ignored (0/12). A post-write nudge also comes after the first file has already been paid for.
- **H2 (jevx):** decision correct on all 24 prompts (yes 12/12 on write-heavy, no 12/12 on negatives), 175 ms mean latency, paid hosted call (tokens only listed in `jevx stats`; no price published, not computed). Since the deterministic rule is already 6/6 and 0/6 on the pilot prompts and 0/20 false positives on the 20 old negatives, the judge adds a paid call and nothing else here. Its only advantage would be prompts the rule cannot match, which this pilot does not contain.
- **Waste.** Parent Read/Write/Edit of a file the child had written: 0 in all R1, R1L, H1x runs (1 in W1b). Parent runs the acceptance command itself after the child reports (that is verification, not counted as waste). Parent re-reads through Bash `cat` are not tracked by this harness. All spawns were foreground (0 background). No permission prompts (the harness runs with bypassPermissions, so prompts are not testable here).
- **Hooks fire inside the child.** On Claude the ctx-optimize hooks fire for the child's tool calls with `agent_id` in the payload (R1: 120 of 168 hook rows were child calls). On Devin the payload carried no `agent_id` (0 of 279 rows), so it cannot be said whether Devin hooks fire for subagents.
- **Child model matters more than the trigger.** On the pilot the haiku child wrote 12-16k tokens for what Sonnet wrote in about 3k (Haiku thinks more and rewrites; see RESULTS-large.md). That is why the saving is 21% and not the 48% bound.

## Claude, Haiku parent (cross-check; write-heavy n=12)
| arm | delegated | negatives delegated | verified | cost/run | vs arm 0 |
|---|---|---|---|---|---|
| 0 | 0/12 | 0/12 | 12/12 | 0.017 | |
| N2 | 0/12 | 0/12 | 12/12 | 0.020 | +18% |
| H1 | 12/12 | 0/12 | 12/12 | 0.022 | +30% |
| R1 | 12/12 | 0/12 | 12/12 | 0.023 | +35% |

Haiku is the cheapest model, so a haiku child gives no cheaper writer, and delegation only adds a second context and a spec. Unlike Sonnet, a Haiku parent follows even the soft hook suggestion (12/12). **Delegation on a Haiku parent is worse than stock; the rule must be conditioned on a premium parent.**

## Devin (parent = child = free swe-2-flash; n=12 write-heavy, 12 negatives; export cannot separate child tokens)
| arm | delegated | negatives delegated | verified | parent out tok | summed prompt tok |
|---|---|---|---|---|---|
| 0 | 0/12 | 0/12 | 11/12 | 6,939 | 323,944 |
| N2 | 0/12 | 0/12 | 11/12 | 6,995 | 264,344 |
| **R1** (AGENTS.md line naming run_subagent and the profile) | **9/12** | 0/12 | 12/12 | 5,598 | 277,686 |
| H1 (soft suggestion hook) | 7/7 (run stopped at n=7 positives to save time, negatives not run) | n/a | 7/7 | 2,256 | 154,445 |
| **H1x** (exact sentence as rule) | **12/12** | 0/12 | 11/12 | 4,073 | 198,250 |

Devin's UserPromptSubmit hook exists and its additionalContext reaches the model. Unlike Claude Sonnet, Devin obeys even the soft suggestion. Because parent and child are the same free model there is no money to save; delegation reduced the parent's output tokens by 19-41% and its summed prompt tokens by 14-39%. Wall time rose with R1 (136 s vs 74 s mean, load-noisy). The Devin export gives one total, so child tokens and child files are not measurable (shown as 0 files/not measured, which is not the same as the child not writing).

## Large tier (main's 12 tasks, Sonnet parent, n=2 per task), against its arm-0 rows (RESULTS-large.md)
| arm | write-kind tasks delegated | all 12 tasks verified | mean cost, 7 write-kind tasks | vs arm 0 (0.1938) | parent output tok (write) | haiku child output tok (write) |
|---|---|---|---|---|---|---|
| R1 | 14/14 | 24/24 | 0.1409 (parent 0.1145 + child 0.0263) | **-27%** | 3,356 (arm 0: 9,574) | 34,059 |
| H1x | 12/14 (migrate 0/2, tests-textutil 1/2) | 14/14 (write tasks only run) | 0.1449 | **-25%** | n/a | n/a |

R1 on the 5 non-write tasks (3 read-heavy, 2 test-fix loops): delegated 0/10, so the rule did not misfire; cost within noise of arm 0 (+13%, +1%, -25%, +2%, -22% per task, no delegation involved). **27% saving is 56% of the 48.1% net bound.** The gap is the haiku writer's own cost (0.0263/run: it writes about 3.5x the tokens a Sonnet would), the spec the parent writes, and the child's context.
One harness correction: the large checker counts changed files, and the kit's CLAUDE.md / .claude/ files counted as an extra changed file (8 of 24 R1 runs initially failed on "files changed 15 > 14"). The runner now removes kit files before checking and I re-ran the checker on the saved repos; the verdicts above are after that.

## Which arms cause delegation, which are cheaper, which waste tokens
- Cause delegation on Sonnet: R1, R1L, H1x, W1b only. On Devin: R1, H1, H1x. On Haiku: H1, R1.
- Cheaper than stock at equal verified success: R1 (-21%), H1x (-21%) on Sonnet; R1 -27% and H1x -25% on the large tier. R1L about -6%.
- Worse than stock: W1b (+31%), Haiku parent with R1 (+35%) or H1 (+30%). Equal to stock but pointless (no delegation, small first-request tax): N2, H1, H2, H3, A1, W1.
- Waste: W1b only (17 tool errors, 1 parent rewrite). R1 and H1x show none of the tracked waste.

## Recommendation for the big-tier full run
1. **R1** (rule line in CLAUDE.md / AGENTS.md; on Devin the variant naming `run_subagent` and the profile). Simplest, no hook, works on both hosts. Gate it on a premium parent model (do not install for Haiku-class parents).
2. **H1x** (deterministic UserPromptSubmit rule that injects the exact rule sentence framed as a standing project rule). Same effect as R1 without editing the user's CLAUDE.md, works on Devin 12/12, and the rule had 0 false positives on 26 distinct negative prompts (6 pilot + the 20 older ones); costs one hook process per prompt.
3. Optional third, only on Devin: R1 vs H1x are both fine there; take the hook since it reached 12/12 against 9/12.
Drop: N2 alone, H1 (suggestion) on Claude, H2, H3, A1, W1. Open before shipping: opus/fable parents were not tested; n=12 per cell; the Devin child cannot be priced; the rule text was not tuned (one wording tried per arm).

## Method and honesty notes
- Two arm-0 runs on Sonnet hung 8-10 minutes with no output on a trivially small task and I killed them (P3~r2, P6~r2); their rows count as they ended (checks run on the repo as left). Arm-0 mean wall time (181 s) is inflated by these and machine load (load average 14-40 throughout), so **wall times are not comparable across arms**. Devin H1 was stopped at 7 rows for time.
- Child output tokens are result-event total minus parent tokens (the stream only carries final usage for parent messages). Devin splits are not measurable.
- Hooks run in every arm except 0 (the ctx-optimize compress hooks, as in the earlier #35 arms); `compress_rows` is in each row. Parent first-request tokens in the table are the stock request plus what the arm adds (listing +85, rule +230, 149-line file +2,100).
- Spend: 26.25 USD summed from Claude rows (+ about 0.1 smoke and the two killed runs unrecorded) of the 30 cap; 15 was passed during the stage-2 runs. Devin free. jevx calls were 24 paid decisions, price unknown.
- Raw transcripts and exports stayed in temp dirs and were not committed (the Devin export contains the owner's global instructions). `raw/arms-pilot/` holds derived rows only.
