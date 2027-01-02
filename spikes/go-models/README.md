# Spike B: models, exhaustive checks and generated inputs in plain Go

Experiment branch, never merged. All of this is **bounded checking** (every
state within the bound) or **sampling**. Nothing here proves a program correct.

## A model in 10 lines

    m := modelcheck.Model[state, action]{
        Init:    []state{{}},                                   // where it can start
        Actions: func(state) []action { return all },           // what can be tried
        Step:    func(s state, a action) (state, bool) { ... }, // false: not possible
        Check:   func(before state, a action, after state) string { return "" },
    }
    r := modelcheck.Explore(m, modelcheck.Bound{Depth: 6})       // the model alone
    r = modelcheck.Conform(m, modelcheck.Bound{Depth: 6}, sut)   // the real thing too
    // sut has Reset(state), Apply(action), Observe() (state, error)
    // r.Failure is the shortest failing path; r.Cut says the bound stopped it

States and actions must be comparable values. `internal/modelcheck` imports only
the standard library; `example_test.go` is a two-worker lock, and
`process_test.go` drives a separate process over stdin and stdout.

## Run

    go test ./internal/modelcheck ./internal/teamserver -run 'Conform|Example' -v
    go test ./internal/storecap -run 'Model|Conform' -v       # Model 1, disk cleanup
    go test ./internal/flowmodel -v                           # whole flow, built binary
    CTX_OPTIMIZE_TEST_FLOW_DEPTH=4 go test ./internal/flowmodel -timeout 60m -v
    go test ./internal/query -run '^$' -fuzz FuzzWordIndex    # word index = full scan
    go test ./internal/updatefuzz -v                          # update = fresh build
    CTX_OPTIMIZE_TEST_KNOWN_BUGS=1 go test ./internal/storecap ./internal/store -run KnownBug
    spikes/go-models/mutants/run.sh                           # planted bugs
    (cd spikes/go-models/blood && blood test)                 # Model 1 in Blood

## What is modelled, and the bound

| Model | Bound | What is real |
|---|---|---|
| Disk cleanup | every state of six things that may be deleted, three limits, one write or one second cleaner between plan and delete | `MakePlan`, `Apply` on temp folders |
| Sign-ins | every path of up to 6 steps | the HTTP handlers, `testing/synctest` clock |
| Whole flow | up to 2 steps (env var: deeper) from three starts; the whole model is 126 states | the built binary, git, worktrees |

Sign-ins were picked over two-process store writes because every step is a whole
handler call and time is the only hidden input. The store's risky steps sit
inside one call, and nothing in Go lets a test stop between two file renames.

Left out of the cleanup model: trimming the live log, the folders outside the
store root other than temp, hard links, the lock. Symlinks are checked only
where the system lets a test create one (the test says so when it does not).

## Findings (product code not fixed; tests kept, off by default)

1. **Hard-linked stores make the cleanup delete one store too many** (not on
   Windows). Deterministic. Found by reading; the model has no third store and
   did not see it.
2. **Two writers can tear the graph** through `ReplaceAll`, the path a gather
   takes: nodes of one beside edges of the other, against what
   `concurrent_write_test.go` states. Nothing locks a gather. Sampled.
3. **A stale cleanup lock can be taken twice** (`storecap.Lock`: stat, remove,
   create). Sampled; no lost data was shown, two cleaners are tolerated.
4. **A rotated log part written after the plan is still deleted**, which differs
   from "touched in the last ten minutes". Found by Model 1. Small, and the code
   may intend it: parts are rarely written again.

Generated inputs found no difference in the word index or in updating.

## Planted bugs

`mutants/` holds one patch per bug; `run.sh` checks the unchanged code passes,
plants the bug, expects the named failure and takes it out. Two notes:

- A first "bug" in the word order was no bug: words with equal counts weigh the
  same. It was replaced.
- Removing the symlink guard has no effect on Windows: a link is 0 bytes there,
  and the plan skips what frees nothing. It is skipped there.
- The three seed inputs missed two word-index bugs. The fuzzer found both and
  shrank them to a three-byte graph and a short question; those are now seeds.

## Limits of plain Go here

- The fuzzer shrinks bytes, not values. It works when bytes are decoded so that
  shorter means simpler; the decoder is yours to write.
- Fuzzing instruments everything, the wasm compiler included, so the update
  fuzzer tries very few inputs. `TestUpdateEqualsFreshSampled` covers volume.
- Thousands of 90-day waits in one `synctest` bubble crashed the runtime, which
  fits its 64-bit nanosecond clock overflowing. Use one bubble per replay.
- `Conform` replays from the start for every step. Fine for thousands of steps in
  memory, slow when a step is a process.
- No replay tokens, symmetry folding, liveness, linearizability, crash sweeps or
  linear types. Per Blood's docs (not run here), `verify` has the first four,
  `std.sim` crash sweeps and the language linear types.
- `internal/app`, `internal/bench` and `internal/e2e/host` tests do not compile
  for Windows (older than this spike), so the update checks have their own package.

## Other tools (pages read 2027-01-02)

- [rapid](https://github.com/flyingmutant/rapid): structured generators, state-machine
  tests, shrinking of values. Maintained (v1.3.0, 2026-04-30). Not needed yet.
- [Gobra](https://github.com/viperproject/gobra): static proof of annotated Go; calls
  itself a prototype. Maintained. No.
- [FizzBee](https://github.com/fizzbee-io/fizzbee): separate spec language with
  [model-based testing](https://fizzbee.io/testing/tutorials/quick-start/). Maintained. No.
- [TLA+ trace validation](https://github.com/etcd-io/raft/tree/main/tla): checks logged
  traces against a spec. Needs spec and trace points. No.
- [porcupine](https://github.com/anishathalye/porcupine): linearizability of recorded
  histories. Maintained (v1.3.1, 2026-09-21). Only if we add real concurrent writers.
