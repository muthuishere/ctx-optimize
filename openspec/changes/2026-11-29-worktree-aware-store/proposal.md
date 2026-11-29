# ADR draft: worktree-aware stores (issue #38, follow-ups #39 to #42)

Status: A (A1, A1b, A1c, A2) accepted and implemented in #39, released in v0.18.0. Implemented in #40/#41 (merged): B0, C1, C2 (deviations from this text: see the end of section 6.3). B (per-file extraction cache, #40 as first drafted) and anything not named here remain drafts for discussion.
Date: 2026-11-29. Supersedes the "deferred" note on #38 if accepted.
Evidence: `openspec/changes/2026-11-28-worktree-spike/spike.md` (rounds 1 and 2) and the 2026-11-29 measurements in section 6.

## 1. The claim

#38 was parked as "hard to implement now". It was parked as one problem. It is three, and they do not need each other:

| | problem | needs | size |
|---|---|---|---|
| A | wrong answers: worktrees share one store and `up` says "up to date" | store identity only | small |
| B | time on a single-module repo: a 1-file edit re-extracts everything | per-file extraction cache | medium. Measured on linux: works, but parse is only 10 to 16% of the time. NOT NOW for linux; unmeasured for a changed module in a monorepo |
| B0 | time and disk in MONOREPOS: every module rebuilt and duplicated per worktree | reuse a module's store by git tree hash, hardlinked | medium. Measured on kubernetes, worktree at the same commit: 26.5 s to about 6.6 s (5.6 s prototype seed + 1.0 s add), 298 MB to 0.4 MB extra. GO |
| C | disk: one full store per worktree | lifecycle (gc), plus B0's hardlinks | small |

Priority (owner, 2026-11-29): the full rebuild per worktree in monorepos is what blocks adoption. So the order is A (it is a correctness bug and B0 needs its keys), then B0, then C. B waits on one more measurement (section 6.2).

The overlay store ("worktree holds only its delta against main") is what made this look hard. This ADR drops it: see section 5.

## 2. A: identity (fixes #39; ships alone)

**Why it is wrong today.** `resolveScope` (internal/app/multimodule.go:82) derives the store key from the config `name`, else the directory basename. Nothing in the key says which checkout. `freshnessReports` (internal/app/app.go:1578) then loops over the sources RECORDED in the store and compares each recorded path's HEAD with that same path's current HEAD. It never asks whether the checkout it was run from is one of them. So in a worktree 30 commits behind, main's record is fresh and the verdict is "up to date with git HEAD" (app.go:550).

Two more cases the spike did not name fall out of the same hole:
- No pinned name: the key is the worktree DIRECTORY basename. Two different repos with a worktree directory called `feature-x` share a store.
- This repo has 10 checkouts today (main plus 9 worktrees), on 6 different commits, all resolving to `wkdemo`.

