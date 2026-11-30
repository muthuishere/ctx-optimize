# ADR 2026-11-30: audit switch (off by default) and a store size cap (5 GB)

Target: v0.18.1. Status: owner-agreed, implemented here.

## Owner words (2026-11-30, verbatim)

> fix whatever we need to release properly and add audit on off which is off per default , but that can measure and we can see how good it is currently all are on which will unnecesarily cost process and also a max limit of 5 gb for store if its more than that , it should delete and add a command automatic next time

## Decisions

### 1. Audit switch (measurement), off by default

- `ctx-optimize config input-compress audit on|off [--project|--global]`. Stored key `compress_audit` (global config.json, or the repo's .ctxoptimize/config.json). Default off.
- Off: the hooks write no rows to `compress.ndjson` (decision, disabled, image, recovery) and build no event (no command-head sanitising, no session-id scrub, no image token estimate). Compression itself is byte-for-byte unchanged.
- On: today's behaviour.
- **Relation to `all`**: none. `all on` and `all off` never touch audit; only `input-compress audit on|off` does. Audit is measurement, not a feature, and the owner wants it off unless asked for by name (and `all off` still lets you measure what the disabled hooks see).
- **Not the mutation log.** `audit.ndjson` (the `log` verb: who changed which config/store) stays always on. In help the new switch is always spelled "input-compress audit (measurement rows)" and the other "mutation log".
- `usage --compress`, `status` and the dashboard panel say "audit is off" and print the command to turn it on instead of showing stale numbers as current. Existing rows stay readable.

### 2. Store size cap, default 5 GB

- One setting for the whole store root: `ctx-optimize config store-max-mb [N]` (global only, default 5120, 0 = default). `config store-auto-prune on|off` (default on) turns the automatic part off; with it off the cap is only enforced by the explicit command. There is no "unlimited" value: turn auto-prune off and never run `store prune --yes`.
- `input-compress max-store-mb` (saved outputs, 1024) stays and is applied first, as today.
- Command: `ctx-optimize store prune [--yes]` (dry run by default). `store gc` is unchanged (orphans only) and cross-referenced.
- Automatic: once per `up` / `add` / `sync` invocation (CLI verb level, never per module, never in a hook, never on a read verb), via the same code.

### Deletion order (stop as soon as under the cap)

1. Saved outputs and shrunk image copies under `artifacts/` (oldest first).
2. Stores of linked worktrees whose checkout is gone (what `store gc --yes` removes).
3. Stores of live linked worktrees and repos, least recently used first. "Used" = the newest mtime among `metrics/usage.ndjson` (last query), `graph/nodes.ndjson` / `graph/edges.ndjson` (last gather), `manifest.json`, `source.json`.

Every deleted store is a derived graph that `up` rebuilds. Exception stated in the output: stores that hold `add --json` / live-source captures or reflections are rebuilt only if their source is still reachable (see below).

### Never deleted

The store of the repo the command runs in (the whole top-level key, nested modules included, and the base repo's store when run from a linked worktree); `config.json`, `config.yaml`, `audit.ndjson`, `compress.ndjson` (+ `.pruned`), `grammars/`, `toolchain/`; any top-level entry that is not positively a store (no `graph/` anywhere under it), dotfiles, symlinks; anything modified in the last 10 minutes.

Toolchain (~400 MB, zig, re-downloadable) is **out**: re-downloading is a network call, which the binary only makes at the user's command; auto-deleting it would turn a later `grammar build` into a surprise download. It counts toward the size.

## Measurements

Machine: Apple M5 Pro, load average 12-18 during the runs (noisy; read the allocation counts, not the nanoseconds).

- Hook call, in-process (`go test ./internal/app -bench HookPostTool -benchmem -count 5`, 600-line Bash result, compression on): audit off 406 allocs / 130.4 KB; audit on 426 allocs / 132.7 KB. Time per call: off 427-872 us (median 526), on 518-983 us (median 634); the difference is inside the noise. Honest reading: the CPU saved per call is negligible (about 20 allocations, 2 KB, ~0.1 ms) and a process start is ~4 ms. What audit off really saves is a file open+append per call and an ever-growing `compress.ndjson` (206 KB on the owner's machine after weeks). It is off because it costs nothing to leave off and measuring is a choice, not because it was slow.
- Size walk (APFS clone of the owner's 1.0 GB root, 71 entries, 24,054 files, hard links counted once): 143-213 ms per full walk (5 runs). That is above "a few ms", so the automatic path never walks on every verb: it reads `store-cap.checked` (19 us, 7 allocs) and walks only when the marker is missing, older than one hour, was over the cap, or the cap changed.
- Dry run of `store prune` on the clone with the cap set to 600 MB: 69 saved outputs (35 MiB) then 36 least-recently-used stores (400 MiB), 939 MiB -> ~503 MiB; nothing deleted (dry run). Never run against the real root.

## Verification

- `task ci` green; `task golden` (hermetic tier) green; new tests: `internal/storecap` (cap respected, order, stop-when-under, current repo and protected files never deleted, dry run deletes nothing, under-cap no-op, symlinks not followed, hard links counted once, recent files kept, lock exclusive + stale takeover, guard refuses a root outside the temp dir) and `internal/app/audit_storecap_test.go` (audit off writes no rows but still compresses, on writes, all never touches it, usage/status messages, config words, store prune dry run / --yes, automatic prune on add and not on a read verb).
- Real hosts, klark session ctx-optimize0test, REPS=1: Claude Code 2.1.332 (haiku) 14/14, Devin 3000.15.14 (swe-2-flash-medium) 14/14, delegate (cli) 1/1; the existing 13 cells now turn audit on first, new cell U (text on, audit default off) asserts compression happened (marker + artifact) and `compress.ndjson` has zero rows. Result: e2e/results/2026-11-30-switches.md.
## Choices between two readings

- `all`: audit is independent of it in both directions (on and off), because `all off` would otherwise also silence the "disabled" rows people use to see what the hooks skipped.
- `store prune` is a new verb, not an extension of `store gc`: `store gc` lists orphans regardless of size and its output is asserted by the worktree e2e; the cap command is size-driven and stops early.
- Freed bytes are estimated as the bytes of files with a single link (a hard link shared with a live store frees nothing), which can only over-delete a little, never under-delete in the plan; the real size is re-measured after the delete.
- "Last used" is the newest mtime among `metrics/usage.ndjson`, `graph/nodes.ndjson`, `graph/edges.ndjson`, `manifest.json`, `source.json`, `modules.json` anywhere under the store; file mtimes only (directory mtimes are reset by any copy or restore).
- A top-level entry is a store only if a `graph/nodes.ndjson` exists under it; `agent-*` scratch dirs, `.DS_Store` and unknown entries are left alone.
- Auto-prune check sits at the dispatch of `add`, `up`, `sync` (once per invocation, not inside `cmdAdd`, which lazy autosync and the dashboard also call).

## Behaviour table

| state | hooks write rows | usage --compress / status |
|---|---|---|
| audit off (default) | none | "audit is off - ctx-optimize config input-compress audit on", old rows still readable |
| audit on | decision/disabled/image/recovery | as 0.18.0 |

| root size | up / add / sync | store prune | store prune --yes |
|---|---|---|---|
| <= cap | no-op (one cached size check) | "under the cap" | no-op |
| > cap | deletes in order, prints one line per kind, audits | lists plan | deletes plan, audits |
