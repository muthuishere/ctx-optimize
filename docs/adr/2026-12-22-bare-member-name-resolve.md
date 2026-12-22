# ADR 2026-12-22: Resolve a bare member name to its `Type.member` node

- **Status:** accepted 2026-12-22 (internal)
- **Date:** 2026-12-22
- **Evidence:** `benchmarks/results/graph-names-2026-12-22.md`

## Context

Methods are labelled `Type.method`. `ResolveVia` (`internal/analyze/analyze.go`) tries exact id, exact label, then strips a qualifier from the **input** (`last-segment`). It never matches a bare input against the last segment of a **node** label, so a bare method name falls to fuzzy token overlap and ties.

Measured (**verified**, session probes): `affected` refused `HandlePodAdditions`, `bindingCycle`, `addRoute` and `JsonConvert.DeserializeObject`; relate scored 0/3 cold on ts-hono and kubernetes. With the qualified label (`Hono.addRoute`) our answer is correct. The competing candidates were test functions and routes that merely contain the word.

(`assume` and `compose` refusals have other causes; `compose` is the arrow-function ADR.)

## Proposal

Add a `member-name` tier between `last-segment` and `fuzzy`: nodes whose label's last segment equals the input (case-insensitive), ranked by `labelRank`, definitions before mentions, non-test before test. One winner resolves and the verb prints `via member-name`. Two or more non-test definitions stay ambiguous, listing only those.

A `pkg.Type.method` input whose full form misses keeps today's behaviour, then matches by `Type.method` suffix.

## Rule, settled before code (from a dry run on the judged and session inputs)

Order: exact-id, exact-label, **qualified-suffix**, last-segment, **member-name**, then not-found or fuzzy.

- Input is normalized first: trailing `()` dropped, `::` and `#` read as `.`.
- `qualified-suffix` (input has a dot): definitions whose label ends in `.input`; with three or more segments, also the last two. It runs before `last-segment`, or an unrelated bare `m` wins over `A.m`.
- `member-name` (input has no dot): definitions whose label ends in `.input`.
- In both, definitions are code declarations (not files), non-test ones first, and "one winner" counts distinct (label, file): overloads are one, the same `Type.method` in two files is two. `assume` (`Scheduler.assume`, `assumeCache.Assume`) stays ambiguous.
- **Not found.** An input with no whitespace looks like an identifier. If no tier above matched it, it is never answered by token overlap: the verb returns "no node matching" and **exit code 1**, with up to five code symbols whose name is truly similar (trigram dice at least 0.5 against the last segment or one of its words), or just "not found". `--fuzzy` takes the first of them, labelled `fuzzy`. Phrases with spaces resolve as before.
- `card`, `affected`, `explain`, `change-plan` and `path` share the resolver; `card`, `affected`, `explain` and `change-plan` print `[resolved via …]` for any non-exact tier.
- Changed on purpose: `TestResolveViaAmbiguityAndHonesty` and `TestCardAmbiguityRefusalAndFuzzyOptIn` expected a lone fuzzy winner for the identifier `PayInvoice`; it is now not-found with that candidate. The golden grounding probes are unchanged.

## Measurement that proves it

- Four internal session scripts (not committed): relate on ts-hono and kubernetes from 0/3 cold to at least 2/3 each (`compose` excluded until the arrow ADR).
- A new golden probe per language: bare method name resolves to the one definition; a name with two real definitions still refuses.
- `task golden` scores equal or higher.

## Result 2026-12-22: within every kill criterion

- Judged: newtonsoft 13.0 to **13.5** (N13 now resolves), linux-block 16.5 unchanged. Golden grounding probes pass unchanged. Corpus tier still fails only on its wall-clock gather ceiling, as it does on the untouched tree.
- Sessions, relate cold: kubernetes 0/3 to 2/3; ts-hono 0/3 to **1/3, below the 2/3 target**. The two misses are not resolution: `compose` has no node (the const-bound ADR) and `SmartRouter` to `preset/quick.ts` goes through `new`, which is not a call edge. go-gin and py-flask unchanged at 3/3, now via `member-name` instead of fuzzy.
- linux-block CPU, best of 5x10 runs, old and new interleaved: `card` and `affected` within -2.3 to +2.2 ms.
- No probe resolved a name with two real definitions.

## Kill criteria

- Any probe where the new tier silently returns a wrong symbol (a name with two real definitions resolving to one).
- Any golden or judged score drops, or `card`/`affected` gets measurably slower (> 10 ms on linux-block).
