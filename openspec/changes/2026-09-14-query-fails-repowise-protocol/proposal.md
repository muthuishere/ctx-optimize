# ADR 35 — what repowise-bench's protocol exposed as wrong in `query`

Status: DRAFT — owner review pending 2026-09-14. No product code until agreed.
Owner direction: change nothing on repowise-bench, no MCP; fix ctx-optimize
until it is first on their protocol (ADR 36).
Found by: the repowise-bench Codex smoke gate, then a deterministic sweep of all
48 of their django SWE-QA questions. Raw evidence in `evidence/`.

## The headline

On their 48 django questions, asked verbatim, `query` puts **a gold-answer file
anywhere in its output on 39/48**, ranks one **first on 14/48**, and covers
**0.452** of gold files on average — while serving a median 7 files / 6.7 KB.
On the one multi-hop question in the gate, the answer's own symbol ranked #5
behind substring noise, the agent stopped trusting the tool, fell back to
`rg`, and lost to a bare agent (+13.3% output tokens). On the identifier-heavy
question it won (−30.5%). The gap between those two cells is the whole job.

## E1 — `query` returned 0 bytes with exit 0 (gate cell, ~10:27)

Also once in a 10-run Codex repro (~10:45). Checked:

| check | result |
|---|---|
| zero-hit rendering | prints a hint (`TestNoMatchesRendersHint`) — not it |
| same query, `codex sandbox`, bench `CODEX_HOME` | 6,680 B, exit 0 |
| same query, all 48 questions, pinned binary copy | 0 empty, 0 non-zero |
| Codex, wrapper by absolute path, 240 s idle gaps | 8/8 fine, ~0.10 s each |
| binary rewritten in place during 150 queries | exit 137 / 126 — never exit 0 |
| Codex reporting of a SIGKILLed command | exit 137, correctly |

**Leading cause (not proven): the binary under test was moving.** Both empties
went through `~/.local/bin/ctx-optimize` → the main checkout's `bin/`, which a
concurrent session rebuilt during the window (commits `213cc78` 10:22,
`c0e68c5` 10:52; `bin/ctx-optimize` mtime 10:51:08). A swapped-in build of a
different commit would run, print nothing on some path, and exit 0 — which no
check above can produce with a stable binary. The cross-session question about
which build was in `bin/` at 10:27 / 10:45 expired unapproved. The main
checkout's reflog shows no checkout in the window, only the two commits, so any
build then was of uncommitted work in progress (the `affected` index change) and
cannot be reconstructed. **Unconfirmable; closed as "not reproduced on a stable
binary".** The invariant and the pinned-binary rule below carry the fix.

Regardless of cause, two rules:
- **Invariant:** no read verb (`query`, `card`, `explain`, `affected`,
  `change-plan`, `path`, `nodes`, `edges`, `search`) exits 0 with empty stdout —
  a result, a named no-result line, or non-zero + stderr. Table test over every
  return path.
- **Measurement:** benchmark cells pin a copied binary (sha256 + `version`
  stamped per cell), never the dev symlink. Same rule repowise-bench applies to
  repowise (`PIN THE BINARY FOR THE WHOLE CELL`).

## E2 — ranking on natural-language questions (the loss)

Five patterns, each seen in the 9 complete misses and the lost gate cell:

| # | pattern | example (question → what ranked instead) |
|---|---|---|
| P1 | **question names an identifier the graph has no node for, and query never falls back to a literal sweep** | 005 `inhibit_post_migrate` (a kwarg) → `InconsistentMigrationHistory`; 007 `IncompleteCategoryFormWithFields` (class inside a test method) → locale files |
| P2 | **short-fragment prefix/trigram pollution** | 007 "Fields" → `django/conf/locale/fi/formats.py`; 017 "exception/execution" → `ErrorList.__reduce_ex__`, `supports_explaining_query_execution` |
| P3 | **`port` nodes compete with code on prose questions** | 007/032 `${"DJANGO_SUPERUSER_" + …}` config.env port; 017 `aaaa….ex` network port |
| P4 | **same-named definitions flood the budget** | 025 `convert_uuidfield_value` ×3 backends + `convert_timefield_value` ×2 → gold `fields/__init__.py` pushed off |
| P5 | **a question about a test never reaches the code under test** | 030 five `ServerSideCursorsPostgres.*` test methods → gold `postgresql/base.py` absent |
| — | **conjunction not rewarded** | 017 `SomeClass.method5` matches BOTH named identifiers, ranked #5 |

Proposed direction, each change measured alone against the sweep:
1. **Exact identifier conjunction first:** tokens shaped like code identifiers
   (snake_case, CamelCase, dotted) that match node labels exactly outrank every
   prefix/trigram hit; a node matching two of them ranks first.
2. **Literal fallback for unmatched identifiers:** an identifier-shaped token
   with no node → `search`-tier sweep (same file set, already shipped), hits
   rendered as file:line and ranked by the enclosing declaration.
3. **Trigram/prefix tiers gated:** off when exact identifier hits exist; minimum
   fragment length so `ex`/`fi` cannot match.
4. **`port` nodes excluded from `query` by default** unless the question names a
   host, env var, route or binary (they stay one `boundaries` call away).
5. **Collapse same-name definitions** into one row with a location list.
6. **Test → subject hop:** a hit inside a test file pulls its imported/called
   non-test targets into the served set.

## E3 — no abstention on nonsense (adjacent, out of scope)

`query "zzqqxx nonexistentterm"` returns a full page of fuzzy matches instead of
abstaining. Fixed as a side effect of (3); the invariant in E1 then requires a
named no-result line.

## How it is measured (no LLM, no spend, repeatable)

`qdiag`: all 48 questions verbatim → `query` on the django store at their pinned
commit `3b161e60964a`; gold = files named in their gold answer that exist in the
tree. Metrics: any-gold-in-output, gold-ranked-first, mean file coverage, files
served, bytes, empty/non-zero count. **Baseline (v0.15.1-3-g15b0d7d):
39/48 · 14/48 · 0.452 · median 7 files · 6.7 KB · 0 empty.**
**Re-baselined on main `c0e68c5`** (fixes `readLineAround` returning a whole
small index body as one line): per-question rows **identical** — the django
store has no lookup index, so that fix does not touch this path. Any movement
after fix 1 is fix 1's (`evidence/qdiag-c0e68c5.json`). Gold-from-answer is
a proxy (answers cite files loosely); it steers ranking work, it is never
published. The published number stays the Codex protocol run (ADR 36).

Guards: `task golden` (judged scoreboards may only move up), perf ceilings, and
the kernel/Newtonsoft corpus tier — query changes touch every corpus.

## Impact

- `internal/query` (tiers, gating, collapse), `internal/app/app.go::cmdQuery` /
  `federatedQuery` (invariant, fallback, port filter), `analyze` for the test →
  subject hop. No store format change, no new verb, no MCP.
