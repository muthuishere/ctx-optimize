# Spike #34 — model evaluation and end-to-end cost/quality benchmark (design and protocol)

Status: protocol for independent review. **No benchmark has been run and nothing is claimed about savings.** Parent #27. Objective: comparable independently verified outcomes at lower total cost and lower premium-subscription consumption; latency is secondary. V = verified, L = not done.

## 1. Primary sources (read this session; they report quality, not cost per verified success)
| Source | What it actually states | Relevance |
|---|---|---|
| Aider "Separating code reasoning and editing" (2024-09-26) | Architect/editor pairs on aider's code-editing benchmark. Solo baselines: o1-preview 79.7%, claude-3.5-sonnet 77.4%, gpt-4o 71.4%, o1-mini 61.1%, gpt-4o-mini 55.6%. Best pair o1-preview + (o1-mini or deepseek) 85.0%; Sonnet with itself 80.5%. Says the editor "can be assigned to an appropriate model based on cost, speed and code editing skill"; **no dollar figures** | On one benchmark, pairing lifted pass rate a few points over the solo baseline (best pair 85.0% vs o1-preview solo 79.7%; Sonnet with itself 80.5% vs 77.4%). The best pairs have the **strongest** model as architect, so it is not evidence that a cheap model can replace a strong one, and Aider's editor-only role is not a full worker agent loop (A4). Says nothing about our setup or cost |
| spotify/portal-ai-plugins (README, undated) | A "shunt" plugin (Claude Code only) "routes I/O-heavy agent work, bulk file reads and boilerplate generation, to AiKA modes running cheaper worker models". **No results stated** | Prior art for cheap-worker routing; not evidence of savings |
| AlphaCodium, arXiv 2401.08500 (2024-01-16) | CodeContests validation set: GPT-4 pass@5 from 19% (single direct prompt) to 44% with a test-based multi-stage iterative flow on one model | Supports test-driven iterate-and-fix loops; it is **not** strong/weak collaboration; accuracy only, no cost; test-split figure not checked |
Strong/weak collaboration research is **not yet surveyed** (the one unmet item of #34). Candidates to fetch and verify before citing, none verified here: FrugalGPT, RouteLLM, cascade and speculative-style routing papers, any Spotify write-up beyond the README. Spotify's README is a product description, not research. None of the three measures cost per verified success, which is exactly the gap this benchmark fills.

## 2. Arms (same tasks, same acceptance tests, same verifier)
| arm | description |
|---|---|
| A0 | premium-only: the parent model does the whole task (the no-delegation control) |
| A1 | native cheaper subagent of the host (Claude Code subagent on a cheaper model; Devin equivalent only if available on the plan) |
| A2 | CLI delegation skill, **no** SessionStart pointer |
| A3 | CLI delegation skill **with** the fixed pointer |
| A4 | external ToolNexus worker loop (#31) with deterministic verification and resume (#32), worker model = user pick (cheapest tool-calling model that passes a smoke test, plus one self-hosted if available) |
A2/A3/A4 need #31's `delegate` command; they cannot run before it exists. A0 and A1 can run earlier and give the baseline.

## 3. Fixtures (pinned, committed, offline)
Tiers: T0 tiny edit (one function), T1 single-file feature plus test, T2 multi-file feature with tests, T3 refactor with existing tests as the oracle, T4 debugging a seeded failing test, T5 OpenSpec apply of a small prepared change (tasks.md oracle plus tests). Each fixture = repo snapshot (commit sha), task text, hidden acceptance tests the worker cannot see or edit, protected-file list, and the #32 verifier. Languages: Go and TypeScript first. Seeds are fixed; each fixture is validated by confirming the oracle fails before and passes after a reference solution.

## 4. Trials, pins, power
- Model identifiers are pinned and recorded per run (provider id, date); a model or config change invalidates earlier rows.
- n per arm per fixture is chosen after a pilot from the observed variance; the **protocol requires reporting full distributions** (pass/fail per trial, token and cost per trial), Wilson intervals for pass rates, and bootstrap intervals for cost per verified success. With n=10 per cell a Wilson interval is about +-25 points, so detecting a 30-point gap needs about n=20 per arm on **pooled** fixtures, not per fixture. The minimum detectable effect is computed from the pilot and printed with every table; comparisons are **paired by fixture** (McNemar or a permutation test), never ranked by interval overlap.
- Blocked by fixture and arm, order randomised within blocks, and interleaved to control time-of-day and cache effects; elapsed time between trials is logged because cache TTL (5 min or 1 h tiers) changes premium cost (#35).

- **Cache regimes:** either force cold cache with gaps longer than the TTL or record cache-read share per trial and report both regimes.
- **Drift canary:** rerun A0 on one fixed fixture at the start and end of every batch; a changed result invalidates the batch.
- **Stopping rule:** each arm has a spend gate; a batch stops at the gate and reports what it has.

## 5. Metrics (all recorded per trial)
Verified outcome (#32 state, not worker self-report); premium input, output, cache-read and cache-write tokens from the host transcript or JSON (Claude Code per-call `usage`; Devin `--export` metrics: no cache-write or cost field available there, #35); worker tokens and, **only if the user supplied per-token prices**, worker cost; evaluator (JEV/classifier) calls and tokens; retries and resumes; review overhead (parent tokens spent on verification and handoff); wall time; tool-call error rate; escalations. Derived: **cost per verified success** = (premium API-equivalent cost + worker cost + evaluator cost) / verified successes, shown with failures' cost included (failed trials still cost).
**Subscription quota is reported separately from API spend.** Quota consumption on a subscription plan is not observable from the client; only API-equivalent cost is. The report states both, never converts one into the other, and never infers quota from API rates. No prices are hard-coded anywhere; prices come from a user file with a date.

**Per-host token definition.** Premium tokens are defined per host and compared only within a host (Claude Code: per-call `usage` incl. cache read/write; Devin: `prompt_tokens`/`cached_tokens`, no cache-write or cost). Devin gets its own table; no cross-host normalisation is attempted.
**Zero-success cells.** Cost per verified success is undefined with zero successes: report "n/a, k failures, total spend S" plus cost per attempt, and only quote cost per success where successes exist.

## 6. Overhead and controls
- Tiny tasks (T0) quantify the fixed cost of the skill description (listed every turn on some hosts), the pointer, handoff writing and verification; the expected outcome is that delegation loses here, and the report must show the break-even task size.
- A0 on every fixture is the quality ceiling and cost baseline; **A0+skill** (delegation skill installed, never used) isolates the static overhead of the skill listing and pointer.
- Negative controls: ordinary chat and a trivial edit with the skill installed measure false delegation (already 0/24 at n=12 per cell in #33, a weak bound).

## 6b. Fixture traps
Fixtures are freshly written or mutated (never public benchmarks or famous katas) to limit training-data contamination; the snapshot ships **without git history**; hidden tests live in a verifier-owned directory and protected files are hashed after every trial; each fixture carries a no-op mutant and a test-deleting mutant that the #32 verifier must reject.

## 7. Outputs
Scripts (committed, versioned), raw redacted results (no prompts containing private data, no secrets), a results table per tier and arm, **cost per verified success with intervals**, selection guidance stated as empirical profile per model ("model X passed tier T at rate r over n trials on date D"), explicitly not a guarantee or an admission gate; re-run on model or config change.

## 8. Cost of the benchmark itself (estimate, not spend)
Premium-only arms on 6 tiers x 3 fixtures x n=10 is 180 runs; at haiku-class prices a run is cents, at premium-class it is dollars, so the premium arms dominate. The first pass proposes **haiku as the "premium" stand-in only to debug the harness**, with real premium numbers requiring an explicit owner budget. Nothing paid is run. Owner direction 2026-11-26: run the **$0 arms first** (mock, local, free tier) and bring a priced plan for the premium arms later.

## 9. Acceptance criteria
1. Fixtures validated (oracle fails before, passes after).
2. Harness reproduces a pilot with identical verdicts on rerun (determinism of the verifier).
3. Metrics schema and the quota/API separation implemented; no hard-coded prices.
4. A0 and A1 baselines run and published with intervals before any claim about A2-A4.
5. A written statement of the power limit with every table.
6. Independent review of the harness before the full run is funded.
