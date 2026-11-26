# #34 $0 arm: harness validation on the Devin Free plan (swe-2-flash)

Date 2026-11-26, Devin CLI 2026.8.18, permission mode accept-edits (file edits auto-approved, shell not), fixture `fixtures/t1-slug` (T1: single-file feature), verifier `docs/spikes/32/verify.py` (hidden baseline tests replayed over a copy of the worker's code). Spend: $0 (free plan; Devin reports no cost field). Raw rows: `results-devin-free-t1.jsonl`.

| trials | verified | incomplete/other | seconds (min-max) | prompt tokens/trial (min-max) | completion tokens (min-max) | cached tokens (min-max) |
|---|---|---|---|---|---|---|
| 5 | 5 | 0 | 28-215 | 110790-159698 | 1050-1743 | 7808-113408 |

**What this is and is not.** It validates that the harness runs end to end and the verifier gives a verdict per trial at $0. It is **not** the premium-only arm (A0), not a cost comparison and not evidence about delegation: one host, one free model, one easy fixture, n=5 (Wilson 95% interval for 5/5 is wide). Devin reports no cache-write or cost figures on this plan, so cost per verified success is **undefined** here; only token counts are known. Because the shell was not auto-approved, the worker could not run `go test` itself, which is a limitation of this arm, not of the model.
