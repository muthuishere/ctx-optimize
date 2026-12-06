# Claude Code savings, full product, 2026-12-06

**Question:** with the FULL ctx-optimize product on, does Claude Code (Sonnet 5.5 lead) use fewer bytes, tokens, dollars or seconds than with no ctx-optimize at all?
**Answer on these five tasks: no. ON used 6% more prompt tokens and 7% more list-price dollars than OFF (sum of the five task medians), and about the same wall time. The extra product parts (worker routing, the large-read shunt gate) never engaged: 0 worker dispatches and 0 shunt denials in all 15 ON sessions.** Bytes in the tool results did shrink on 3 of 5 tasks (screenshot -72%, noisy suite -77%, edit -49%), but Claude Code already caps or downsizes those, so the tokens barely moved. Quote the medians below, not the best-of-3 cells.

All 30 sessions answered correctly (checked on disk): 15/15 OFF and 15/15 ON. No cell was dropped. Cost of the run at list prices: $2.54 (plus one 2-session smoke test, $0.16, not in any table).

## Method

- **Harness:** the existing one, merged from feat/savings-report (9aa8c04): `e2e/savings/run.sh`, `tasks.sh`, `measure.py`, `report.py`, `gen_log.py`, `mkimage.sh`, the edit fixture. `tasks.sh` is unchanged. This run used `FULL=1 KLARK_SESSION=ctx-optimize0test MODELS=sonnet REPS=3 RUN_TAG=claude-full-2026-12-06 bash e2e/savings/run.sh`.
- **Versions:** claude 2.1.337 (Claude Code); lead `--model sonnet` = claude-sonnet-5-5 (pinned, every cell); ctx-optimize built from this worktree at **3ab4f4c** (clean tree; the built binary reports 0.0.0-dev because it is a plain `go build`); gin corpus at 75ccf94d605a05fe24817fc2f166f6f2959d5cea. Subscription (no API key, no paid API).
- **OFF:** no ctx-optimize: no hooks, no store, no instruction block, no graph (`--setting-sources project --settings {}`). Checked: with that flag a Claude Code session sees only its built-in agent types (fork, claude, claude-code-guide, Explore, general-purpose, Plan, statusline-setup, web-fetch), none of the ctx-* workers that sit in the owner's real config dir, so OFF carries no hidden ctx-optimize.
- **ON (the full product, all in a throwaway HOME / XDG / CLAUDE_CONFIG_DIR / COPILOT_HOME / OPENCODE_CONFIG_DIR / CTX_OPTIMIZE_STORE):** `install --claude --compress --instructions --yes`; `config input-compress on`, `image on`, `audit on`; `delegate claude on` (4 managed workers: **ctx-scout = haiku**, **ctx-builder, ctx-researcher, ctx-verifier = sonnet**; `CLAUDE_CODE_SUBAGENT_MODEL=sonnet`, `..._EFFORT=medium`; the worker files are copied into each task repo's `.claude/agents` because `--setting-sources project` is used); `config input-compress shunt-mode route` (the large-read gate); then `up --instructions --yes` on every task repo (graph, CLAUDE.md pointer) before the agent starts. The ON settings file holds four hooks: `post-tool`, `pre-tool`, `shunt`, `routing-pointer` (SessionStart); global config `shunt_mode: route`. The instruction block reached the model before turn 1 in 15/15 ON sessions and 0/15 OFF.
- **The shunt gate was verified armed, not assumed:** after the run, the hook was fed a whole `Read` of gin.go (732 lines) from an ON task workspace with the run's own config: it answered `deny` with the pointer to ctx-scout, and allowed the second whole read in the same session. So 0 denials means the lead never asked for a whole read of a big file, not that the gate was off.
- **Cells:** 5 tasks (noisy failing suite, nav in gin, 1 MB log, screenshot, edit) x 2 arms x 3 reps = 30 fresh interactive sessions through klark session ctx-optimize0test; arm order alternates by rep (OFF first on reps 1 and 3, ON first on rep 2); each cell is one prompt; correctness is checked on disk (answer.txt, or build + vet + test + a hidden test for edit).
- **Accounting (changed for this run, see "What changed in measure.py"):** prompt tokens = input + cache creation + cache read, summed over every assistant message, read from the host transcripts, **lead + every worker transcript**; each message priced at its own model's list price; the lead alone, the workers alone, tool-result bytes, dispatches and shunt denials are separate columns. Prices (USD per MTok): Sonnet 5.5 in 2.00, out 10.00, cache read 0.10; Haiku 5.5 in 0.10, out 0.50, cache read 0.005 (assumed 0.05x input); cache write 1.25x input (5 min) or 2x (1 h, what Claude Code uses). List prices, not billed amounts.
- **Machine load:** shared, busy Mac. uptime at start: load averages 6.62 6.91 5.85; the 1-minute load at the end of each cell ranged 6.29 to 43.31 (logged per cell in the .log). Wall seconds (prompt sent to idle, 3-17 s per cell) are therefore noise-level and not a latency claim.
- **Statistics:** n = 3 per cell. "Best verified" = the rep with the fewest prompt tokens; "median" = per-metric median of the 3 reps. Savings % = (OFF - ON) / OFF, so **negative = ON cost more**.
- **What changed in measure.py (and why it matters):** the earlier version read the lead transcript only. A run that delegated to a cheaper subagent would then look cheaper than it was, because the workers' tokens were missing. It now also reads `<session>/subagents/agent-*.jsonl` (with their `.meta.json` for agent type and model). In this run it changed nothing, because no worker ran; the old 120-session batch had no workers either, so its numbers stand. Verified on a real session with six general-purpose subagents (16.4M prompt tokens, of which 3.1M were the workers').

