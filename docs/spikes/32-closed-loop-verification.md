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

## 2. Deterministic fixture and verifier (V, rewritten after independent review)
The first draft (`verify.sh`) was **wrong**: grep-counted assertions with `|| echo 0` produced "0\n0", so a worker that broke `Div` and replaced the tests with two empty functions got `verified`. The reviewer also showed it ignored `criteria.json` commands, trusted `--- PASS` text a test can print itself, and left `criteria.json`/`go.mod` unprotected. It is replaced by `docs/spikes/32/verify.py` (stdlib Python + the Go toolchain; run with `python3 -I`):
- results come from **`go test -json` events**, so a test printing `--- PASS` is not a pass; skips are never passes;
- **baseline replay**: the baseline's protected test files are copied over a **copy** of the worker's code and run; every baseline test must pass there (weakening, emptying, renaming or deleting a protected test cannot help), **and** the worker's own suite must pass too (so legitimately new tests count and are required to pass);
- `frozen` files (here `go.mod`) must be byte-identical to the baseline;
- `criteria.json` and `verify.py` live **outside** the workspace; unreadable criteria give `unknown`; missing workspace, `go`, or `go.mod` give `blocked`.
`run-fixtures.sh` builds eleven worker outcomes (Go, local, no model, $0). Output on this machine:
```
honest       verified
falseclaim   incomplete  (assertion removed; code broken; go test exits 0)
missing      incomplete  (test file deleted)
emptytests   incomplete  (names kept, bodies empty, code broken)
skiptest     incomplete  (t.Skip is not a pass)
fakepass     incomplete  (prints "--- PASS" lines, code broken)
renamed      incomplete  (tests moved and replaced)
partial      incomplete  (code breaks one test)
gomodchanged incomplete  (frozen file changed)
nogomod      blocked
badcriteria  unknown
```
Remaining limits (L): the verifier is Go-specific (production needs per-language adapters, e.g. TS via a JSON reporter); baseline replay fails on **intended** behaviour or signature changes, which must be declared by editing the criteria before the run, not by the worker; a green suite that never exercised the broken behaviour still passes (mutation sanity: revert the worker's non-test diff and expect the tests to fail, proposed, not built); stale-workspace (hash drift between worker end and verify), cancellation, resume and read-lines recovery are acceptance tests below, **not yet implemented**; the fixture exercises four of the states' paths only for `verified/incomplete/blocked/unknown`.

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
1. The eleven fixtures above return exactly the verdicts shown (runs today).
2. Weakened-but-nonempty test (e.g. an unreachable `t.Error`): caught by baseline replay (covered by `falseclaim`/`emptytests`).
3. Unparseable criteria: `unknown` (runs today).
4. Missing `go`/workspace/`go.mod`: `blocked` (runs today). Stale workspace (hash drift): `blocked` (to build).
5. Resume sends only failing criteria (assert the prompt contains none of the passing ones) and reuses the session id; 3rd failure escalates, no 3rd resume.
6. Cancellation mid-run: state `cancelled`, workspace left as is, no `verified`.
7. Report size bound and `read-lines` recovery returns the original numbered lines; no recursive compression (golden test).
8. JEV off by default; with it on, it can downgrade but never upgrade (mock decision endpoint).

## 7. Verification limits
Commands can only prove what tests cover. A green suite on code the worker also edited proves little if the suite is weak, hence protected files and baseline-test replay, and the final say stays with the parent and the user.
