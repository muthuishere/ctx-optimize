## 1. Evidence (no product code)

- [x] 1.1 Preserve the raw Codex stream of the failing cell (`evidence/django_017__ctx-optimize.jsonl`)
- [x] 1.2 Rule out zero-hit rendering, the query string, sandbox, in-place rewrite (137/126), Codex exit reporting
- [x] 1.3 Codex repro N=10 via PATH (1 empty) and via pinned absolute path with idle gaps (0 empty, 8/8)
- [x] 1.4 Build in `bin/` at 10:27 / 10:45 — unconfirmable (question expired; reflog shows only WIP between commits); closed as not reproduced on a stable binary
- [x] 1.5 `qdiag` sweep over 48 questions; baseline 39/48 · 14/48 · 0.452 (`evidence/qdiag-base.json`)
- [x] 1.6 Characterize misses into P1–P5 + conjunction

## 2. Owner decision

- [ ] 2.1 Accept E1 invariant + pinned-binary rule
- [ ] 2.2 Accept E2 direction 1–6 (each lands alone, measured)

## 3. Implement (only after 2)

- [ ] 3.1 E1 invariant table test + fix
- [ ] 3.2 E2.1 exact identifier conjunction → qdiag + golden
- [ ] 3.3 E2.3 gate trigram/prefix tiers, min fragment → qdiag + golden
- [ ] 3.4 E2.4 ports out of default query → qdiag + golden
- [ ] 3.5 E2.5 collapse same-name definitions → qdiag + golden
- [ ] 3.6 E2.2 literal fallback for unmatched identifiers → qdiag + golden + perf
- [ ] 3.7 E2.6 test → subject hop → qdiag + golden
- [ ] 3.8 `task ci`, `task golden`, corpus tier green; scoreboard and speed only up
- [ ] 3.9 Re-run the Codex gate on a pinned binary (ADR 36)
