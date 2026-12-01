# COMPARISON: ctx-optimize OFF vs ON on gson (DRAFT until the coordinator closes the experiment)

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
| cost USD (computed) | 0.2089 | 0.2591 | +24% |
| prefix tok (turn 1) | 28,864 | 28,909 | +0% |
| last-turn context tok | 46,767 | 50,334 | +8% |
| prefix cost USD | 0.1328 | 0.1417 | +7% |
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
| cost USD (computed) | 0.3521 | 0.3039 | -14% |
| prefix tok (turn 1) | 17,549 | 18,442 | +5% |
| last-turn context tok | 51,285 | 45,308 | -12% |
| prefix cost USD | 0.093 | 0.0996 | +7% |
| grader score | 28 | 28 | +0% |
| grader all_pass | True | True |  |

- models: A ['claude-sonnet-5-5'], B ['claude-sonnet-5-5']; session ids A 9e4a89da-5821-49d8-a38e-fb45f189e24a, B 3b952a68-3443-4f0a-9d51-ac87d088ddef
- B contamination/use check: A tool calls mentioning ctx-optimize: 0 (must be 0); B tool calls mentioning ctx-optimize: 0, of which graph verbs: 0
- isolation check (tool inputs that mention paths outside the arm's own worktree): A ['listing of the experiment root']; B none
- tool calls A: {'Bash': 11, 'Grep': 2, 'Read': 3} ; B: {'Bash': 14}

### Pair 3

(pair 3: not collected yet)

## Cost assumptions

Sonnet 5.5 list prices from prices.json, 1h cache-write rate where the transcript records a 1h split. Host-reported cost (Claude Code's own line) is in each usage.md as a cross-check. The one-off graph build for arm B (about 2 s on this corpus, raw/pairN/armB-setup.log) is not in arm B's tokens or wall time.

## Limitations (fill in with the verdict once the coordinator closes the experiment)

- 2 to 3 pairs, one sample per arm per pair: not a statistically powered comparison. Model nondeterminism and the agent's own search path dominate.
- One codebase (gson), one language (Java), one kind of task (feature across many files).
- Not equalised: the owner's global CLAUDE.md and skills load in both arms; arm B has the pointer files; no filesystem sandbox between arms; arms run concurrently so API latency is shared.
- No Maven on this machine: agents verify with a javac helper, the grader runs a javac harness, not the project's own test suite.
- Correctness is the hidden grader's 24 behaviour + 4 convention checks (task 2), not a human review.
