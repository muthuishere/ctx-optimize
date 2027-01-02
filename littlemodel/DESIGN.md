# littlemodel: design

The name is a working title. Small models that check real code, in plain Go tests.

## What it is for
You write the rules of a feature a second time, as a tiny state machine. The
library walks it and drives the real thing through the same steps: a function,
goroutines, a program on stdin/stdout, or an HTTP service. Whole flows, not one
function. This is checking within a bound, or sampling. It proves no program correct.

## API
- `Model[S, A]`: `Init`, `Actions`, `Step`, and optional `Check`, `Reached`, `CanReach`, `Key`, `Same`.
- `Sut[S, A]`: `Reset`, `Apply`, `Observe`. Ready made: `Func`, `Program` (JSON lines), `HTTP`.
- `Explore`, `Conform`, `Sample`, `Replay` return a `Result`.
- `Check` and `Breaks` are the test helpers.

A result says one of: every state within the bound visited, cut by the bound,
sampled, failed. Exhaustive walks are breadth first, so a failing path is a
shortest one. Order depends only on `Init` and `Actions`: no maps, no clock, no
goroutines in the walk. Sampling uses its own generator, so a seed means the
same walks on every system.

## Choices
- A model that does nothing fails: no step taken, or a `Reached` name never seen.
- `Breaks` accepts only a broken rule or a difference. A wrong version that
  cannot start proves nothing, so that is an error.
- `CanReach` is the only "something good happens" check: from every visited
  state a goal can still be reached. It finds traps and dead ends. Only
  exhaustive walks check it; behind a bound it assumes the best.
- Conform replays from the start for every step. Simple, and no snapshots of
  real systems are needed. Slow when a step is a process: keep the bound small.
- Go 1.22: range over numbers and per-loop variables. Standard library only.

## Size
The aim was about 600 lines without tests; it came out around half as large
again. The two adapters are the biggest part, and the optional checks (`Key`,
`Same`, `CanReach`) add a little. Dropping them would not reach the aim.

## Left out
- Liveness with fairness ("eventually, if the scheduler is fair"): needs a
  notion of fairness and cycle analysis. `CanReach` covers the useful part.
- Checking recorded concurrent calls (linearizability): needs a recorder and an
  exponential search. [porcupine](https://github.com/anishathalye/porcupine) does it.
- Controlling goroutine order: use `testing/synctest`, or make each step one call.
- Value generators, plugins, config files, a command line tool.
