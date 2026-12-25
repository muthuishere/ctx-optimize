# ADR 2026-12-22: Per-file incremental re-gather

- **Status:** superseded by `2026-12-25-fast-update.md`, which built the per-file cache with an ordered-merge store commit. `code.ExtractorVersion` shipped from this one (see Upgrades)
- **Date:** 2026-12-22
- **Evidence:** internal one-file-edit timings of 2026-12-22 (below)

## Context

After a one-file edit, `add` on kubernetes (24k files) took **9.0s** against a **11.6s** cold build (**verified**, median of 3 runs, loaded box). Under heavier load the re-add took 19.2s. The 2026-07-24 audit reported the same shape: our warm run does full extraction.

## Proposal

The store already keeps a content-hash manifest. Cache each file's extraction result keyed by hash and grammar/producer version; re-extract only changed, added and deleted files; then rerun the global passes (import resolve, call resolution, boundaries). Profile first: if the global passes dominate, per-file caching will not reach the target and resolution needs its own incremental path, which is a separate ADR.

## Measurement that proves it

- Profile of the 9.0s split by phase, recorded before any code.
- kubernetes one-file edit: **under 2.5s**, best of 3, same machine, load recorded.
- Determinism: after N random edits the incremental store is byte-identical to a cold build of the same tree.

## Kill criteria

- The profile shows extraction is under half of the time.
- Any byte difference from a cold build that cannot be explained and fixed.
- Cache adds more than 30% to store size, or cold build slows more than 10%.

## Profile (2026-12-22, before any code)

**Stopped here: no cache was built.** The kill criterion applies to wall time, which is what the 2.5s target measures.

Method: `add .` on a copy of go-kubernetes (`39683505b6`, the `session.py` corpus and verb), temporary phase timers (removed), M5 Pro 18 cores, **load average 25 to 55**, so wall numbers are about 2.5x the 9.0s benchmark run. Median of 3 warm runs, each after appending one function to `pkg/kubelet/kubelet.go`. Comment-only edits gave the same split (24.0s, parse 6.5s).

| phase | wall s | CPU s |
|---|---|---|
| parse + collect (the only part a per-file cache removes) | 6.82 | 26.71 |
| commit: read 0.58, apply 3.07, order 0.97, write 2.78 | 7.40 | 7.15 |
| import resolve | 2.46 | 0.99 |
| docs lane | 1.82 | 1.09 |
| index rebuild | 1.54 | 1.48 |
| tree signature + pre-lanes | 1.53 | 0.35 |
| manifests | 0.80 | 0.42 |
| walk, call resolve, boundaries, rest of the named phases | 1.93 | 1.33 |
| **whole process** | **25.5** | **41.8** |

Extraction is **64% of CPU but 27% of wall**. It is the one phase that already runs on all cores.

Estimates for the 9.0s run, scaling the shares above (not measured; a cache hit also costs read and decode, so the first row is optimistic):

| step | estimated wall |
|---|---|
| extraction cache alone | about 6.6s |
| + commit twice as fast (one apply pass, parallel encode) | about 5.3s |
| + commit free | about 4.0s |
| + imports, docs and index free | about 1.9s |

So 2.5s needs the cache **and** an incremental commit, import resolve, docs lane and index. That is more than this ADR, and likely more than 300 lines.

## Decision (2026-12-22): small changes only

- **(a) Not adopted: 9.87 vs 9.82 s** (kubernetes one-file edit, main against a branch that carried it with the other 2026-12-22 changes, 5 alternating pairs, median pair difference -0.05 s; the bar was 1 s). The code is not in the tree: parallel NDJSON encode plus a single per-producer ownership index in `store.ReplaceAll`. Graph and index files are byte-identical to the old code's.
- **(b) Per-file extraction cache: deferred, owner prefers small changes.**
- **(c) Incremental commit, import resolve, docs lane and index: deferred, owner prefers small changes.**

Measured: kubernetes one-function edit, old and new binary alternating on the same tree, **load 20 to 47** (heavier than the 9.0s run).

| | result |
|---|---|
| wall, old minus new, 16 pairs | median 3.4s of about 29s (range -9.4 to +15.4; 14 of 16 faster) |
| peak RSS, new against old, 16 pairs | median +3.6% (range -19% to +20%) |
| CPU, old minus new, 16 pairs | median 1.15s |
| peak RSS, store phase dominating (`GOMAXPROCS=2`, 4 pairs) | median -4.8% (range -7.3% to +5.5%) |
| cold build, one run each | CPU 53.4s old, 51.9s new |
| graph files after every edit, and a cold build | identical |

Limits: scaled to the 9.0s run the saving is about 1.0s, which is **not measured** and only just meets the 1s bar. The RSS spread on this box is far wider than the 5% limit, so and 7 of the 16 default-setting pairs are above +5%. The `GOMAXPROCS=2` run is the cleaner memory reading. The added ownership index is an estimated few tens of MB. Raw numbers: `benchmarks/results/replaceall-2026-12-22.md`.

## Upgrades

`code.ExtractorVersion` is hashed into the tree signature. Bump it whenever an extractor's output changes for an unchanged file; the next gather then re-reads the tree once.
