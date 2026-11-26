# #34 priced plan for the premium arms (needs an owner budget; nothing here is spent)

No prices are asserted. Cost = measured token volumes x a **price file the owner supplies and dates** (`prices.json`: model id, input, output, cache-read, cache-write per million tokens, date, source). Quota use on a subscription plan cannot be observed from the client and is reported separately, never converted.

## Token volumes measured so far (use as planning inputs, not as claims)
| Source | Per run |
|---|---|
| Claude Code haiku, 6-turn window, small prompt, no repo (this repo's #33 runs) | reported API-equivalent cost about $0.005-0.007 (mean $0.0068 over 60 positive runs) |
| Devin Free (swe-2-flash), T1 single-file feature, 5 runs | 110k-160k prompt tokens (up to 113k cached), 1.0k-1.7k completion tokens, 28-215 s |
| Claude Code, repeated turn after compression hook (#35) | 297 cache-write tokens on the tool turn vs 17,114 without |
A premium-class trial on a T1 fixture is therefore planned at about **120k-160k input tokens (60-70% cache-read once warm) and 1.5k-4k output tokens**; T2-T3 fixtures at 2-4x that; T5 (OpenSpec apply) at up to 6x. These are estimates from one free model and must be replaced by pilot measurements before the budget is fixed.

## Run plan (arms from the protocol; fixtures T0-T5; Go fixture set first)
| phase | arms | trials | purpose |
|---|---|---|---|
| P0 (free, done/continuing) | Devin Free, mock worker | T1 x5 done | harness and verifier validation |
| P1 pilot | A0 only | 3 fixtures x 5 trials | measure real token volume and variance; fix n from observed variance |
| P2 baselines | A0, A1 | T0-T3 x n (about 20 pooled per arm) | quality ceiling and cost baseline with intervals |
| P3 delegation | A2, A3, A4 (+A0+skill control) | same fixtures and n | cost per verified success, with failures' cost included |
| P4 repeat | A0 canary at batch start/end | 1 fixture x 3 | drift check |

## Budget formula
`budget = sum over runs of (in_tokens x p_in + cached_in x p_cache_read + out_tokens x p_out) + worker_cost + evaluator_cost`, computed from the pilot's measured means with a 1.5x safety margin, then divided into per-arm spend gates; a batch stops at its gate. Example size only: P1 is 15 runs, P2 is about 2 arms x 4 tiers x 20 = 160 runs, P3 is about 4 arms x 4 tiers x 20 = 320 runs: **~500 runs**; at the planned volumes that is on the order of 70-80M input tokens, which prices out in a range spanning roughly two orders of magnitude depending on the model tier chosen. So the first decision is the premium model, not the run count.

## Decisions needed from the owner
1. Which premium model(s) and plan (API key vs subscription) the parent arm uses; supply `prices.json` with a date.
2. A dollar ceiling for P1 (recommended small, e.g. enough for 15 runs) and permission to size P2/P3 from its result.
3. Whether A1 (native cheaper subagent) is in scope on the owner's plan.
