# change-plan and affected say what they could not attribute

Status: ACCEPTED 2026-12-22. Owner approval, as relayed by the coordinator: bug fix under the 2026-12-22 go-ahead.

## Problem

A name defined more than once leaves its call sites AMBIGUOUS. `card` says so. `change-plan` dropped that count and
printed "tests to run: none reachable in the graph" although tests call the name; `affected` said nothing.

## Decision

When card would print "unattributed callers", `change-plan` and `affected` print the same block (one function,
`analyze.UnattributedNotice`), then "tests to run: INCOMPLETE" with the test files among those call sites as
**possible** tests. `--json` carries `unattributed` {`ambiguous_callers`, `unresolved_receiver_callers`,
`tests_incomplete`, `possible_tests`}; `affected --ndjson` prints the text on stderr. Under `--include-ambiguous`,
change-plan marks test rows that arrived on an ambiguous edge. No resolver change. A symbol with no unattributed site
prints what it printed before.

## Not covered

- Only the target's own call sites are reported, not those of callers further up the walk.
- A possible test file may call the other definition: that is why it is never listed as certain.
- A file reached on a fact is listed only under "tests to run", even if another site in it is unattributed.
- A symbol marked `callers_incomplete` (bound TS/JS function) with no test reached says "INCOMPLETE" and the confirm
  grep, never "none reachable".
- The file of a call site is read from its id (`path::name`).
- Under `--include-ambiguous`, rows reached *through* a maybe (a test's file node) are still not marked.
