# #35 real-issue delegation runs (premium parent, real work)

Date 2026-11-29. Claude Code 2.1.332. Follows `RESULTS-arms-pilot.md` (Sonnet parent, synthetic tasks). This run answers: does the delegation rule still trigger and save with a **premium parent on real GitHub issues**, with a writer one tier down (never haiku)?

Targets: **private repo A (Go API + CLI, refund feature)** and **private repo B (CLI subcommands)**. Both are private; this file holds aggregates only. Each run was one fresh headless session in its own throwaway git worktree from the same base commit, same prompt (the issue text verbatim plus constraints), nothing pushed, no PR, no issue comments, no deploys. The gate was run by me on the final tree, not taken from the host's claim.

## Answer in one paragraph
On real work an Opus parent follows the rule line only **about 1 time in 3** (R1 wording 1/3, reworded RW 1/2), versus 6/6 on the synthetic write-heavy tasks. A **hook that injects the same rule as a standing project rule fired in 2/2 runs (Opus parent 1/1, Fable parent 1/1)**; n is tiny. When delegation happened with the Opus-to-Sonnet pairing the run was cheaper (list-price **3.02-3.55 USD vs 4.09-4.46 for stock, -17% to -29%**), but the non-delegating R/RW runs were also 9% cheaper than stock, so run-to-run noise is about 10-15% and only the hook run clearly separates. The saving is **not** the writer's cheaper output price (that bound is 0.08-0.25 USD per run): it comes from fewer parent turns, each of which re-reads the whole cached session (about 100-200k tokens) at Opus prices. With a **Fable parent and an Opus writer the delegation cost 40% MORE** (7.47 vs 5.34 USD): the writer re-read its own context for 100+ turns and its tokens cost 5.19 USD. Quality: every run passed the gate; a blind Opus judge could not tell delegated from stock diffs (confidence 55-64, "practically very close", verdicts split 2-2). Devin: premium Devin models were blocked by the account's daily quota, so only the **free** pair was run (parent `swe-2-1-max`, child `swe-2-flash-medium`): neither run delegated, so Devin with a premium parent is **untested**.

## Method and what was held fixed
- Claude host: `claude -p` (stream-json), host login with `--setting-sources project` (as in the pilot); the owner's global user instructions load in every arm equally. Parent `--model opus` (claude-opus-5-5) or `fable` (claude-fable-5-2). Writer = the pilot's `ctx-worker` agent with its model pin changed to sonnet (Opus parent) or opus (Fable parent).
- Arms. **S**: stock. **R1**: agent + the pilot's rule line appended to the repo CLAUDE.md. **RW**: agent + a rule reworded for real issues ("when the plan is settled and more than about 100 lines of new code or tests remain to be written, hand that writing to ctx-worker with the plan, the file list and the acceptance command; do the investigation and the small edits yourself"). **H**: agent + the R1 sentence injected by a UserPromptSubmit hook framed as a standing project rule (injected unconditionally here; no CLAUDE.md line). Kit files stayed uncommitted and are excluded from diff stats.
- Guard rails installed as a PreToolUse hook in the worktree's project settings: blocks git push, gh, kamal/deploy tasks, ssh/scp/rsync, sec, non-local curl, any call of the two repos' own CLIs without a local API, anything matching delete on them, and writes to deploy/migration paths. each repo's CLI API variable pointed at 127.0.0.1. The first guard version also blocked heredocs that merely contained the word "sec" (a false positive that hit both Devin runs once each); the rule was narrowed to the command position afterwards. No real block happened in any Claude run; no diff touches a protected path.
- Cost = the host's total list-price estimate per model (`modelUsage`), not a bill (subscription). Output tokens split by `tokens.mjs` (exact thinking; the rest apportioned over text/tool blocks). Child token counts come from the result event's per-model usage, not the stream (the stream carries only snapshot usage for child messages).
- Load: the box ran at load average 5-17 (other agents), so wall times are not comparable between runs and are given only for completeness. The repo's own gate (`task check`) took 11 minutes on an idle-ish baseline; under load its Go API package hit Go's 10-minute default test timeout in two stock-shaped runs (exit 201, no test failed). I re-ran those two with a 40-minute timeout and they passed; later runs used the longer timeout from the start.
- n is 1-3 per arm. One run proves little.

