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
