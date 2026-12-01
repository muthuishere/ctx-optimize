# COMPARISON: ctx-optimize OFF vs ON on gson (final report, 3 pairs)

Rules: no savings claim without evidence; one pair is one sample per arm; token counts are provider usage as recorded in the agent's own transcript (deduped by message id); cost is COMPUTED-FROM-ACTUAL-USAGE with prices.json (source/date inside); anything not in the transcript is MISSING. See README.md for how OFF/ON is realised and what is NOT equalised.

## Pilot: easy task 1 (pair 1), recorded, not evidence of savings

Task finished in under a minute with 6 to 10 Bash calls; flags without --tools (no Grep/Glob). The fixed prefix dominates cost.

| metric | A (OFF) | B (ON) | B vs A |
|---|---:|---:|---:|
| assistant msgs | 7 | 10 | +43% |
| tool calls | 6 | 10 | +67% |
| uncached input tok | 14 | 20 | +43% |
| output tok | 4,796 | 6,902 | +44% |
| cache-read tok | 235,945 | 384,391 | +63% |
| cache-write tok | 34,324 | 37,891 | +10% |
| tool-result bytes | 21,670 | 24,759 | +14% |
| wall s | 31.05 | 56.54 | +82% |
| API duration s (stream result) | 28.03 | 49.62 | +77% |
| cost USD (computed) | 0.2089 | 0.2591 | +24% |
| prefix tok (turn 1) | 28,864 | 28,909 | +0% |
| last-turn context tok | 46,767 | 50,334 | +8% |
| prefix cost USD | 0.1328 | 0.1417 | +7% |
| non-prefix cost USD (growth + output) | 0.0761 | 0.1174 | +54% |
| grader score | 21 | 21 | +0% |
| grader all_pass | True | True |  |