## Issue A (Claude, Opus parent unless stated)
Columns: parent output tokens, writer output tokens, split of the parent's output as **thinking / Write-tool new files / Bash (patch commands and heredocs) / other (text, subagent prompt, edits)** in percent, cache-read tokens (all models), list cost parent / writer / total, **new files (count / lines)** and **edited files (count / lines added)**, tool errors.

| run | arm | pairing | writer calls | gate | wall min | turns | parent out | writer out | parent out split % | cache read | parent USD | writer USD | total USD | new files / lines | edited files / lines | tool errs |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| c-S | S | Opus, no writer | 0 | pass (re-run) | 52 | 89 | 45.2k | 0 | 16/0/79/5 | 12.2M | 4.46 | 0.00 | **4.46** | 1 / 98 | 22 / 555 | 0 |
| c-S2 | S | Opus, no writer | 0 | pass | 41 | 76 | 41.4k | 0 | 18/8/68/6 | 10.9M | 4.09 | 0.00 | **4.09** | 1 / 121 | 20 / 472 | 1 |
| c-R | R1 | Opus + Sonnet writer | 0 | pass (re-run) | 30 | 77 | 37.5k | 0 | 16/11/68/5 | 10.3M | 3.76 | 0.00 | **3.76** | 2 / 168 | 18 / 435 | 1 |
| c-R2 | R1 | Opus + Sonnet writer | 1 | pass | 23 | 54 | 35.3k | 13.2k | 19/12/58/10 | 7.0M | 3.14 | 0.42 | **3.55** | 1 / 156 | 21 / 507 | 0 |
| c-R3 | R1 | Opus + Sonnet writer | 0 | pass | 31 | 78 | 39.4k | 0 | 18/8/67/6 | 11.2M | 4.16 | 0.00 | **4.16** | 2 / 185 | 19 / 483 | 0 |
| c-RW | RW | Opus + Sonnet writer | 1 | pass | 22 | 65 | 33.7k | 8.2k | 14/14/63/10 | 7.4M | 3.26 | 0.28 | **3.54** | 2 / 156 | 23 / 442 | 1 |
| c-RW2 | RW | Opus + Sonnet writer | 0 | pass | 32 | 74 | 36.3k | 0 | 15/0/80/5 | 9.5M | 3.75 | 0.00 | **3.75** | 1 / 98 | 22 / 488 | 1 |
| c-H | H | Opus + Sonnet writer | 3 | pass | 46 | 39 | 23.2k | 24.6k | 19/0/54/27 | 6.2M | 2.31 | 0.71 | **3.02** | 1 / 196 | 22 / 456 | 0 |
| c-FS | S (Fable) | Fable, no writer | 0 | pass | 16 | 41 | 36.9k | 0 | 14/0/82/4 | 4.8M | 5.34 | 0.00 | **5.34** | 1 / 141 | 21 / 856 | 1 |
| c-FH | H (Fable) | Fable + Opus writer | 2 | pass | 17 | 13 | 14.1k | 60.2k | 32/0/16/53 | 11.0M | 2.27 | 5.19 | **7.47** | 1 / 200 | 26 / 1162 | 2 |

Arm means (Opus parent): S 4.27 USD (2 runs); R1 3.82 (3 runs, 1 delegated: 3.55 vs 3.76/4.16 when it did not); RW 3.65 (2, 1 delegated); H 3.02 (1). Fable parent: S 5.34, H 7.47 (1 each).

### Delegation rate: did the rule trigger?
| arm | wording | Opus parent | Fable parent |
|---|---|---|---|
| R1 | pilot sentence in CLAUDE.md ("creating or rewriting multiple files or a file over 100 lines ...") | 1 of 3 | not run |
| RW | reworded for real issues | 1 of 2 | not run |
| H | same R1 sentence as a standing rule from a hook | 1 of 1 (3 writer calls) | 1 of 1 (2 writer calls) |
Reference: 6 of 6 for an Opus parent on the synthetic write-heavy tasks (arms3, separate report). Both reworded and original CLAUDE.md lines fired at about the same low rate, so the wording did not obviously matter; only n=2-3, so a rate between 20% and 70% is consistent with all of it.

