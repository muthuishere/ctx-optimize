# Const-bound functions in TS/JS/TSX

Status: accepted 2026-12-22. Decision, scope, measurements and kill criteria: `docs/adr/2026-12-22-const-bound-functions.md`.

## Tasks

- [ ] probe tests for every top-level and class-field form, doc comment, and locals that must stay out
- [ ] emit the nodes in `internal/extract/code`
- [ ] `task ci`, `task golden` with corpora, four sessions, ts-typescript CPU time and store size, calls-edge diff
