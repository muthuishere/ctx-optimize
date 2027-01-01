# ADR 2027-01-01: one disk limit for everything ctx-optimize writes

- **Status:** approved by the owner (the seven points in the task), built on `feat/store-limit`.
- **Changes:** ADR 2026-11-30-audit-switch-store-cap (a 5 GB cap of the store root, enforced inside up/add/sync).

## Why

One Mac held 2.3 GB in the store and 62 MB more in the user cache folder that the cap did not count. The 408 MB zig download could never be deleted.

## Decision

1. **Setting.** `config store-max 5%|2GB|800MB|default`. Default: 5% of the disk that holds the store (total size, not free space), at most 3 GB; 3 GB when the disk size cannot be read. `store-max-mb` still works; the last one set wins. A limit that cannot be read means nothing is deleted.
2. **One list** (`internal/storecap/places.go`) of what we write and may clean, in deletion order. What the store root holds that no entry claims and is not a store is counted and never deleted.
3. **Order**, stopping once under: temp leftovers (names we create, a day old), saved outputs and images, zig + runtime sources + compiled-wasm cache, log lines past keep-days, stores of deleted worktrees, least recently used stores.
4. **Counting.** Tools, caches and temp files touched in the last 10 minutes are neither counted nor deleted: they are in use and would come back. Without this, a fresh cache under a small limit would push every store out.
5. **Never deleted:** the repo in use, anything touched in the last 10 minutes, settings, sign-ins, profiles, team server data, `audit.ndjson`, grammar/route/manifest packs, anything not ours, symlink targets. One delete primitive: strictly inside the store root or an exact known folder, also after resolving symlinked parents.
6. **Automatic.** After up/add/sync and at session start, at most hourly, start a detached `ctx-optimize __clean` (the same shape as `__autosync` and `__compact`) and return. Lookups and per-tool hooks never walk the disk.
7. **New default pause.** Over the *default* limit the first time: the cleaner only leaves a notice; the next up/add/sync/session start prints it; deletion starts an hour after it was printed. A limit someone set has no pause.
8. **`store [--json]`** shows bytes by kind, the limit and what would go next. It used to print the usage line and exit 1; it still lists the other store commands.

## Consequences

- The cleaner's own output is not seen; every delete is in the audit log, and `store` shows the state.
- The build tool is downloaded again by the next `grammar build` after it was cleaned.
- Temp leftovers of `update` (beside the binary) and `install` (beside the skill) are not listed: those folders are not ours alone and a failed run removes its own file.
