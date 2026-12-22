# What does ctx-optimize save? (measured 2026-12-06)

## Real use, 2026-12-15 to 22: far below the logged figure

One developer, mostly code mode: the log claims 384 MB saved; the real context saving is between about zero and about
11 MB (~3M estimated tokens), against 77 MB of tool results that entered context. Details and limits: [real-use-2026-12.md](real-use-2026-12.md).

## Update, full product on Claude Code (Sonnet 5.5 lead, 2026-12-06): still no net saving on short tasks

The batches below used an older build (hooks, instruction block and graph only: no worker routing, no large-read gate). We re-ran the same five tasks with the **full product on** (`delegate claude on` workers, `shunt-mode route`, everything else as before), Sonnet 5.5 lead, 3 reps per arm per task, 30 sessions, all answers correct, with the workers' transcripts now counted (the old script read the lead only). Report, method, every cell and raw rows: [e2e/results/savings-claude-full-2026-12-06.md](../e2e/results/savings-claude-full-2026-12-06.md).

| sum of the five task medians | OFF | ON (full) | ON vs OFF |
|---|---|---|---|
| prompt tokens | 801k | 848k | -6% (ON more) |
| list-price cost | $0.4084 | $0.4381 | -7% (ON more) |

- ON cost more on 4 of 5 tasks at the median (the screenshot was +4% cheaper); ON used more prompt tokens on 4 of 5. The one token win is code navigation (+13% median, +35% best of 3), where the lead ran `ctx-optimize card` instead of several greps.
- Tool-result bytes fell 72% (screenshot), 77% (noisy suite) and 49% (edit), and none of that reached the token or cost columns.
- **The extra parts never engaged:** the Sonnet lead dispatched 0 workers and triggered 0 shunt denials in 15 ON sessions (it answered every task itself, with grep and small reads). The gate was checked armed afterwards. So on these tasks the full product costs the same as the older build; the routing and gate are for tasks that read large files whole or fan out, which this suite does not contain (see the shunt results in `e2e/results/shunt-*`).
- Same size as the older batches (their sums of medians: -5% and +0% tokens, -7% and -4% cost); per-task differences between runs are inside the spread between the two old batches.
- What would change the answer, not measured: long sessions, whole-read and fan-out tasks, other lead models, answer quality on hard questions. Nothing here supports quoting a token or cost saving for short Claude Code tasks.

**Older batches (older build, no routing, no gate), kept as measured:**

**Short answer: on short agent tasks, about nothing on Claude Code and slightly negative on cost. On OpenCode it splits: a real saving (about half the prompt tokens) when a command dumps a huge result, and a 20-50% cost on tasks whose results are small. The wins are in specific shapes of work.**
Full tables, method, list prices and raw rows: [e2e/results/savings-2026-12-06.md](../e2e/results/savings-2026-12-06.md). Runner: `e2e/savings/run.sh`.

## What was measured (Claude Code; OpenCode is the last section)

