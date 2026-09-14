# ADR 35 — `query` answered an agent with nothing, and exit 0

Status: DRAFT — owner review pending 2026-09-14. No product code until agreed.
Found by: the repowise-bench Codex smoke gate (ADR 36), cell
`django_017 / ctx-optimize`. Raw stream preserved in `evidence/`.

## The headline

**In an agent cell, `ctx-optimize query` returned 0 bytes with exit code 0.**
An empty answer with a success code is the worst possible shape: the agent
cannot tell "the tool is broken" from "the tool found nothing", so it stops
trusting the tool and falls back to `rg` + `sed`. That is exactly what happened.
The cell then lost to the bare agent (+13.3% output tokens, 8 calls vs 6).

This is the failure repowise-bench's own README warns about: *"a wrong number in
this field looks exactly like a right one."* A silent zero from us reads, in a
published table, as ctx-optimize being bad at multi-hop questions.

## What was observed

Codex 0.153.4, `gpt-5.6-sol`, `--sandbox read-only`, `CODEX_HOME` owned by the
bench, cwd `~/ctx-bench-arena/bakeoff-trees/lb-ctx-optimize-django-django`,
store `~/ctxoptimize/lb-ctx-optimize-django-django` (48,992 nodes), binary
`ctx-optimize v0.15.1 (170d24b)`.

| item | command | exit | `aggregated_output` |
|---|---|---:|---:|
| item_1 | `ctx-optimize query "SomeClass method5 exception template rendering error propagation execution stack"` | 0 | **0 chars** |
| item_2 | `ctx-optimize card SomeClass.method5` (next call, same cell) | 0 | 207 chars |
| (other cell) | `ctx-optimize query "OFTInteger _bit64 as_int OFTReal semantic mismatch GDAL"` | 0 | 4,796 chars |

1 of 3 in-cell `query` calls was empty. `card` in the same cell, a second later,
worked.

## What it is NOT (checked 2026-09-14)

- **Not a zero-hit answer.** A no-match query prints a hint; that is pinned by
  `internal/query/query_test.go::TestNoMatchesRendersHint`. Empty stdout is not
  a rendering of "nothing found".
- **Not the query itself.** The identical string, same store, same cwd:
  - plain shell → full result;
  - `codex sandbox -- ctx-optimize query "<same>"` with the bench `CODEX_HOME` →
    exit 0, **6,680 bytes**, 0 bytes stderr.
- **Not a missing store / wrong cwd.** `card` resolved the same store in the
  next call.

So it has not been reproduced. Cause unknown.

## Hypotheses, each with the check that kills it

| # | hypothesis | kill check |
|---|---|---|
| H1 | Codex dropped the output (capture race on a ~6.7 KB burst from a fast-exiting process) | wrap the binary: tee stdout byte count to stderr; repeat the cell N=20; empty `aggregated_output` with a non-zero wrapper count ⇒ harness-side |
| H2 | `cmdQuery` returned before writing: an early `return nil` / deferred write path that skips `query.Render` (e.g. a scope branch — `resolveScope` picking module/federated scope under the login shell `zsh -lc`, then `federatedQuery` printing nothing) | unit test: every `cmdQuery` return path with 0 hits AND >0 hits writes ≥1 byte or returns an error; run the query under `zsh -lc` with the cell's env |
| H3 | read-only sandbox write failure swallowed: the lookup index rebuild (ADR 18 territory) or `served()` usage write fails, and a path treats the error as "no result" | run under `codex sandbox` with the lookup index deleted; strace-equivalent (`fs_usage`) for denied writes |
| H4 | a store being read while another process writes it | confirm nothing gathered 10:27–10:28 (harness build ran once at 10:25, key-cached); rerun with store dir `chmod -w` |

## Decision proposed

1. **Invariant (the fix regardless of cause):** a read verb (`query`, `card`,
   `explain`, `affected`, `change-plan`, `path`, `nodes`, `edges`, `search`)
   **never exits 0 with empty stdout.** Either it prints a result, or a
   no-result line naming why (no hits / no store / scope resolved to X with 0
   nodes), or it exits non-zero with a stderr reason. Enforced by a table test
   over every return path, not by review.
2. **Find the cause first** via H1–H4 before touching `cmdQuery`; if H1 wins,
   the invariant still ships (cheap), and the finding goes upstream to Codex
   and into the repowise-bench arm page.
3. **Scoring rule for the bench:** until this is closed, the arm page carries
   the empty call as an open item, and no ctx-optimize repowise-bench number is
   published.

## Adjacent finding — out of scope, recorded so it is not lost

`query "zzqqxx nonexistentterm"` on the django store returns a full page of
fuzzy trigram matches (`GenericRelation._check_generic_foreign_key_existence`,
`QuerySet.none`, …) instead of abstaining. The product claims honest abstention.
Needs its own ADR; it may interact with H2 if a fix makes low-confidence
queries print less.

## Impact

- `internal/app/app.go::cmdQuery` (L1116-L1212) and `federatedQuery`; every
  read-verb command func for the invariant test.
- No schema change, no store format change, no new verb.
- Golden net: `task golden` must stay green; the judged scoreboard must not
  move (the invariant only changes empty-output paths).