### Why the rule rarely fires on real work: the shape of the work
- Real issue A is a **patch job**: 1-2 new files (98-200 lines, a test file) and 18-26 existing files edited (435-1162 added lines). 80-90% of the added lines are edits inside files that already exist.
- The Opus parent never used the Write tool for those edits. It applied them with 54-92 Bash calls (python/sed patch scripts, heredocs): **54-80% of its output tokens are Bash patch commands**, 14-19% thinking, 0-14% Write-tool new files. A rule that says "creating or rewriting multiple files or a file over 100 lines" almost never matches that picture from the agent's seat: no single step looks like "write many files".
- Issue B (Devin, below) is the opposite shape (4 new files, 544-646 lines, largest 317-334) and the free parent still did not delegate.
- I tried to resume the R1 and RW non-delegating sessions for one turn and ask the model why. Both attempts were refused by the platform's safeguard on Opus 5.5 ("reasoning extraction"); I did not rephrase to get around it. What I have instead: (a) no assistant text in any non-delegating run mentions ctx-worker (the agent was listed at session start and the rule line was in context); (b) a **replay** (a fresh Opus, no tools, given the same CLAUDE.md, agent and issue, asked *before starting* whether it would delegate) answered **yes**, citing the rule and the many files. So the rule is understood at planning time and is dropped later in the agentic loop. That replay is not the original session's reasoning.

### Where the tokens (and the saving) went
- Stock Opus run: about 41-45k output tokens, of which 7-8k thinking and 30-38k Bash patch commands; 76-89 turns, **11-12M cache-read tokens**.
- Delegating Opus run: parent output 23-35k, writer 8-25k (Sonnet); parent turns 39-65, cache reads 6-7M (parent) plus about 1M (writer).
- **Saving bound** (writing tokens moved x price difference, Opus 20 vs Sonnet 10 USD per MTok output): writer output 13.2k / 8.2k / 24.6k tokens gives at most **0.13 / 0.08 / 0.25 USD** per run. The observed cost gaps to the stock mean (4.27) were 0.72 / 0.73 / 1.25 USD. The remainder is fewer parent turns: each skipped turn avoids a cache read of the whole session at 0.20 USD per MTok (11.6M tokens in a stock run = 2.3 USD of its 4.3), and the writer's own context is much smaller. So with a one-tier-down writer the saving is mostly a context-length effect, not a price effect, and it is small compared with noise except for the hook run.
- Honest caveat: the non-delegating R1/RW runs (3.76, 4.16, 3.75) averaged 3.89, 9% under stock with no delegation at all, so about half of the observed delegated-vs-stock gap could be noise.
- **Fable parent, Opus writer**: only a 2x price gap (40 vs 20 USD per MTok output). The Fable parent wrote 14k tokens (2.27 USD) and the Opus writer 60k tokens (5.19 USD, including 10.4M cache-read tokens over a long loop of edits and test runs). Bound for moved tokens: 60k x 20 USD/MTok = 1.2 USD; actual change was **+2.13 USD (+40%)**. Delegation here was strictly worse: the writer is less efficient per feature than the Fable parent (Fable stock: 41 turns, 36.9k output, 5.34 USD) and it also produced a bigger diff (1,362 added lines vs 997). It finished, gate passed, 0 parent rewrites of child files.
- Other hygiene facts: in all 4 delegating runs the parent never rewrote a file the writer wrote (0 rewrites); tool errors 0-2 in every run; no run hit the 25 USD or 90-minute limit.