**Decision A1: a linked worktree gets its own key.** `<rootKey>--wt-<id>`, where `<rootKey>` is what the MAIN checkout resolves to (pinned name, else the main checkout's basename) and `<id>` is git's own worktree id (the directory name under `.git/worktrees/`). The main checkout keeps `<rootKey>` unchanged, so existing stores, remote push/pull and committed pointer blocks keep working.

**Detection costs no git exec.** In a linked worktree `.git` is a FILE: `gitdir: <main>/.git/worktrees/<id>`, and that directory holds a `commondir` file pointing at the shared `.git`. One stat plus two small reads on a path `resolveScope` already walks. A submodule also has a `.git` file but its gitdir is under `.git/modules/` and has no `commondir`; it is left alone. Non-git directories are untouched.

**Decision A1b: one key function.** `status`, `fresh` and `save-result` resolve their store through `openStore`, not `resolveScope`. `openStore` does not walk up to a parent config (`status --path <subdir>` lands on a store named after the subdirectory), and `fresh` creates an empty store dir for a path it does not know. All verbs must go through the same resolution, and a read verb must never create a store dir.

**Decision A1c: a worktree is never part of another checkout's graph.** Today a linked worktree in a plain folder inside the main checkout (`wtnested/n2`) is gathered into main's graph whole; only dot-folders are skipped. The walk must skip any directory that contains a `.git` file or directory (another checkout or a submodule), as git itself does.

**Decision A2: freshness must include the checkout it runs from.** If the store has recorded sources and none of them is the current root, the verdict is "not gathered from this checkout", never Fresh. This is the safety net for what A1 cannot see: a copied directory with a pinned name, a moved repo.

**Decision A3: config from the main checkout when the worktree has none.** Uncommitted `.ctxoptimize/` is common, and today a worktree without it silently builds a different graph (flask: 141 ports vs 133). When a linked worktree has no `.ctxoptimize/config.json`, read the main checkout's, and print one line saying so. A config present in the worktree always wins.

**Migration.** Stores already clobbered under a shared name are not repaired; the first `up` in each worktree lands in its own key. `up` in the main checkout sees a source list with foreign paths, drops them, and re-gathers once.

**Open questions for the owner (answered as built in #39, where noted).**
1. ANSWERED AS BUILT: `remote push|pull` from a linked worktree runs under the worktree key (`CTX_STORE_KEY`; test in worktree_identity_test.go), so a branch graph never overwrites main's store. Original question: `remote push` from a linked worktree: push under the worktree key (default here, harmless), or refuse? Pushing a branch graph over the team's main store is the thing to avoid.
2. ANSWERED AS BUILT: the worktree key replaces only the root segment (`<rootKey>--wt-<id>/<module>`); the regression matrix runs it on the multi-module golden repos.
3. ANSWERED AS BUILT for the key: a bare repository with only linked worktrees is named by its pinned config name, else the bare directory name without `.git`. ANSWERED AS BUILT (#40): B0 seeds from main's store first, then any other worktree store of the same repo whose checkout still exists (see the CHANGELOG entry and section 6.3 as implemented).
4. STILL OPEN, NOT BUILT: A3 (read the main checkout's config when the worktree has none). As built, the config walk stops at the top of a linked worktree and never inherits a config from above it (internal/app/multimodule.go).
5. ANSWERED AS BUILT: the committed pointer block and `instructions.md` now say a worktree has its own store (`~/ctxoptimize/<name>--wt-<id>/`).

## 2b. B0: reuse unchanged modules across worktrees (the monorepo lever)

A multi-module repo already has one store per module (`<rootKey>/<module>`), and the gather already skips an unchanged module. What defeats that in a new worktree is only HOW "unchanged" is decided: `treeSignature` hashes mtime and size, and a fresh checkout has new mtimes, and the source record is keyed by absolute path.

**Decision B0.1: decide "unchanged" by content, using git.** A module is reusable when `git diff --quiet <HEAD the store was gathered at> HEAD -- <module paths>` reports no difference and the module had no uncommitted change when its store was written, nor has one now. This is the test the prototype ran. It works for a module with several paths and for the root residual (its paths minus the modules), where a single `HEAD:<dir>` tree hash does not exist. It needs both commits in the same object store, which worktrees share by definition.

**Decision B0.2: reuse by hardlink, not copy.** Stores are written by temp file plus atomic rename, so a later re-gather of that module in either checkout replaces the file and never writes through the link. An unchanged module then costs no time and no disk. Falls back to a copy where linking fails (different volume). To verify in the spike: no store writer writes in place.

**What this gives.** A worktree that changes 2 of 60 modules gathers 2 modules and stores 2 modules. That is the common monorepo case, and it needs no new cache.

**Git-history rider (decided).** Co-change edges depend on history, not on the tree. Reuse is all-or-nothing per file: a module is linked only when its tree is unchanged AND the HEADs are equal. When the tree is unchanged but HEAD differs, the module's graph is COPIED (not linked) and its git-history lane re-runs, so the result equals a cold gather. Correctness beats disk. In practice this means: a worktree at main's commit shares by link; a worktree on another commit copies unchanged modules (still no parse, so still fast) and links nothing.

**Limits.** Git only. A single-module repo (linux) gains nothing; that case is B. Soundness needs each module's store to depend only on that module's content: to confirm in the spike (deplink, boundaries, the root residual).

## 3. B: per-file extraction cache (fixes #40, and helps every repo, not only worktrees)

**Shape of the code today.** `extractAll` (internal/extract/code/code.go:242) already splits cleanly: a worker pool runs `extractFile` per file and returns a `fileResult` (nodes, edges, calls, decls, routes, boundary hits, scope names); only AFTER that does one module-wide pass resolve calls and routes. The per-file half is a pure function of its inputs. The module-wide half is not cacheable per file and stays as it is.

**Decision B1: cache `fileResult` by content, machine-wide.** Location `<store-root>/.cache/extract/`, outside every store, so it is shared by worktrees, by non-git copies, and by a branch switch in the main checkout. Key = hash of: file bytes, repo-relative path (node ids embed it), language and grammar identity (embedded wasm hash, or pack wasm hash), route-pack rules, boundary rules and services, and an extraction-version constant bumped with any change to `extractFile`. A missing input in the key is a stale-graph bug, so the key list is part of the review.

**Decision B2: correctness is byte-identity.** A warm gather must produce `nodes.ndjson` and `edges.ndjson` byte-identical to an uncached gather of the same tree. That is a hermetic test plus the golden corpus tier. Score and speed may only move up.

**Decision B3: the cache is disposable.** Any unreadable or wrong-version entry is a miss. `ctx-optimize cache clear` and a size cap with oldest-first eviction. Never pushed by `remote push`.

**What this does NOT do.** It does not shrink a store, and it does not skip call resolution, the store write, the index or the wiki. Section 6 says how much of a linux gather those are; if they dominate, B is not worth building and the honest answer for big single-module repos is "`sync --no-wiki`, and a worktree still costs a cold build".

## 4. C: lifecycle (fixes #41)

After A1 every worktree has its own store. With B0 a monorepo worktree shares unchanged modules by hardlink; a single-module repo still duplicates in full (linux: 2.6 GB each). The store already records its source path.

**Decision C1: `ctx-optimize store gc`.** Lists, and with `--yes` deletes, every `--wt-` store whose recorded source path no longer exists. Dry run by default. Audited like every other delete.

**Decision C2: `up` says so.** When `up` runs in a repo that has orphaned worktree stores it prints one line with the count and the size, and the command. It never deletes by itself.

(An earlier draft proposed turning the wiki off for worktree stores. It is already off by default, so nothing to decide.)

## 5. Rejected: the overlay store

A worktree store that holds only its difference from main would fix disk. It is rejected for now:
- Call edges are resolved module-wide by UNIQUE name. Adding one function named like an existing one turns resolved edges elsewhere in the module into ambiguous ones. A delta is therefore not "the changed files' nodes"; it is a second resolution pass over the union, on every read or every write.
- Every read verb (query, card, affected, path, nodes, edges, the index, the dashboard) would need a merged view. That is the store layout change #38 called hard, and it is.
- Main moves. An overlay against a base that is re-gathered needs a base pin or a rebase step.
Disk is handled by C instead. Revisit only if gc proves insufficient on a real large-repo user.

## 6. Measurements (2026-11-29)

Run by a Sonnet agent in a throwaway worktree (`spike-filecache`, nothing committed; prototype diff and per-run logs in the session scratch dir). The box was loaded the whole time (load average 5 to 30), so wall times are noisy and CPU is the firmer number. Scratch clones only; temp stores.

### 6.1 Where a linux v6.9 gather goes (2.85M nodes, wiki off, wall seconds)

| phase | cold | 1-file edit sync (2 runs) |
|---|---|---|
| parse pool | 22.5 | 16.4 / 17.0 |
| rest of the code lane (resolution, imports, sort, boundaries) | 12.0 | 8.6 / 8.5 |
| store.ReplaceAll | 120.2 | 85.2 / 50.3 |
| store.BuildIndex | 16.0 | 23.6 / 17.3 |
| store.UpdateManifest | 1.2 | 20.1 / 1.0 |
| total | 181.6 | 159.4 / 103.7 |

- Parsing is 10 to 16% of a 1-file edit. Writing and indexing the store is 65 to 75%.
- The wiki is off by default. Turned on, it is 1,709 s of a 1,860 s cold gather (92%), 60,390 pages, about 20 GB of memory.
- An unchanged tree costs 4.7 s (the short-circuit).

### 6.2 Per-file cache prototype (B)

Key as in B1; gob, one file per entry. Output byte-identical to an uncached gather in every comparison (cold, warm, warm after an edit, this repo; the second checkout differed only by two untracked files absent from the fresh clone). `go test ./internal/extract/... ./internal/app/...` passes.

| linux run | wall s | user / sys CPU s | hits | parse pool s |
|---|---|---|---|---|
| uncached 1-file edit | 109 | 314 / 79 | none | 20.1 |
| warm, 0 changed | 180 | 89 / 188 | 58,671 of 58,671 | 5.2 |
| warm, 1-file edit | 182 | 91 / 160 | 58,670 of 58,671 | 4.3 |
| second checkout, other path, warm | 126 | 99 / 121 | 58,671 of 58,671 | 4.7 |

- The cache works and hits by content across checkouts. Parse pool drops from about 20 s to about 5 s; user CPU drops about 70%.
- Total CPU (user plus sys) drops about 1.4x, not 2x, and wall did not improve: ReplaceAll swung between 56 s and 134 s with load and swamps the saving.
- Cost: 2.0 GB on disk for linux (58,671 files); a packed file was not tried.
- This repo (483 files): 0.63 s cached vs 1.0 s uncached.

**Verdict on B: not now for linux.** The gate set before the run was a fully warm gather at least 2x faster on CPU time; it measured about 1.4x on total CPU and no gain on wall. For a large single-module repo the bottleneck is the store write, not the parse. The work that would move linux is making `ReplaceAll` and `BuildIndex` incremental, which is a different change and gets its own ADR. The prototype stays as evidence that B is correct and cheap to add later, when the write is no longer the floor.

**Still open, and it matters for monorepos:** B was measured on linux only. In a monorepo the module that DID change is re-gathered in full (kubernetes: 4.4 s for a 1-file edit in `api`, 122,795 nodes), and reuse drops with distance from main, so the changed-module path is hit often. Whether parse or the store write dominates there was not measured. Missing measurement: the phase split of one kubernetes module re-gather. #40 stays open until that exists.

### 6.3 Module reuse by tree hash plus hardlinks (B0)

Throwaway `seedwt` verb: a module is reused when `git diff --quiet <recorded HEAD> HEAD -- <module paths>` is clean, both checkouts have a clean status, and the rules signature matches; its store files are hardlinked.

| | reqsume (6 modules + root) | kubernetes (32 modules + root) |
|---|---|---|
| worktree at the same commit, today | 3.1 s, 14 MB | 26.5 s, 298 MB |
| seeded, root residual not forced (seed + add) | 0.9 + 0.8 = 1.7 s | 5.6 + 1.0 = 6.6 s, 0.4 MB extra |
| seeded, residual forced as today (seed + add) | 0.9 + 1.2 = 2.1 s | 5.6 + 5.4 = 11.0 s, 102 MB extra |
| then 1 file edited in one module | 1.2 s, 1 module re-gathered | 4.4 s, 1 module |
| then 21 files across 3 modules | 2.3 s, 3 modules | 3.5 s, 3 modules; 93 MB extra |
| main's store after all of it | byte-unchanged | byte-unchanged |

- The seed step was timed once per corpus (in the forced-residual run) and is assumed the same for the other row. It is a prototype that shells out to git per module in both checkouts; its 5.6 s on kubernetes is the cost to attack first, and was not profiled.
- So the measured gain at the same commit is about 4x on kubernetes and about 1.8x on reqsume in time, and nearly all of the disk. The edit rows below are the add only, on an already seeded store.
- Worktree on another commit: kubernetes with a commit touching 2 modules plus the root reuses 30 of 33. reqsume N commits behind main reuses 6 of 7 at 1 to 3 commits, 4 of 7 at 10, 2 of 7 at 20, 1 of 7 at 50. Reuse is high for a worktree cut from recent main and falls with distance.
- Soundness: no cross-module dependency was found. Code resolution, deplink and boundaries are module-local; federation across modules happens only at query time.

**Verdict on B0: GO.** It needs four things the prototype exposed:
1. The root residual is always forced (`force || t.residual`, internal/app/multimodule.go:1141). The comment there gives the reason: adding or removing a module moves most of the root's nodes, so the shrink guard must not refuse it. But `force` in `gatherInto` also bypasses the unchanged short-circuit, the git-history skip, the wiki and index skips, and enables retired-producer pruning. In kubernetes the root holds `pkg/` and `cmd/`, and that is 5.4 s vs 1.0 s on the add and 102 MB vs 0.4 MB. Proposed: split the flag so the residual keeps only the shrink-guard bypass. NOT verified beyond the spike's env switch: whether anything relies on the residual always re-gathering (for example a module list change with an unchanged root tree) needs a test before this is promised.
2. Link by allowlist, never the whole directory. Only `graph/nodes.ndjson`, `graph/edges.ndjson`, the index and wiki pages are written by temp file plus rename. `manifest.json` and `source.json` are written in place (internal/store/store.go:626 and :695) and must be copied. Usage, feedback and metrics files inside a store are appended to (internal/usage/usage.go:46, internal/feedback/feedback.go:85) and must never be linked: they belong to one checkout. The spike's byte-unchanged check covered gathers only, not queries against a linked store.
3. What the tree hash does not cover: git-history (depends on history, so keep the old HEAD in the record and let that lane re-run), a root or global `.gitignore`, and machine-level boundary rule matchers (the rules signature hashes ids and transports only, internal/boundaries/boundaries.go:113). The reuse test must include them.
4. Record dirtiness when a store is written, so reuse is decided against the state the store was gathered from, not the checkout's state later.

A natural extension, not measured: seed each module from whichever existing store of the same repo matches (any worktree), not only from main.

**As implemented (B0, C1, C2).** Deviations and additions, each with its reason:
- The reuse test records MORE than the four requirements listed above, because a reuse rule that checks only the tree reuses wrongly: the source record carries `clean`, the ignore-rule hash (root and global `.gitignore`, `info/exclude`), the repo's `.ctxoptimize/` packs, a stat hash of the machine-wide packs, the gathered dirs and excludes, and the binary version. A record without them is never a source (older stores are not reused until they are re-gathered once).
- The `git status` and `git diff` calls run once per verb for the whole checkout and are matched against each module's paths in Go. The prototype's 5.6 s on kubernetes was per-module git calls.
- A copied store (different HEAD) is recorded with an empty HEAD and `history_stale`; the next step runs only the git-history lane (no parse) and clears it. A source with the flag set is never reused.
- The residual keeps only the shrink-guard bypass, as proposed in item 1. Its short-circuit also compares the module list (a scope signature of the gathered dirs and excludes): the tree signature alone misses a module whose files the residual never saw (all ignored), and a module list change is exactly what the old always-force covered. Two tests pin both reasons and fail when either is removed.
- `remote.pull` is a writer the store does not control: a pull replaces hardlinked files by private copies first, and in a linked worktree with a sibling store `up` reuses it instead of pulling. A pulled team graph describes another checkout.
- gc counts a worktree as live when it is registered under the common dir with its `.git` file present, or locked; a worktree removed with `rm -rf` (registered, directory gone) is collected, a worktree moved with `git worktree move` is not.

### 6.4 Identity (A)

Reproduced: main gathered, worktree at HEAD~30, `up` and `fresh` both print "up to date". Cause confirmed as written in section 2: `freshnessReports` calls `gitHead(src.Path)` on the recorded path (internal/app/app.go:1586) and never reads the current checkout; the key comes from `cfg.Name` (internal/app/multimodule.go:137). A worktree has no record under its own path, so it does a full gather that replaces main's graph in place. Git signals: only `git-dir != git-common-dir` identifies a linked worktree; a submodule has both equal. **Verdict on A: GO.**

### 6.5 Not measured

Quiet-box wall times; a packed cache file; CPU for the seeded runs; a wiki-on edit sync; multi-module keys under the `--wt-` scheme.

## 7. Order of work

1. A1 + A2 (correctness). One PR. Then B0 straight after, as its own openspec (section 6.3 lists its four requirements). Tests: hermetic worktree fixture at two commits, pinned and unpinned name, submodule untouched, non-git untouched.
2. C1 + C2. One PR.
3. A3 (config fallback): the owner's call, see the questions in section 2.
4. B is not built now (section 6.2). Instead: a separate ADR on incremental `ReplaceAll` and `BuildIndex`, which is what a large single-module repo actually waits on.
5. #42 (dashboard groups `--wt-` stores under their repo): after 1.

Real-host check before any merge: a klark worktree of a pinned-name repo, Claude and Devin each asked a question whose answer differs between the two commits.

## 8. Acceptance: the regression matrix (owner, 2026-11-29: about 100 tests across codebases, written before the build)

Scenarios x codebases. Tests only, driven through `app.Run` so they survive the refactor of `resolveScope` and `gatherInto`.

**The oracle is differential, not a stored snapshot.** Whatever path produced a store (own key, seeded, linked, re-gathered after an edit), its `nodes.ndjson` and `edges.ndjson` must be byte-identical to a cold gather of the same tree in a plain clone, made with the same verb and the same scaffolded files.

Two groups:
- **Pins, green today.** Everything that must not move: every existing key shape (pinned name, basename, `moduleOf` child, multi-module, cwd in a subdirectory, submodule, non-git), and the main checkout's graph and query output.
- **New behaviour, skipped through one helper that names the ADR decision.** The implementing PR removes the skip. Each was run once unskipped against today's code to prove it fails for the stated reason, where that is possible.

Scenarios per codebase:
1. Main checkout: key and graph unchanged.
2. Worktree at the same commit: its own key; graph identical to main's; `up` and `fresh` report on this checkout.
3. Worktree at another commit: graph identical to a cold gather of that commit; never "up to date" from main's record.
4. Main's store byte-unchanged after the worktree gathers, and after queries run against the worktree's store.
5. One file edited in the worktree: graph identical to a cold gather of the edited tree; only the touched module re-gathers.
6. The reverse: main edited and re-gathered after the worktree was seeded; the worktree's store byte-unchanged.
7. A fixed set of queries returns the same output from the worktree's store and from the cold store.
8. Uncommitted change in a module, and a root `.gitignore` change: that module is not reused.
9. Worktree removed: `store gc` lists exactly that store, deletes nothing without `--yes`.

Edge cases, hermetic: detached HEAD, a path with spaces, a worktree nested inside the main checkout, two repos with the same worktree directory name, submodule, non-git copy, link count 1 on every non-graph file.

Tiers: hermetic fixtures run in `task ci`; the arena corpora run behind an env var as runtime skips (linux behind its own flag), each from a `git clone --local` in a temp dir, never in the original. No timing assertions. Config fallback and `remote push` are left out until the owner decides them.
