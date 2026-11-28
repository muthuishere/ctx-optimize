# #33 end-to-end measurement with the real delegate command (2026-11-26)

Parent: Claude haiku (Claude Code, project-scoped skill, `--setting-sources project`, only `Bash(ctx-optimize delegate:*)` and file edits allowed). Worker: a local scripted mock endpoint (no worker spend). Binary: feat/31-delegate build. Skill: the revised candidate (commands match the real CLI). Raw rows: raw-e2e.jsonl.

| arm | prompt | n | skill loaded | delegate status | delegate run | Wilson 95% (run) | cost |
|---|---|---|---|---|---|---|---|
| skill | chat | 10 | 0 | 0 | 0 | 0%-28% | $0.004 |
| skill | pos | 30 | 0 | 0 | 0 | 0%-11% | $0.208 |
| skill | tiny | 10 | 0 | 0 | 0 | 0%-28% | $0.010 |
| skill+ptr | chat | 10 | 0 | 0 | 0 | 0%-28% | $0.005 |
| skill+ptr | pos | 30 | 2 | 2 | 0 | 0%-11% | $0.199 |
| skill+ptr | tiny | 10 | 0 | 0 | 0 | 0%-28% | $0.013 |

Total: 100 runs, **$0.439** reported API-equivalent cost (cap approved: remaining ~$0.78 of $1; earlier spikes spent ~$0.22).

Reading: with a configured worker and the real command, **no run (0/30 per arm) reached `delegate run`**. The fixed SessionStart pointer arm loaded the skill and checked `delegate status` in 2/30 runs (7%, 95% about 2%-21%); the skill alone did neither (0/30). Negative controls (chat, tiny edit): 0/20 per arm. In the other runs haiku wrote the code itself, as it did before the command existed. Conclusions are limited: one small model, one prompt, a 6-turn window, no OpenSpec context, and the skill asks the model to confirm with the user before the first delegation, which a non-interactive `-p` run cannot do, so a conservative model stops there. The honest takeaway is that discovery by a cheap parent is **rare without explicit user direction**; delegation is realistically user- or workflow-triggered (e.g. an OpenSpec apply step the user opts into), not something to rely on a model choosing unprompted.

Spend this round: $0.439. Cumulative for #33: about $0.67 of the $1 cap (first round 0.092 + 0.128 + pilots 0.007 earlier, this round 0.439).