## Headline: sum of the five task medians (Sonnet 5.5)

| metric | OFF | ON (full) | ON vs OFF |
|---|---|---|---|
| prompt tokens | 801k | 848k | **-6%** (ON more) |
| list-price cost | $0.4084 | $0.4381 | **-7%** (ON more) |
| output tokens | 2,150 | 2,014 | +6% (ON fewer) |
| wall seconds (noise-level) | 52 | 54 | -4% |
| worker dispatches / worker tokens | 0 / 0 | 0 / 0 | none engaged |
| shunt denials | 0 | 0 | none engaged |

## Losses, stated plainly

- **Cost: ON cost more on 4 of 5 tasks at the median** (noisy -9%, nav -14%, log -16%, edit -4%); only the screenshot was cheaper (+4%). Prompt tokens: ON more on 4 of 5 (noisy -29%, log -8%, edit -7%, image -1%); fewer only on nav (+13%).
- **The fixed cost shows on a task with nothing to compress.** The 1 MB log: both arms take 4 turns and a 659-byte tool result, ON adds +11k prompt tokens (about +2.7k per turn; the added text is the instruction block, the hook context and, probably, the four worker descriptions: I did not split it) and +16% cost. The cost penalty is larger than the token penalty because the added text is written to the 1-hour cache at 2x the input price.
- **noisy -29% on tokens is two of three ON reps taking an extra turn:** in ON reps 1 and 2 the lead, after a grep-filtered `go test`, also ran `cat noisy_test.go; ls` (5 turns, 193k) where OFF always stopped at 4 turns (150k). The third ON rep matched OFF's turn count (153k). The compressed result was 77% smaller (9,285 B to 2,149 B); I did not establish why the lead looked at the source next. It is a real loss in this sample and may be partly variance at n = 3.
- **nav: one win in turns, still a cost loss.** ON used 4, 5 and 3 turns (median 4) against OFF's 5, 5, 5, because the lead ran `ctx-optimize card handleHTTPRequest` in all three ON reps (4 ctx-optimize CLI calls in total; in edit, two ON reps ran only `command -v ctx-optimize`, an existence check, not a graph query). Tokens: +13% median, +35% best; cost -14% median, -6% best, because the added block is paid on every turn.
- **edit: ON worse on the median (-7% tokens, -4% cost) but the OFF reps were uneven** (7, 6 and 4 turns; ON 6, 7, 5). Treat as a wash.
- **Wall time (noise-level, not a latency claim):** at the median ON was slower on noisy (13 s vs 9 s), faster on nav (9 s vs 11 s) and equal on log, image and edit.

