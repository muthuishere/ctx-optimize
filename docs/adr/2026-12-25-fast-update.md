# ADR 2026-12-25: Fast update and lookup on big repos

- **Status:** accepted and built (owner, 2026-12-25: "try fixing it … put this in our benchmark now and release it"; lookup added the same day)
- **Date:** 2026-12-25
- **Supersedes:** the two deferrals, (b) and (c), in `2026-12-22-per-file-incremental.md`. Its kill criteria are kept.
- **Spec:** `openspec/changes/2026-12-25-fast-update/`

## Context

On Kubernetes (24k files, 334k nodes, 646k edges) one edited function cost 8.0 s to update (serial runs, git's file index warm), and a `query` 0.34 s. An agent pays the first after every edit and the second on every question.

Profile of the 8.0 s before any code: save the graph 3.6, parse 2.5, build the lookup index 0.9, docs and manifests 1.2 (one after the other), the rest of the code lane 1.0, tree signature 0.3. No single part was half of it, which is why the 2026-12-22 attempts at one part each did not pay.

## Decision

Same graph, same answers, same files; only the way there changes.

1. **Save by ordered merge** (`internal/store/replaceall_merge.go`). The file on disk is already in key order and one key's outcome depends on that key alone, so the key space is cut into shards that merge and encode at once. The map version stays: it defines the answer, and it takes over for a graph file out of order, a NUL byte in a key, or a batch the shrink guard refuses.
2. **Per-file extraction cache** (`internal/extract/code/filecache.go`), `graph/index/extract.cache`. An entry is used only if the file's content hash, its path, and a signature of the binary, grammar packs, route packs, boundary rules and services all match. Resolution across files always runs over everything. `--force` reads nothing from it.
3. **A worktree on another branch reads a sibling checkout's cache.** Entries match by content, so the branch does not matter. Before, only an identical tree could reuse anything.
4. **Producers that only read the tree run at the same time**, with one answer from git about ignored files. Output order is unchanged.
5. **A word index** (`internal/termindex`, `graph/index/words.idx`). It holds which nodes carry which word, and which nodes answer to a name. `query` scores only nodes that share a word with the question; `card`, `affected` and `change-plan` resolve member names (`syncPod`) without loading the graph. In a multi-module repo the same code reads every module's index under its module path.
6. The index files are built in parallel, and an unchanged gather rebuilds an index an older binary left.

Everything new lives in `graph/index/`: machine-local, outside the manifest (the sample push scripts still copied it; fixed by ADR 2026-12-26-query-server), inside the store size cap, rebuilt on demand.

**Still a full load:** a name that exists nowhere (its near names are ranked over the whole graph), a phrase given to `card`/`affected`, `--fuzzy` when the name is unclear, filtered queries (`--kind`, `--where`), non-ASCII names.

## Proof

- **Same graph.** Kubernetes after a series of edits, additions and deletions: the updated store, a cold build by the new binary and a cold build by 0.24.0 have byte-identical `nodes.ndjson` and `edges.ndjson`. Also Linux v6.9 cold (2.1 GB of graph), and a worktree on another commit.
- **Other languages.** The same three-way comparison after random edits, copies and deletions on gson, Spring (with the Kotlin pack), Hono, TypeScript, Newtonsoft.Json, EF Core, Django and Postgres: identical. 1,425 lookups against 0.24.0: one differed, a line order in `change-plan` that also varies from run to run in 0.24.0 when lookups run in parallel.
- **Several processes.** Postgres: 2,105 lookups from six threads while updates ran, four rounds with two updates at once: every answer was the one from before or after the edit. 40 updates killed at random points: the graph files were always the whole old or whole new ones, and the next update was right. A worktree reading a sibling's cache while it was rewritten: identical to a cold build, 4 of 4.
- **Same answers.** 0.24.0 against the new binary, 138 commands each on the Kubernetes single store and the 32-module store: no difference. 8 on Linux: none.
- **Tests:** random graphs, merge against maps (300 seeds, byte for byte); word index against the scan (150 seeds, one store and several); every lookup verb with the index and with it deleted, from a root, from inside a module and in a plain repo; cached extraction against cold; damaged cache entries; every field of a cached record by reflection.
- **Gate:** `task ci`; golden suite with the pinned Linux and Newtonsoft clones (floors held).

## Numbers

MacBook, 18 cores, machine in use (load 7 to 14 unless stated). Old is 0.24.0, on the same tree.

| | old | new |
|---|---|---|
| Kubernetes, update after one edit | 8.0 s | 2.4 s |
| CPU for it | 25 s | 7.6 s |
| Kubernetes in 32 modules, edit in one module | 1.3 to 1.5 s | 1.0 s |
| Kubernetes in 32 modules, edit in the root part | 3.9 s | 1.5 s |
| Kubernetes, first build | 9.3 s | 4.4 s |
| Kubernetes, new worktree on another commit | 9.3 s | 2.4 s |
| Linux v6.9, update after one edit | 88 to 92 s | 24 to 28 s |
| Linux v6.9, first build (one run each, old first) | 122 s | 51 s |
| Linux v6.9, a five-word `query` | 2.3 s | 0.09 s |

The comparison with SpannerCG is on the benchmarks page.

## Open

- A first build in modules is slower than as one store (12.6 s against 4.4 s on Kubernetes), as in 0.24.0. Not profiled.
- `change-plan` can print its "more impacts" line in a different place when many run at once. Older than this change.

## Costs

- The store grows: Kubernetes 378 MB to 444 MB (+17%), Linux +670 MB on about 2.7 GB (+25%). Under the 30% limit.
- Peak memory of a Kubernetes update is unchanged within noise (2.4 to 2.9 GB against 2.6). On Linux it was 14 to 15 GB against 12 to 15.
- A reinstalled or rebuilt binary parses everything once.
- An update is still not proportional to the edit: it reads and writes the whole graph.
