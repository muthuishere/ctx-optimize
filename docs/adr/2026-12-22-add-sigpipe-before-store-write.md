# `add . | head` must still write the store

Status: ACCEPTED 2026-12-22, owner go-ahead 2026-12-22.

`add` prints one line per producer ("code: 408 nodes, …") before it writes the store, and "added N nodes → dir" after
(`internal/app/app.go`). When the reader closes early, the next write to stdout raises SIGPIPE and the process dies.

## Fix

`add`, `up`, `sync` and `init` catch SIGPIPE and discard stdout write errors: the gather finishes and exits with its own
status (0 on success). `signal.Notify`, not `signal.Ignore`, so adapter and remote scripts keep the default disposition;
their forwarded output goes through the same wrapper. Every other verb behaves as before. The wrapper goes on after the
first-run install and skill top-up: they act only on a terminal and can tell that only from the `*os.File` itself.

## Before the fix

Measured on a copy of this repo's `internal/analyze` and `internal/store` (three producer lines):

| pipe | exit of `add` | store files |
|---|---|---|
| `head -1` | 141 | 0 |
| `head -2` | 141 | 0 |
| `head -3` | 141 | 10 |

The number of safe lines depended on the number of producers. (10 is what `find -type f` counted under the store;
the print-then-write order was inferred from this table.)