## What the full product added over the hooks alone: nothing measurable here

- **Worker routing never engaged.** The lead never called the Agent tool in any of the 30 sessions (tool mix per cell in the .toolmix.txt: leads used Bash, one Read for the image, one Write). Sonnet decided each task was small enough to do itself. So `delegate claude on` cost the ON arm its context (the routing pointer and the four worker descriptions) and bought nothing.
- **The shunt gate never fired.** The lead never read a big file whole: the 1 MB log was grepped (Bash), gin.go was reached by `ctx-optimize card`, grep and, in OFF, a 28-line `sed` range; the gate lets all of those through. The only Read in any session was the 2400x1500 screenshot (images are never gated).
- **Where the routing and gate do engage** is on tasks that invite a whole read of a large file or a multi-file investigation; see `e2e/results/shunt-*` (haiku lead, "list every cmd* function in a 167 KB file"). That is a different task shape from these five and is not claimed here.

## Comparison with the older 120-session batch

The older batch (docs/savings.md before this change; `savings-full-*.tsv` = batch 1 and `savings-repl-*.tsv` = batch 2; built from 5cdadd5, ctx-optimize v0.20.0 plus the harness) is an **older build without worker routing, without the shunt gate and without the config-scope changes**: ON there was hooks + instruction block + graph only, no `delegate claude on`, no `shunt-mode`. Its accounting counted the lead only (no workers existed). Sonnet rows only, same five tasks, same prompts, same 3 reps, medians; each cell reads `prompt tokens / cost / wall` as ON-vs-OFF savings (positive = ON cheaper):

| task (sonnet, medians of verified reps) | NEW: tokens / $ / wall | old batch 1: tokens / $ / wall | old batch 2: tokens / $ / wall |
|---|---|---|---|
| noisy | -29% / -9% / -44% | -1% / -0% / -25% | -1% / +0% / -22% |
| nav | +13% / -14% / +18% | -7% / -14% / +0% | -7% / -14% / +0% |
| log | -8% / -16% / +0% | -7% / -14% / +0% | -7% / -14% / -11% |
| image | -1% / +4% / +0% | +1% / +7% / +29% | +1% / +7% / +14% |
| edit | -7% / -4% / +0% | -8% / -13% / +24% | +12% / -2% / +0% |
| **sum of the five medians** | -6% / -7% / -4% | -5% / -7% / +8% | +0% / -4% / -4% |
Read: the full product lands where the older build did (sum of medians -6% tokens / -7% cost now; -5% / -7% and +0% / -4% then). Per-task differences between batches (for example nav -7% then, +13% now, or edit -8% then, +12% in batch 2) are the same size as the spread between the two old batches themselves, so none of them is a real change. Both agree: no net saving on short Sonnet tasks.

## What this does and does not show

- It shows the **per-task cost of switching the product on, on short tasks, with Sonnet as lead**. It does not show long sessions where one large output stays in context for dozens of turns (where compression should compound), tasks where the lead would read a large file whole or fan out to workers, other lead models (a pricier lead is where cheap workers should matter most; not tested here), or answer quality on hard questions.
- n = 3 per cell on a loaded machine; OFF reps were near-identical in tokens on noisy, nav and image (spread under 1%) while ON reps were not (nav 115k to 193k, noisy 153k to 193k), so ON carries most of the variance.
- Nothing here supports a marketing claim of token or cost savings on short Claude Code tasks. What can be quoted: bytes in tool results fell 72% (screenshot) and 77% (noisy suite) and 49% (edit); the saving did not reach the token or cost columns.

## Raw data

