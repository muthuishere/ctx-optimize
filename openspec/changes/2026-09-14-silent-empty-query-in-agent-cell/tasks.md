## 1. Reproduce (no product code)

- [x] 1.1 Preserve the raw Codex stream of the failing cell (`evidence/django_017__ctx-optimize.jsonl`)
- [x] 1.2 Rule out zero-hit rendering (`TestNoMatchesRendersHint`) and the query string (6,680 B under `codex sandbox`)
- [ ] 1.3 H1: stdout-byte-counting wrapper on PATH ahead of the binary; rerun `django_017 / ctx-optimize` N=20 on Codex; record empty-rate and wrapper counts
- [ ] 1.4 H2: enumerate every `cmdQuery` / `federatedQuery` return path; run the exact query under `zsh -lc` with the cell's env and cwd
- [ ] 1.5 H3: rerun under `codex sandbox` with the lookup index removed; capture denied writes with `fs_usage`
- [ ] 1.6 H4: confirm no gather overlapped 10:27–10:28; rerun with the store read-only
- [ ] 1.7 Write the cause (or "not reproduced at N=20") into `proposal.md`

## 2. Owner decision

- [ ] 2.1 Owner accepts / amends the invariant (read verbs never exit 0 with empty stdout)

## 3. Implement (only after 2.1)

- [ ] 3.1 Table test over every read verb's return paths asserting non-empty stdout or non-zero exit
- [ ] 3.2 Fix the cause found in 1.x
- [ ] 3.3 `task ci` and `task golden` green; scoreboard unchanged
- [ ] 3.4 Update the repowise-bench arm page open item (ADR 36)
