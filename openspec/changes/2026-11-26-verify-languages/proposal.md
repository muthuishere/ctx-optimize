# ADR 47 — verifier for Node and Python (ADR 44 follow-up)

Status: owner-directed via CEO 2026-11-26 (overnight $0 queue, item 3: Node/Python test runners first).

## Decision
internal/verify gets a `lang` abstraction (go, node, python). Criteria gain optional `language`; empty detects from the BASELINE tree. Node: `node --test --test-reporter=<parent reporter>`; Python: stdlib unittest through a parent runner. Each writes {done, tests[]} to a scratch file (env/argv path, outside the workspace); a run that wrote nothing is blocked. The four checks are unchanged: worker suite (min_tests, skips are not passes), baseline replay over a copy with every worker-written test file removed and the baseline's restored (test-file patterns mirror each runner's discovery), a random always-failing canary that must be reported failing with a non-zero exit, frozen files byte-identical.
Review round 1: canary now calls a real assertion (neutered assert helpers rejected); Node reporter path embedded, not in env; Python result-forging by a verifier-aware worker documented as out of scope.
## Not done
pytest/jest/vitest/TypeScript; a Node/Python analogue of the Go TestMain/init heuristic; sandboxing (malicious workers remain out of scope, as in ADR 44).
## Tests
lang_test.go: node and python fixtures (honest, false claim, deleted, skipped, fake print/early exit, frozen, extra tests), unknown language rejected, detection. The Go suite is unchanged and passes.