- Rows: `e2e/results/savings-claude-full-2026-12-06.tsv` (28 columns: task, model, arm, rep, lead+worker prompt tokens, output tokens, lead turns, lead tool-result bytes, status, total cost, instruction-block-seen, lead model, ok, wall s, hook rows, lead prompt/out/cost, worker prompt/out/msgs/cost/bytes, workers dispatched, dispatches, unpriced messages, shunt denials, shunt rows). Log with per-cell load: `savings-claude-full-2026-12-06.log`. Chart data: `savings-claude-full-2026-12-06.json` (every cell plus per-task aggregates). What each lead did: `savings-claude-full-2026-12-06.toolmix.txt` (`e2e/savings/toolmix.py`). Comparison script: `e2e/savings/compare.py`.
- Guard verdict at the end of the run: the real ~/ctxoptimize config, audit log, Claude and Devin settings were UNCHANGED (97 audit lines before and after).

# Full tables (generated by e2e/savings/report.py from the TSV)

## sonnet: OFF vs ON (full product)

| task | stat | OFF prompt tok | ON prompt tok | savings | OFF out tok | ON out tok | OFF turns | ON turns | OFF wall s | ON wall s | OFF $ | ON $ | $ saved | correct OFF | correct ON |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| noisy failing test suite | best verified | 150k | 153k | **-2%** | 269 | 295 | 4 | 4 | 9 | 8 | 0.0827 | 0.0842 | -2% | 3/3 | 3/3 |
|  | median | 150k | 193k | **-29%** | 269 | 332 | 4 | 5 | 9 | 13 | 0.0827 | 0.0901 | -9% |  |  |
| code navigation (gin) | best verified | 177k | 115k | **+35%** | 288 | 188 | 5 | 3 | 12 | 8 | 0.0746 | 0.0789 | -6% | 3/3 | 3/3 |
|  | median | 177k | 155k | **+13%** | 288 | 265 | 5 | 4 | 11 | 9 | 0.0750 | 0.0856 | -14% |  |  |
| 1 MB request log, one question | best verified | 142k | 152k | **-8%** | 266 | 268 | 4 | 4 | 7 | 11 | 0.0707 | 0.0823 | -16% | 3/3 | 3/3 |
|  | median | 142k | 153k | **-8%** | 300 | 268 | 4 | 4 | 10 | 10 | 0.0712 | 0.0826 | -16% |  |  |
| screenshot, error dialog | best verified | 115k | 115k | **-1%** | 284 | 282 | 3 | 3 | 7 | 7 | 0.0850 | 0.0810 | +5% | 3/3 | 3/3 |
|  | median | 115k | 116k | **-1%** | 284 | 282 | 3 | 3 | 7 | 7 | 0.0850 | 0.0814 | +4% |  |  |
| add a parameter, update callers | best verified | 142k | 193k | **-36%** | 461 | 867 | 4 | 5 | 10 | 15 | 0.0740 | 0.0968 | -31% | 3/3 | 3/3 |
|  | median | 218k | 232k | **-7%** | 1009 | 867 | 6 | 6 | 15 | 15 | 0.0947 | 0.0984 | -4% |  |  |
| **sum of medians over the 5 tasks with data in both arms** | median | 801k | 848k | **-6%** | 2150 | 2014 | | | 52 | 54 | 0.4084 | 0.4381 | -7% | | |

Instruction block reached the model before turn 1: noisy/OFF 0/3, noisy/ON 3/3, nav/OFF 0/3, nav/ON 3/3, log/OFF 0/3, log/ON 3/3, image/OFF 0/3, image/ON 3/3, edit/OFF 0/3, edit/ON 3/3.
Model ids seen: claude-sonnet-5-5.

## Separate metrics: bytes, tokens, cost, wall (medians over verified reps; lead = the main session, workers = every subagent transcript)

### sonnet

