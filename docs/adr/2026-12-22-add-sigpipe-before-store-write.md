# Note: `add . | head` can exit before the store is written

Status: recorded 2026-12-22, NOT fixed.

`add` prints one line per producer ("code: 408 nodes, …") before it writes the store, and "added N nodes → dir" after
(`internal/app/app.go`). When the reader closes early, the next write to stdout raises SIGPIPE and the process dies.

Measured on a copy of this repo's `internal/analyze` and `internal/store` (three producer lines):

| pipe | exit of `add` | store files |
|---|---|---|
| `head -1` | 141 | 0 |
| `head -2` | 141 | 0 |
| `head -3` | 141 | 10 |

So how many lines are safe depends on the number of producers, and an agent that trims output can silently end with no
store. Possible fix, not decided: hold progress lines until the store is written, or ignore SIGPIPE during the gather.