A real Claude Code session per cell (klark, interactive), OFF (no ctx-optimize at all) vs ON (this branch's binary, installed for real: hooks, input-compress text + image, instruction block, `up` on the repo), on **Haiku 5.5** and **Sonnet 5.5**, five tasks (a noisy failing suite, code navigation in gin, a 1 MB log, a screenshot, a small edit), 3 reps per cell, then the whole thing run a second time as an independent batch. Every one of the 120 sessions answered correctly (checked on disk), so the numbers below are pure cost, not quality trade-offs. Prompt tokens = input + cache creation + cache read summed over turns, from the host transcript.

## Result (sum of the five task medians; positive = ON saved)

| | prompt tokens, batch 1 | prompt tokens, batch 2 | list-price cost, batch 1 | list-price cost, batch 2 |
|---|---|---|---|---|
| Haiku 5.5 | +3% | +3% | -5% | -5% |
| Sonnet 5.5 | -5% | +0% | -7% | -4% |

By task (prompt tokens, median, range across the two batches and the two models; best-of-3 in brackets):

| task | result | why |
|---|---|---|
| noisy failing suite | -6% to -1% (best-of-3 up to +32% on Haiku) | the tool result did shrink (Sonnet 9.3 KB to 1.6 KB, -83%), but Claude Code already caps Bash output near 30 KB, so the agent never saw 534 KB, and the saved ~2k tokens roughly cancel the added instruction block |
| code navigation (gin) | -7% to +36% | wins only when the graph shortens the run (3 turns instead of 5); the same cell lost 7% when it did not. This is the one real lever and it is high-variance at n=3 |
| 1 MB log, one question | -7% to -6% | nothing to compress: the agent greps; ON pays the instruction block for no benefit |
| screenshot | 0% to +1% | tool-result bytes fell 72% (203 KB to 56 KB), but Claude Code already downsizes images before the API, so tokens per turn barely move (about -200) |
| add a parameter, update callers | -8% to +12% | fewer turns in some reps (5 vs 6), none in others |

## What this says

- **Fixed cost vs variable saving.** OFF already carries about 35-38k prompt tokens per turn (Claude Code's own system prompt, tools, skills). ON adds about **+2.3k per turn** (the instruction block and the hook context), roughly +6%, paid on every turn. Compression only repays that when a tool result is large *and* stays in the context for several turns. These tasks are 3-6 turns long, so the added block usually wins.
- **Cost is a little worse than tokens**, because the extra block is written to the 1-hour cache at 2x the input price on the first turn, which is consistent with Sonnet's ON cells costing about 14% more on nav and log.
- **Ranges, not the best cell.** The best-of-3 numbers (+32%, +36%) are real runs but they are the lucky draw in a distribution whose median is about zero. Quote the medians.
- **What was not measured and could change the answer:** long sessions where big outputs persist for dozens of turns (this is where compression should compound), tasks where the OFF agent would read a large file whole, paid or vision models on OpenCode, and the quality side (does the graph help on hard questions an agent would otherwise get wrong?).

## OpenCode (partial result)

OpenCode v2.3.0, free model `opencode/deepseek-v4.1-flash-free`, ON binary built from `main` 4898ea7 (it contains `feat/ctx-opencode`, whose tip is an ancestor of `main`), same five tasks, OFF vs ON installed for real, tokens read from OpenCode's own session database. The owner's real opencode service (PID 13093 on :49374) was checked before and after every cell and never changed; every test opencode ran `--standalone` with private dirs.

**It is partial**: OpenCode's free tier ran out part-way ("Free usage limit reached", HTTP 429). Rep 3 is missing everywhere except the noisy task, and the screenshot task has no data. n per cell is 6 / 5 / 4 / 4 (noisy / nav / log / edit), two batches pooled, 22 cells dropped as infrastructure failures. Cost is n/a (a free model has no list price).

| task | prompt tokens, ON vs OFF (median; best in brackets) | note |
|---|---|---|
| noisy failing suite | +49% (best +2%) | 5 of 6 OFF agents put 20-53 KB of output in context (63-84k tokens); ON always put in 2.5-3.4 KB (32-40k). When the OFF agent filtered the output it was as cheap as ON |
| code navigation (gin) | -47% (best -21%) | ON took 6 and 8 turns in 2 of 5 runs |
| 1 MB log | -34% (best -50%) | ON answered wrong 2 of 4 times, OFF 0 of 4: the model's own awk string-comparison bug, not shown to be caused by ctx-optimize |
| screenshot | no data | quota |
| add a parameter, update callers | -32% (best -23%) | |
| sum of the four medians | -2% | one +49% cancelling three of -30 to -47%; not a typical result |

Why it differs from Claude Code: OpenCode keeps up to about 52 KB of a command's output in context (Claude Code caps near 30 KB), so there is more to compress; and its base request is only about 6k prompt tokens, so the roughly 1.2-1.7k per request that ctx-optimize adds (instruction block, skill list, hook context) is +20-30%, against +6% on Claude Code's 36k.

## Caveats

Claude Code: n=3 per cell (two batches, 6 in total, never pooled in the tables); OpenCode: n=4 to 6 per cell, the two batches pooled, one free model; two parallel runners on a shared, busy Mac (load average 5-40 at start, recorded in the results file), so wall seconds are not a latency claim; list prices (not billed amounts), with Haiku's cache-read price assumed at 0.05x input; ON's `up` seconds are not counted in the wall column; the OFF arm is Claude Code with its own output and image limits, which is the honest baseline but shrinks the headroom.