| task | arm | n | lead tool-result bytes | worker tool-result bytes | lead prompt tok | worker prompt tok | lead out tok | worker out tok | lead turns | lead $ | worker $ | total $ | wall s | shunt denials (sum) | worker dispatches (sum) |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| noisy failing test suite | OFF | 3 | 9,285 | 0 | 150k | 0 | 269 | 0 | 4 | 0.0827 | 0.0000 | 0.0827 | 9 | 0 | 0 |
| noisy failing test suite | ON | 3 | 2,149 | 0 | 193k | 0 | 332 | 0 | 5 | 0.0901 | 0.0000 | 0.0901 | 13 | 0 | 0 |
| code navigation (gin) | OFF | 3 | 999 | 0 | 177k | 0 | 288 | 0 | 5 | 0.0750 | 0.0000 | 0.0750 | 11 | 0 | 0 |
| code navigation (gin) | ON | 3 | 2,186 | 0 | 155k | 0 | 265 | 0 | 4 | 0.0856 | 0.0000 | 0.0856 | 9 | 0 | 0 |
| 1 MB request log, one question | OFF | 3 | 659 | 0 | 142k | 0 | 300 | 0 | 4 | 0.0712 | 0.0000 | 0.0712 | 10 | 0 | 0 |
| 1 MB request log, one question | ON | 3 | 659 | 0 | 153k | 0 | 268 | 0 | 4 | 0.0826 | 0.0000 | 0.0826 | 10 | 0 | 0 |
| screenshot, error dialog | OFF | 3 | 203,201 | 0 | 115k | 0 | 284 | 0 | 3 | 0.0850 | 0.0000 | 0.0850 | 7 | 0 | 0 |
| screenshot, error dialog | ON | 3 | 56,064 | 0 | 116k | 0 | 282 | 0 | 3 | 0.0814 | 0.0000 | 0.0814 | 7 | 0 | 0 |
| add a parameter, update callers | OFF | 3 | 4,094 | 0 | 218k | 0 | 1009 | 0 | 6 | 0.0947 | 0.0000 | 0.0947 | 15 | 0 | 0 |
| add a parameter, update callers | ON | 3 | 2,090 | 0 | 232k | 0 | 867 | 0 | 6 | 0.0984 | 0.0000 | 0.0984 | 15 | 0 | 0 |

## Every cell

