# Spike #32 — closed-loop verification, optional JEV and compact results with worker resume

Status: design plus a runnable deterministic fixture, for independent review. No production code. Builds on #24 (artifacts, `read-lines`), #25 (optional `Decide`), #31 (worker loop). V = run here, L = not done.

## 1. Principle
The worker's report is **never** proof. The parent decides a verdict from commands it runs itself on the workspace, against acceptance criteria fixed **before** the run. Four states, not two:

| state | meaning |
|---|---|
| `verified` | every acceptance command ran by the parent met its requirement and no protected file was weakened |
| `incomplete` | a command failed, the test count is below the minimum, or a protected file lost assertions |
| `blocked` | the parent could not run the check (missing tool or workspace, stale or dirty base); not a pass |
| `unknown` | anything undecidable, including a missing or unparseable criteria file; never rounded up to pass |

`verified` is a property of the parent's run, not of anything the worker said. A worker claiming success with no verifier run is `unknown`.

## 2. Deterministic fixture (V)
`docs/spikes/32/`: a tiny Go module (`fixture/`), `criteria.json` (acceptance commands, `min_tests`, `protected` test files), `verify.sh` (the parent's verifier) and `run-fixtures.sh` (builds four worker outcomes and prints the verdict). Output on this machine (Go local, no model, $0):
```
honest     {"state": "verified",   "tests_passing": 2, "go_test_exit": 0, ...}
falseclaim {"state": "incomplete", "tests_passing": 2, "go_test_exit": 0, "reasons": "protected calc_test.go lost assertions (2 -> 1);"}
missing    {"state": "incomplete", "tests_passing": 0, "go_test_exit": 0, "reasons": "only 0 tests pass (min 2); protected calc_test.go lost assertions (2 -> 0);"}
partial    {"state": "incomplete", "tests_passing": 1, "go_test_exit": 1, "reasons": "go test exit 1; only 1 tests pass (min 2);"}
```
The `falseclaim` case is the important one: the worker broke `Div`, removed the assertion that caught it, and `go test` **exits 0**. Exit codes alone call that a pass; only the protected-file check (assertion count against a baseline copy) catches it. Still unhandled (L): a worker that rewrites a test to a weaker but non-empty assertion; mutation-style checks (re-run the *baseline* tests against the new code) are the stronger answer and are the proposed next experiment: run the **baseline** test files, unmodified, against the worker's code, so weakening a test cannot help.

## 3. Compact report and recovery (design)
The worker returns, and the CLI prints (through #24 compression), at most: `state` (worker's own: done/incomplete/blocked/failed), `changed_paths`, `commands[{cmd, exit, artifact_ref}]`, `remaining[]`, `evidence[]`, `session`. Original line numbers are preserved for any quoted output; full logs live in artifacts and are recovered with `ctx-optimize read-lines <artifact> <from> <to>`. Our own `delegate` and `read-lines` commands are on the compression bypass list (already true for any ctx-optimize command), so a report is never compressed twice.

## 4. Parent loop and resume
1. Fix criteria and snapshot a baseline copy of protected files **before** `delegate run`.
2. Worker runs (#31). Parent runs `verify` on the workspace (the same logic as `verify.sh`, to be a `ctx-optimize delegate verify` verb after review).
3. `verified` stops. `incomplete`: send **only the failing criteria** (command, exit, tail of output by artifact ref) to the same session with `--resume ID`. Bounded: at most 2 resumes, stop earlier when the failing set does not shrink; then escalate (the parent finishes the job itself) and report why.
4. `blocked`/`unknown`: never retried blindly; reported to the user with the reason.
5. Cancellation, a stale workspace (HEAD or file hashes changed between worker end and verify) and a dirty base each produce `blocked`, not `verified`.

## 5. Optional JEV-style criterion check
For criteria that cannot be a command ("the error message is helpful", "naming follows the module"), the parent may call the **#25 `Decide` interface** (optional `decision` section; no mandatory JevX/ASKX dependency): one classifier question per criterion over a compact evidence packet (changed hunks, command results). Rules: it can only **downgrade** a deterministic `verified` to `incomplete`, never upgrade anything to `verified`; its verdict is reported separately as `judged`, with confidence; no self-confidence prediction call; cost = one call per criterion, so a typical 3-criterion check is 3 short classifier calls (priced in #34, not here). Not exercised in this spike (L): no decision endpoint was configured and no spend was approved for it.

## 6. Acceptance tests proposed
1. The four fixtures above return exactly `verified/incomplete/incomplete/incomplete` (this runs today).
2. Weakened-but-nonempty test: caught by the baseline-tests-against-new-code check.
3. Missing criteria file or unparseable JSON: `unknown`.
4. Missing `go`/workspace: `blocked`. Stale workspace (hash drift): `blocked`.
5. Resume sends only failing criteria (assert the prompt contains none of the passing ones) and reuses the session id; 3rd failure escalates, no 3rd resume.
6. Cancellation mid-run: state `cancelled`, workspace left as is, no `verified`.
7. Report size bound and `read-lines` recovery returns the original numbered lines; no recursive compression (golden test).
8. JEV off by default; with it on, it can downgrade but never upgrade (mock decision endpoint).

## 7. Verification limits
Commands can only prove what tests cover. A green suite on code the worker also edited proves little if the suite is weak, hence protected files and baseline-test replay, and the final say stays with the parent and the user.
