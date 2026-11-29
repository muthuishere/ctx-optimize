# Spike #38 — worktree-aware graph (2026-11-28)

Setup: local clone of ctx-optimize (1,245 files), worktrees wt-a = HEAD~30 (168 files differ), wt-b = HEAD, wt-c = HEAD; CTX_OPTIMIZE_STORE=temp; binary = dev build from HEAD.

## Findings
1. **Pinned `name` (this repo's committed config) — WRONG ANSWERS.** `up` in wt-a (30 commits behind) printed "up to date with git HEAD" in 0.06s and served main's 7,415-node graph (check at internal/app/app.go:550).
2. **Pinned `name` — clobbering.** `sync` in wt-a: "added 1, pruned 1011 stale" → store 6,405 nodes; `sync` in main: "added 1011, pruned 1" → 7,415. Last gather wins; source.json holds both paths, one graph.
3. **Default (no name) — growth.** One full store per worktree: main 7.7M, wt-a 6.4M, wt-b 7.7M. wt-b is the SAME commit as main: a 100% duplicate.
4. **git-common-dir works** from a worktree (returns main/.git) → a reliable repo identity, git-only.
5. **Seeding alone buys nothing.** Copying main's store into wt-c (same commit) then `sync`: 1.01s vs 1.09s cold. treeSignature (mtime) misses on a fresh checkout → full re-extract; git-history also reruns (200 co-change edges) despite identical HEAD, because the source record is per-path.
6. Boundaries recompute on every gather (97 ports at HEAD~30 vs 116 at HEAD) → an overlay that re-gathers stays boundary-correct; a pure copy would not.

## Go / no-go
- #39 identity via git-common-dir + per-worktree overlay: **GO, priority** — findings 1–2 are a correctness bug, not just growth.
- #40 seed + per-file cache: **GO, but the cache is the lever**; seeding without a content cache = cold cost (finding 5). Needs a content-hash fallback for treeSignature and a HEAD-keyed (not path-keyed) git-history skip.
- #41 lifecycle/gc: GO (finding 3).
- #42 serve view: GO after #39.

## Not yet measured
- Large corpus (linux v6.9): parse vs resolve split, i.e. the real ceiling of a per-file cache.
- Multi-module repos (store keys <root>/<module>) under worktrees.

## Round 2 — 11 corpora, custom config + boundaries, non-git (2026-11-28)
Method: shallow clone per corpus, CTX_OPTIMIZE_STORE=temp, 1 git worktree at same commit, 1-3 file edits. Load average was 6-12 during the runs, so read timings as ratios, not absolutes. Corpora: reqsume (6 modules), kubernetes 1.30.2 (24k files), linux 6.9 (84k), flask, gin, hono, gson, newtonsoft, django, postgres, spring.

### A. A worktree is a full cold build, and a full duplicate on disk
| corpus | cold | worktree (same commit) cold | store per worktree |
|---|---|---|---|
| reqsume | 3.9s | 3.4s | 14 MB |
| kubernetes | 22.3s | 21.8s | 298 MB |
| linux | 91.7s | 75.3s | 2.6 GB |
| spring | 4.5s | 3.8s | 402 MB |
| django / postgres | 2.4 / 2.3s | 2.3 / 2.2s | 115 MB each |
Every corpus: node and port counts identical between main and the worktree (100% duplicate). Nothing is reused.

### B. Incremental is per MODULE, not per file — single-module repos pay full price for a 1-file edit
| corpus | cold | after 1-file edit (sync) |
|---|---|---|
| linux | 91.7s | **75.6s** (no gain) |
| kubernetes | 22.3s | 3.6s (66 modules; unchanged ones skipped) |
| reqsume (6 modules) | 3.9s | 0.7s |
| django / postgres / spring | 2.4 / 2.3 / 4.5s | 2.0 / 2.1 / 3.4s |
Seeding a worktree from main's store then editing ~20 files: reqsume 0.84s (vs 3.4 cold), kubernetes 8.6s (vs 22), **linux 77s (vs 75 — nothing saved)**. The module-level skip is a seed lever for multi-module repos; for single-module repos only a per-file content cache helps. This is where it matters most: the 2.6 GB / 75 s case.

### C. Custom config + boundaries (committed .ctxoptimize/config.json with "name" + scan.exclude + boundaries.json)
- Committed: worktree resolves to the SAME store as main (only `<name>` exists), `up` returns "up to date" in 0.06-0.09s on all 8 corpora — correct at the same commit, wrong at a different commit (spike round 1, finding 1). Pinned name = one store, N checkouts.
- **Uncommitted** config/boundaries (common: people keep .ctxoptimize/ local): the worktree does not get the files and silently builds a DIFFERENT graph. flask: 141 ports in main (custom rule + excludes) vs 133 in the worktree. No warning is printed.
- Parse caveat: for multi-module corpora my harness read the last "added N nodes" line (a sub-module), so node-count comparisons for gson/hono are not trustworthy; the port counts are.

### D. Non-git
Works, no errors on any corpus. Store key = directory basename, so two copies of the same tree (ng1, ng2) are two full independent stores and the second is a cold build (flask 2.0s, django 2.0s, postgres 2.2s). No worktree concept exists here; the only shareable thing is the per-file content cache, keyed by content hash (needs no git).

### Conclusions for the follow-ups
- #39 identity: git-only; must also handle pinned name + committed AND uncommitted .ctxoptimize/ (resolve config from the main checkout when the worktree lacks it, and say so).
- #40: seeding helps multi-module repos (reqsume 4x, kubernetes 2.6x); for single-module (linux) the per-file content cache is the whole win and also serves non-git.
- #41 gc: store sizes (0.3-2.6 GB per extra worktree) make this urgent for big repos.
- New: warn when a worktree's effective config differs from main's.
- Not tested: serve UI for worktrees; the content-cache hit rate itself (it does not exist yet — needs a prototype before #40 is sized).