| model | task | arm | rep | correct | prompt tok (lead+workers) | of which workers | out tok | lead turns | tool-result bytes (lead) | $ total | wall s | shunt denied | workers dispatched (type:model) | unpriced msgs |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| sonnet | noisy | OFF | 1 | yes | 150080 | 0 | 269 | 4 | 9285 | 0.0827 | 9 | 0 | - | 0 |
| sonnet | noisy | OFF | 2 | yes | 150099 | 0 | 270 | 4 | 9285 | 0.0827 | 7 | 0 | - | 0 |
| sonnet | noisy | OFF | 3 | yes | 150088 | 0 | 269 | 4 | 9285 | 0.0827 | 9 | 0 | - | 0 |
| sonnet | noisy | ON | 1 | yes | 193127 | 0 | 332 | 5 | 2149 | 0.0901 | 13 | 0 | - | 0 |
| sonnet | noisy | ON | 2 | yes | 193193 | 0 | 354 | 5 | 2149 | 0.0904 | 13 | 0 | - | 0 |
| sonnet | noisy | ON | 3 | yes | 153466 | 0 | 295 | 4 | 1580 | 0.0842 | 8 | 0 | - | 0 |
| sonnet | nav | OFF | 1 | yes | 177019 | 0 | 288 | 5 | 999 | 0.0750 | 10 | 0 | - | 0 |
| sonnet | nav | OFF | 2 | yes | 177014 | 0 | 288 | 5 | 999 | 0.0750 | 11 | 0 | - | 0 |
| sonnet | nav | OFF | 3 | yes | 176599 | 0 | 288 | 5 | 999 | 0.0746 | 12 | 0 | - | 0 |
| sonnet | nav | ON | 1 | yes | 154560 | 0 | 265 | 4 | 2186 | 0.0856 | 9 | 0 | - | 0 |
| sonnet | nav | ON | 2 | yes | 193298 | 0 | 313 | 5 | 2242 | 0.0900 | 10 | 0 | - | 0 |
| sonnet | nav | ON | 3 | yes | 114974 | 0 | 188 | 3 | 1534 | 0.0789 | 8 | 0 | - | 0 |
| sonnet | log | OFF | 1 | yes | 141793 | 0 | 300 | 4 | 659 | 0.0712 | 10 | 0 | - | 0 |
| sonnet | log | OFF | 2 | yes | 141717 | 0 | 266 | 4 | 659 | 0.0707 | 7 | 0 | - | 0 |
| sonnet | log | OFF | 3 | yes | 178220 | 0 | 468 | 5 | 1208 | 0.0781 | 11 | 0 | - | 0 |
| sonnet | log | ON | 1 | yes | 152793 | 0 | 266 | 4 | 659 | 0.0826 | 10 | 0 | - | 0 |
| sonnet | log | ON | 2 | yes | 152797 | 0 | 268 | 4 | 659 | 0.0826 | 9 | 0 | - | 0 |
| sonnet | log | ON | 3 | yes | 152469 | 0 | 268 | 4 | 659 | 0.0823 | 11 | 0 | - | 0 |
| sonnet | image | OFF | 1 | yes | 114927 | 0 | 284 | 3 | 203201 | 0.0853 | 6 | 0 | - | 0 |
| sonnet | image | OFF | 2 | yes | 114747 | 0 | 198 | 3 | 203031 | 0.0838 | 8 | 0 | - | 0 |
| sonnet | image | OFF | 3 | yes | 114678 | 0 | 284 | 3 | 203201 | 0.0850 | 7 | 0 | - | 0 |
| sonnet | image | ON | 1 | yes | 115641 | 0 | 282 | 3 | 56064 | 0.0814 | 7 | 0 | - | 0 |
| sonnet | image | ON | 2 | yes | 115638 | 0 | 282 | 3 | 56064 | 0.0814 | 7 | 0 | - | 0 |
| sonnet | image | ON | 3 | yes | 115398 | 0 | 282 | 3 | 56064 | 0.0810 | 7 | 0 | - | 0 |
| sonnet | edit | OFF | 1 | yes | 254348 | 0 | 1082 | 7 | 4094 | 0.0997 | 17 | 0 | - | 0 |
| sonnet | edit | OFF | 2 | yes | 217568 | 0 | 1009 | 6 | 4106 | 0.0947 | 15 | 0 | - | 0 |
| sonnet | edit | OFF | 3 | yes | 141694 | 0 | 461 | 4 | 1218 | 0.0740 | 10 | 0 | - | 0 |
| sonnet | edit | ON | 1 | yes | 231940 | 0 | 634 | 6 | 2090 | 0.0984 | 13 | 0 | - | 0 |
| sonnet | edit | ON | 2 | yes | 278692 | 0 | 1110 | 7 | 5126 | 0.1148 | 16 | 0 | - | 0 |
| sonnet | edit | ON | 3 | yes | 193009 | 0 | 867 | 5 | 1907 | 0.0968 | 15 | 0 | - | 0 |

## Losses (cells where ON cost more than OFF; median over verified reps)

- sonnet / noisy failing test suite: ON worse on prompt tokens, cost, wall time, turns (prompt tokens -29%, cost -9%, wall -44%)
- sonnet / code navigation (gin): ON worse on cost (prompt tokens +13%, cost -14%, wall +18%)
- sonnet / 1 MB request log, one question: ON worse on prompt tokens, cost (prompt tokens -8%, cost -16%, wall +0%)
- sonnet / screenshot, error dialog: ON worse on prompt tokens (prompt tokens -1%, cost +4%, wall +0%)
- sonnet / add a parameter, update callers: ON worse on prompt tokens, cost (prompt tokens -7%, cost -4%, wall +0%)

