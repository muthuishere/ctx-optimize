# ADR 44 — `delegate verify`: the parent's independent check (issue #32)

Status: owner-directed via CEO 2026-11-26 ("integrate the #32 verifier with an independent review"). Spike: docs/spikes/32-closed-loop-verification.md (its first shell verifier was wrong and was replaced after review).

## Decision
`ctx-optimize delegate verify|snapshot` in the MAIN binary (stdlib only, no model, no network): a Go port of the reviewed verifier. States verified | incomplete | blocked | unknown; a worker's self-report is never read. Checks: structured `go test -json` events (skips are not passes, printed "--- PASS" is not an event); the worker's suite meets `min_tests`; baseline protected tests replayed over a COPY of the worker's code must all pass; frozen files byte-identical; criteria are validated (unknown fields, negative values, absolute or `..` paths -> unknown); (after independent review: the replay removes every worker-written `_test.go` and runs ONLY the baseline's tests, because `go test -json` turns a TestMain's printed `--- PASS` text into real events; `min_tests` >= 1; protected/frozen paths must exist in the baseline; worker `TestMain`/`os.Exit` in `init` or new tests is named; test runs get their own process group and are killed whole on timeout; symlinks and modes survive the replay copy and count in the snapshot) a tree hash (`snapshot`, `.git` excluded) detects a stale workspace -> blocked. Exit 0 only for verified.
## Not done
Other languages; mutation sanity (revert the worker's non-test diff and expect failures); the optional downgrade-only JEV criterion check (#25 `Decide`); automatic invocation by `delegate run` (the parent calls verify itself, by design).
## Tests
internal/verify: ten fixture outcomes (honest, false claim, deleted, emptied, skipped, fake PASS, renamed, partial, go.mod changed, no go.mod), bad criteria, unsafe paths, stale snapshot, missing trees; internal/app: the CLI verdicts and exit codes.