### Quality (blind read)
Five pairs of diffs, each given unlabeled and in random order to a fresh Opus session with the issue text and no tools ("which better meets the acceptance points and why; can you tell them apart?"). It judges diffs only; it cannot run the gate (all gates passed separately).
| pair (A vs B as shown) | verdict | confidence | judge's own remark |
|---|---|---|---|
| S vs R1 (non-delegating) | S | 60 | very close |
| S2 vs R1 (delegated) | R1 | 60 | very close |
| S2 vs H (delegated) | S2 | 55 | very close |
| S vs RW (delegated) | S | 55 | barely distinguishable |
| Fable S vs Fable H (delegated) | H | 64 | marginal |
Delegated diffs won 2 of 4 comparisons; nothing systematic. Every diff met every acceptance point on paper (API route and its status codes, CLI command with printed idempotency key, console action, tests, docs); differences were test depth, small mock-fidelity gaps and which spec docs were updated. I read no diff as missing an acceptance point.

## Issue B (Devin, free models only)
The paid Devin plan's daily quota was exhausted by earlier runs (shared account), and the owner ruled out premium Devin models for this batch, so this is **not** the premium-parent test. Parent `swe-2-1-max`, child profile `swe-2-flash-medium` (the two free families; SWE-2.1 max assumed the stronger). Arm R = user-level AGENTS.md with the pilot's Devin rule line + the ctx-worker profile (confirmed listed in the session's subagent profiles) in a temp config dir; both arms had the same guard hook. Models are free, so there is no list cost; tokens only.

| run | arm | writer calls | gate | wall min | parent calls | parent out tokens | input (fresh / cache read) | new files / lines | edited files / lines | tool calls (exec/edit/read/other) |
|---|---|---|---|---|---|---|---|---|---|---|
| d-S | S | 0 | pass* | 22 | 116 | 76.0k | 0.40M / 13.9M | 4 / 646 | 15 / 798 | 52 / 2 / 2 / 9 |
| d-R | R | 0 | pass | 22 | 105 | 73.8k | 0.58M / 12.3M | 4 / 544 | 19 / 875 | 42 / 11 / 2 / 4 |
*One test in an unrelated demo package timed out under load in the gate (15 s deadline) and passes alone in 0.8 s; everything else passed.
Neither run delegated even though the work was new-file heavy (about 600 lines in 4 new files) and the profile and rule were loaded. Blind judge (S vs R, random order): R, confidence 64, "practically distinguishable mainly because of repo invariants" (it found one run had missed the cross-tenant route walk exemptions); that is run-to-run variation between two non-delegating runs, not an effect of the rule. Both diffs contain no delete command (a test asserts the unknown command is refused).

## Verdict
1. **Does the rule still trigger with a premium parent on real work?** Partly. The CLAUDE.md line fired in 2 of 5 Opus runs (R1 1/3, RW 1/2); the hook-injected standing rule fired in both runs where it was tried (Opus and Fable). The synthetic 6/6 does not carry over: on real issues the work is mostly patches to existing files done through Bash, and the rule's trigger ("creating files") rarely matches any step. Rewording toward "when more than about 100 lines remain to be written" did not clearly help (1/2).
2. **Does it save?** With Opus to Sonnet: yes in the 3 delegated runs, 17-29% under the stock mean, but run noise is 10-15% (non-delegating arms were 9% cheaper too), the price-difference part is tiny (<=0.25 USD), and the effect is smaller turn count. Only the hook run (-29%, 39 vs 76-89 turns) stands out. With Fable to Opus: **no, worse by 40%**; the 2x price gap does not pay for a writer that needs its own long loop.
3. **Quality:** no detectable difference; the blind judge could not separate delegated from stock (55-64% confidence, split verdicts).
4. **Devin premium parent:** not measured (quota). Free-only pair: 0/2 delegation on a new-file-heavy issue.
5. **What would settle it:** n of at least 5 per arm to beat the 10-15% noise; the hook arm tried on more issues and with a Sonnet parent and a cheap external writer; and a cost check that the writer's own turn count stays below the parent's (the Fable run shows the failure mode).

## Budget and safety
Claude list-price equivalent about 47 USD of the 60 cap (10 implementation runs 43.1 USD, 5 blind judges about 3.5 USD, small replays); Devin free models, 0 USD. No run exceeded 25 USD or 90 minutes. Nothing pushed, no PR, no issue comments, no deploys; throwaway worktrees and branches kept for the CEO (listed in the private evidence file). Raw streams stay in a local kit directory and are not committed.
