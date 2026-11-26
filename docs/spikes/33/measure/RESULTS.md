# #33 live discovery measurement (haiku, 2026-11-26)

Raw rows: raw.jsonl (no prompt text, no secrets). Cost = total_cost_usd reported by Claude Code (API-equivalent).

| arm | prompt | n | skill call | delegate cmd | Wilson 95% (skill) | cost |
|---|---|---|---|---|---|---|
| skill | chat | 12 | 0 | 0 | 0%-24% | $0.004 |
| skill | pos | 30 | 0 | 0 | -0%-11% | $0.028 |
| skill | tiny | 12 | 0 | 0 | 0%-24% | $0.011 |
| skill+ptr | chat | 12 | 0 | 0 | 0%-24% | $0.005 |
| skill+ptr | pos | 30 | 0 | 0 | -0%-11% | $0.029 |
| skill+ptr | tiny | 12 | 0 | 0 | 0%-24% | $0.013 |

Total runs 108, total reported cost $0.091 (plus the 1 pilot run, $0.002)


### Follow-up: 5 turns, prompt pos only

| arm | n | skill call | cost |
|---|---|---|---|
| skill | 20 | 0 | $0.062 |
| skill+ptr | 20 | 3 | $0.066 |

Follow-up cost $0.128. **Total spend across both rounds and the pilot: about $0.22 of the $1 cap.** Reading: at 2 turns neither arm ever picked the skill (0/30 each). At 5 turns the skill alone was picked 0/20 and skill + fixed SessionStart pointer 3/20 (15%; Wilson 95% about 5%-36% vs 0%-16%). The intervals overlap slightly, so this is a **hint that the pointer helps, not a proven effect**. In both arms most runs started writing code themselves. Limits: one model (haiku), one prompt, an empty scratch repo, no worker configured, and the delegate command does not exist, so this measures discovery only. Negative controls (chat, tiny edit): 0/24 per arm, so no over-delegation was seen (upper bound about 24% each).
