# Resolve bare member names; never answer a missing identifier by fuzzy match

Status: accepted 2026-12-22. Rule, measurements and kill criteria: `docs/adr/2026-12-22-bare-member-name-resolve.md`.

## Tasks

- [ ] probe tests per tier, the ambiguous cases, not-found and exit code
- [ ] `internal/analyze` tiers and the not-found error; `card`, `affected`, `change-plan`, `explain`, help text
- [ ] `task ci`, `task golden` with corpora, four sessions, linux-block card/affected CPU time