- models: A ['claude-sonnet-5-5'], B ['claude-sonnet-5-5']; session ids A 27a39a6e-7fb9-406d-a619-eb65dcbd44c8, B 84ae88e1-f6da-42e5-a3d4-f50ae6340398
- B contamination/use check: A tool calls mentioning ctx-optimize: 0 (must be 0); B tool calls mentioning ctx-optimize: 0, of which graph verbs: 0
- isolation check (tool inputs that mention paths outside the arm's own worktree): A none; B none
- tool calls A: {'Bash': 6} ; B: {'Bash': 10}

## Hardened task 2

### Pair 2

| metric | A (OFF) | B (ON) | B vs A |
|---|---:|---:|---:|
| assistant msgs | 14 | 15 | +7% |
| tool calls | 16 | 14 | -12% |
| uncached input tok | 28 | 30 | +7% |
| output tok | 12,727 | 10,541 | -17% |
| cache-read tok | 476,929 | 452,343 | -5% |
| cache-write tok | 44,277 | 38,300 | -13% |
| tool-result bytes | 48,945 | 37,029 | -24% |
| wall s | 203.9 | 73.4 | -64% |
| API duration s (stream result) | 78.56 | 68.48 | -13% |
| cost USD (computed) | 0.3521 | 0.3039 | -14% |
| prefix tok (turn 1) | 17,549 | 18,442 | +5% |
| last-turn context tok | 51,285 | 45,308 | -12% |
| prefix cost USD | 0.093 | 0.0996 | +7% |
| non-prefix cost USD (growth + output) | 0.2591 | 0.2043 | -21% |
| grader score | 28 | 28 | +0% |
| grader all_pass | True | True |  |

- models: A ['claude-sonnet-5-5'], B ['claude-sonnet-5-5']; session ids A 9e4a89da-5821-49d8-a38e-fb45f189e24a, B 3b952a68-3443-4f0a-9d51-ac87d088ddef
- B contamination/use check: A tool calls mentioning ctx-optimize: 0 (must be 0); B tool calls mentioning ctx-optimize: 0, of which graph verbs: 0
- isolation check (tool inputs that mention paths outside the arm's own worktree): A ['listing of the experiment root']; B none
- tool calls A: {'Bash': 11, 'Grep': 2, 'Read': 3} ; B: {'Bash': 14}

### Pair 3

| metric | A (OFF) | B (ON) | B vs A |
|---|---:|---:|---:|
| assistant msgs | 11 | 14 | +27% |
| tool calls | 11 | 14 | +27% |
| uncached input tok | 22 | 28 | +27% |
| output tok | 14,853 | 13,577 | -9% |
| cache-read tok | 383,877 | 459,409 | +20% |
| cache-write tok | 47,360 | 41,245 | -13% |
| tool-result bytes | 52,316 | 36,245 | -31% |
| wall s | 96.77 | 88.98 | -8% |
| API duration s (stream result) | 92.55 | 82.96 | -10% |
| cost USD (computed) | 0.3764 | 0.3467 | -8% |
| prefix tok (turn 1) | 17,549 | 18,442 | +5% |
| last-turn context tok | 54,368 | 48,253 | -11% |
| prefix cost USD | 0.0877 | 0.0977 | +11% |
| non-prefix cost USD (growth + output) | 0.2887 | 0.249 | -14% |
| grader score | 28 | 28 | +0% |
| grader all_pass | True | True |  |

- models: A ['claude-sonnet-5-5'], B ['claude-sonnet-5-5']; session ids A 03574699-6e5e-43a5-880b-4f411fcabaaf, B f8e602aa-2fa2-4d56-b183-e530fbb47ee1
- B contamination/use check: A tool calls mentioning ctx-optimize: 0 (must be 0); B tool calls mentioning ctx-optimize: 0, of which graph verbs: 0
- isolation check (tool inputs that mention paths outside the arm's own worktree): A none; B none
- tool calls A: {'Bash': 11} ; B: {'Bash': 13, 'Edit': 1}

### Across 2 task-2 pairs (B vs A per pair, then mean and sample sd)

| metric | pair 2 | pair 3 | mean | sd |
|---|---:|---:|---:|---:|
| assistant msgs | +7% | +27% | +17% | 14 |
| tool calls | -12% | +27% | +7% | 28 |
| uncached input tok | +7% | +27% | +17% | 14 |
| output tok | -17% | -9% | -13% | 6 |
| cache-read tok | -5% | +20% | +7% | 18 |
| cache-write tok | -13% | -13% | -13% | 0 |
| tool-result bytes | -24% | -31% | -28% | 5 |
| wall s | -64% | -8% | -36% | 40 |
| API duration s (stream result) | -13% | -10% | -12% | 2 |
| cost USD (computed) | -14% | -8% | -11% | 4 |
| prefix tok (turn 1) | +5% | +5% | +5% | 0 |
| last-turn context tok | -12% | -11% | -11% | 0 |
| prefix cost USD | +7% | +11% | +9% | 3 |
| non-prefix cost USD (growth + output) | -21% | -14% | -17% | 5 |
| grader score | +0% | +0% | +0% | 0 |

## Cost assumptions

Sonnet 5.5 list prices from prices.json, 1h cache-write rate where the transcript records a 1h split. Host-reported cost (Claude Code's own line) is in each usage.md as a cross-check. The one-off graph build for arm B (about 2 s on this corpus, raw/pairN/armB-setup.log) is not in arm B's tokens or wall time.

## Limitations (fill in with the verdict once the coordinator closes the experiment)

- 2 to 3 pairs, one sample per arm per pair: not a statistically powered comparison. Model nondeterminism and the agent's own search path dominate.
- One codebase (gson), one language (Java), one kind of task (feature across many files).
- Not equalised: the owner's global CLAUDE.md and skills load in both arms; arm B has the pointer files; no filesystem sandbox between arms; arms run concurrently so API latency is shared.
- No Maven on this machine: agents verify with a javac helper, the grader runs a javac harness, not the project's own test suite.
- Correctness is the hidden grader's 24 behaviour + 4 convention checks (task 2), not a human review.

## Isolation, graph use and hooks

- Pair 1: no isolation leak, neither arm ran ctx-optimize. Pair 2: arm A ran one `ls` on the experiment root (directory names only, nothing opened); arm B none. Pair 3: no leak in either arm (checked by scanning every tool input for other arms' paths, the store, cfg, the demo folder and the grader). Pair 2 arm A also had a hung tool call and its claude process lingered after its result; the coordinator killed it. For pair 2 the API duration (78.6 s) is used instead of wall (203.9 s). The per-pair table lists both.
- **Arm B never queried the graph in any pair**: 0 tool calls mentioning ctx-optimize in pairs 1, 2 and 3, although the CLAUDE.md pointer block was loaded (verified by a probe). In B the only thing that could act was the hook. It saved 2, 3 and 2 compressed outputs (artifacts in the arm's store) in pairs 1, 2 and 3, all on Bash results. So "ON" here means "hooks compressed two or three large Bash outputs", not "the agent used the graph".
- Order: arm A was started first in all three pairs (randomised draw; pair 1 was started B first by the coordinator). Arms of a pair ran concurrently, so API latency is shared.

## Cost split: fixed prefix vs the rest

The turn-1 context (system prompt, tools, global instructions, the task) is re-read on every later turn. Pair 1 (no `--tools`): about 28.9k tokens, 55 to 64% of cost. Pairs 2 and 3 (`--tools`, `--strict-mcp-config`): 17.5k tokens (A) vs 18.4k (B), prefix cost 0.088 to 0.100 USD, which is 24 to 33% of a 0.30 to 0.38 USD run. B's prefix is about 5% larger because of the pointer files. The non-prefix part (context growth plus output) is where context acquisition shows up: 0.261, 0.259 (A) vs 0.204, 0.249 (B) in pairs 2 and 3 across those runs, i.e. -21% and -14%.

## Verdict

**Verified.**
- All six runs finished and every arm passed the hidden grader (21/21 on task 1, 28/28 on task 2): correctness did not differ between arms.
- Token and cost numbers are the provider's recorded usage, deduplicated by message id, and match Claude Code's own cost line.
- On task 2, B's computed cost was lower in both pairs (-14%, -8%; mean -11%, spread 4 points) and B's tool results were smaller (-24%, -31% bytes returned to the model). On the pilot, B was +24%.
- The hook shrinks single large results by 67 to 93% and saves the original recoverably (run.sh, fallback/).

**Inconclusive.**
- Whether ON saves cost on this kind of task. n=2 on task 2 cannot show a saving or a loss: the direction is consistent but the sample is two runs per arm, the pilot went the other way (+24%, n=1), and run-to-run variation of the same arm (the agents took 11 to 17 turns and chose different search tools) is plausibly as large as the differences seen. No saving is claimed.
- Why B was cheaper on task 2. The graph was not used, so the candidate cause is the hook compressing Bash output (bytes returned -28% on average), but A also read fewer and different things in pair 2 (it used Grep and Read, B used only Bash), so the comparison is confounded by the agents' own choices.

**Not measured.**
- Any effect of the graph on an agent's cost (the agent never used it); larger tasks (task 2 still took 11 to 16 tool calls, 1 to 3 minutes, below the 20 to 40 target); other models, languages and repositories; image compression in a live session; provider-billed image tokens; output delegation; the project's own JUnit suite (no Maven here).

