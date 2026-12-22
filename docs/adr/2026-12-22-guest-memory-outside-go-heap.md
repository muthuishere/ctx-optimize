# ADR: parser memory outside the Go heap, and a ceiling on the worker pool

- **Status:** Proposed, built for review. The owner approved starting the work (2026-12-22), not yet this design.
- **Data:** `benchmarks/results/memory-2026-12-22.md`; runner `benchmarks/memory/measure.py`.

## Problem

`add` peaked at 2.2 to 2.5 GB on repos of 92 to 933 source files and 3.7 to 4.6 GB on kubernetes.

## Cause

Each parse worker owns a wazero instance, and there were GOMAXPROCS-1 of them (17 here).
wazero's default linear memory is `make([]byte, 64 MB)` per instance: about 1.1 GB of live Go
heap (measured: 4 instances add 256 MB). That the GC then targets about double, and that
`memory.grow` copies add to the peak, is inferred from the A/B and wazero's source; no heap profile
or per-component breakdown was taken. The guest touches only part of each 64 MB.

## Options

| option | effect | verdict |
|---|---|---|
| **A. Guest memory from mmap** (reserve the max, commit on demand) through wazero's `experimental.MemoryAllocator` | kubernetes 3.7 to 1.7 GB; small repos 2.3 GB to 0.6-0.7 GB; CPU down; graph identical | **built** |
| **B. Cap the pool** | with A, about 27 MB per worker; 933-file repo 731 MB at 17, 578 at 12, 518 at 10, 453 at 8 | **built, cap 10** |
| C. Size the pool from file count/bytes | a 933-file repo would still get the full pool; more code | rejected |
| D. Lower GOGC / set GOMEMLIMIT | trades CPU for memory and leaves the 64 MB slices | not needed |
| E. Rebuild the wasm (less initial memory, per-grammar split, lazy grammars) | would attack the per-worker 27 MB; changes the committed artifact and the grammar lock | rejected: targets met without it |
| F. Recycle instances / stream results | no target needs it | not built |

The compiled module is already shared by all workers of a call (one `Engine`), and across processes
by the disk compilation cache; neither was changed.

Cap choice, on memory: cold compile at 12 was 598 of 600 MB on the 933-file repo (one run), so 10
(cold at 10: 566 MB, worst of 3).
Wall does **not** separate 8, 10 and 12 here: median differences against 17 workers (up to +18%,
+17% for cap 10 on the 933-file repo) are inside the noise of a box at load 35-40. Against the old
build cap 10 was level or faster in the best-of-N A/B. Idle-machine wall against 17 is unmeasured.
On kubernetes RSS is flat from 4 to 17 workers (1.7-2.0 GB): the cap buys nothing there.

## Consequences

- About 90 lines of product code, no new dependency, no new switch.
- The cap is process-wide (`workerbudget.go`), so multi-module gathers are bounded too.
- Machines with 11 or fewer cores keep their pool size.
- **Only darwin and linux** get the allocator. Windows gets the cap only: `linmem_other.go` leaves wazero's default memory (not measured there).
- Each instance reserves 1 GB of *address space* (not memory). If the reservation is refused
  (`ulimit -v`, strict limits) that instance falls back to the Go heap. A limit that admits the
  reservations but leaves too little for the Go heap could now fail where it did not; not observed.
- Guest memory is unmapped when its module closes. A slice of guest memory kept past
  `Instance.Close` would now fault instead of silently staying alive; `Parse` and `Symbols` copy.

## Kill criteria

Remove A (keep B) if any corpus produces a different store, if a wazero upgrade changes the
allocator contract (it is `experimental`), or if a crash is traced to the mapping. Revisit the cap
if a repo shows more than 10% wall regression against 17 workers on an idle machine.

## Not covered

- `query` on kubernetes peaks at about 1.5 GB and 5 CPU seconds (unchanged, it loads the graph).
  `card`, `affected` and the hook commands stay near 16 MB. Separate piece of work.
