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

(filled in below after the build)

## Behaviour table

| state | hooks write rows | usage --compress / status |
|---|---|---|
| audit off (default) | none | "audit is off - ctx-optimize config input-compress audit on", old rows still readable |
| audit on | decision/disabled/image/recovery | as 0.18.0 |

| root size | up / add / sync | store prune | store prune --yes |
|---|---|---|---|
| <= cap | no-op (one cached size check) | "under the cap" | no-op |
| > cap | deletes in order, prints one line per kind, audits | lists plan | deletes plan, audits |
