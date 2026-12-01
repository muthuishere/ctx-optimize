# A/B experiment: gson tasks, ctx-optimize OFF vs ON

**Status 2026-12-01.** Pair 1 = easy-task PILOT (task 1, PROMPT.md, 6 to 10 Bash calls, under a minute: too small to test context acquisition; kept as a recorded pilot). Pairs 2 and 3 = hardened task 2 (PROMPT-task2.md, nesting-depth feature across about 8 files, reference solution 28/28, untouched tree fails). `TASK=2 launch.sh` adds `--tools Bash,Read,Edit,Write,Grep,Glob --strict-mcp-config` to BOTH arms: without `--tools`, claude 2.1.333 in `-p` mode offers no Grep/Glob (verified from the init event of pair 1); with it the init tool list is exactly those six and no MCP tools, so Read/Grep/Glob hooks are exercised identically in both arms. Pair 1 ran without these flags.

## What ON means (the pointer a real user gets)
ON = graph pointer + store + hooks. Arm B's worktree carries what `ctx-optimize up` writes: `CLAUDE.md` and `AGENTS.md` (identical 1,945 byte block telling the agent to query the store before grep/read) and `.ctxoptimize/instructions.md` (20,582 bytes, the deep doc), plus the store and the project-only compression switch and hooks. Verified with a cheap probe that the agent in arm B sees the block ("Yes ... ctx-optimize query/card/change-plan"). Caveat: the block names `~/ctxoptimize/gson-origin/`; the real store is at `CTX_OPTIMIZE_STORE` (set in arm B's environment, so the commands work: verified `ctx-optimize query` answers from it). The prompt is word-for-word the same in both arms and never mentions ctx-optimize. If arm B never queries the graph, that is a valid result and is reported as such.

One task (PROMPT.md), two arms, same pinned gson commit 828a97b, same model, flags and prompt. Matched pairs; each arm is a fresh headless `claude -p` session in its own klark worktree.

## How OFF and ON are realised
| | Arm A (OFF) | Arm B (ON) |
|---|---|---|
| worktree | klark worktree, branch pairN-armA-off, clean 828a97b | klark worktree, branch pairN-armB-on, 828a97b + untracked `.ctxoptimize/`, `AGENTS.md`, `CLAUDE.md` (written by `ctx-optimize up`) |
| graph store | none; `CTX_OPTIMIZE_STORE` points at a regular FILE so any ctx-optimize call an agent tries fails ("not a directory") | built by `ctx-optimize up` into `~/ctxo-ab-exp/store/pairN-B` |
| compression | no hooks (`--settings` = `{}`) | `config input-compress on --project` (text + image, this repo only); hooks lifted from a throwaway config dir into the arm's `--settings` file |
| owner's global config | untouched | untouched (setup runs through e2e/lib/guard.sh with HOME / XDG / CLAUDE_CONFIG_DIR / store pinned under ~/ctxo-ab-exp; guard reported UNCHANGED) |

Identical in both: `--model sonnet` (resolved id is recorded from the transcript), `--setting-sources project` (the owner's user settings and hooks are NOT loaded, verified: no ctx-guard context in the smoke transcript), `--dangerously-skip-permissions`, headless `-p`, the same prompt file, the same `EXP_TOOLS` javac helper.

## NOT equalised (read before trusting a difference)
- The owner's global CLAUDE.md and skill roster load in both arms, including its ctx-optimize block and the ctx-optimize skill. In arm A that block says "no .ctxoptimize: offer to build the graph"; an agent in A may try `ctx-optimize up` and fail. The coordinator checks the transcript for that (contamination check).
- Arm B has three extra files in its tree (the pointer blocks). That is part of what "ON" means in a real repo.
- Arm B's graph build time is NOT in the arm's wall time or tokens (it is a one-off, ~seconds, recorded in raw/pairN/armB-setup.log).
- No filesystem sandbox: agents could in principle read the demo folder or the other arm's tree. The prompt says to stay in the cwd; collect.sh's transcript scan lists any path outside the cwd that an agent touched.
- The hidden grader lives in this repo, not in either worktree. It was validated against a reference solution (passes 17/17 behaviour + 4 conventions) and against the untouched tree (fails the new-constant checks; 3 "existing behaviour unchanged" checks pass by design).
- Model nondeterminism: a pair is one sample per arm. See COMPARISON.md for variance.

## Files
- `PROMPT.md` verbatim prompt. `harness/` javac helper + two annotation stubs (no Maven installed on this machine). `grader/` hidden checks + convention checks. `usage-report/` transcript reader (SKILL.md + script + prices.json). `setup.sh`, `launch.sh`, `collect.sh`, `compare.py`. `raw/` per-pair logs.
- Verification of the usage report: on a finished 770-message transcript its computed cost was 25.76 USD vs Claude Code's own cost line 25.79 (0.1%, the gap is lines written after the last cost-state record); on the 3-message smoke transcript computed 0.0804 = host 0.0804, tokens identical to the stream result.
