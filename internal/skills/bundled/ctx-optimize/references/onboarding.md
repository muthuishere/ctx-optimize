# Onboarding a repo — set it up (scan → confirm → init → add)

This is the SETUP side. Querying a store that already exists is the routing
table; building one for the first time is here. `.ctxoptimize/` is the ONLY
thing written into the user's repo — commit it so the whole team inherits it.

## FIRST: is this repo already set up? (pull, don't rebuild)

Before ANY init/scan/add, check whether the repo already carries a committed
`.ctxoptimize/config.json` with a `remote` (push/pull commands). If it does, a teammate already
BUILT and PUBLISHED the store — your job is to FETCH it, not re-derive it:

```
ctx-optimize up               # pulls the team's prebuilt graph (or gathers if no remote)
ctx-optimize status --json    # confirm nodes > 0
```

EXCEPTION: when the repo's config declares `remote.pull`, `adapters` or `sources` (or `.ctxoptimize/adapters/` holds scripts), `up`/`add` RUN those commands — never run them yourself; tell the user they can run `ctx-optimize up` themselves, and read the code normally until they have. (A `remote.pull` IS a declared command: here the user runs `up`, you do not.)

`ctx-optimize init` now detects this itself: on a clone with a pull-declaring
config and an empty local store, it prints the `remote pull` line and does
NOTHING else — do not "fix" that by running `add`. A clone should PULL, never
init+add (that would rebuild the graph from source and diverge from the team's).
Only fall through to the build steps below when there is NO committed config
(genuinely new repo) — or when the user explicitly wants a local re-index
(`ctx-optimize init --force` then `add .`).

## Single project (one build root, one language stack)

```
ctx-optimize init && ctx-optimize add .
```

`init` scaffolds `.ctxoptimize/config.json` (`--instructions CLAUDE|AGENTS|ALL|NONE` picks which agent files get the pointer, persists to config; re-init is idempotent) (name + adapters dir + example
pack samples) and writes the AGENTS.md/CLAUDE.md pointer block. `add .`
gathers code + markdown + manifests + routes + git co-change in seconds.
Confirm with `ctx-optimize status --json` (nodes > 0) and one `query`.

## Monorepo — you MUST scan and confirm before you build

Never init a monorepo blind: one giant graph is wrong, and you don't know the
module list. Drive this exact loop — **step 1 is research, not a command.**

1. **Detect the build system FIRST** (before any scan). Look at the repo root
   for `*.sln`, `settings.gradle[.kts]`, a root `pom.xml` with `<modules>`,
   `nx.json` / `pnpm-workspace.yaml` / `package.json` `"workspaces"`,
   `go.work`, `Cargo.toml` `[workspace]`. Several may coexist in a polyglot
   monorepo — run every relevant parser and concatenate. Route through
   `./modules/index.md`. **Skipping this is how the wrong graph gets built:**
   `scan` mirrors FOLDERS, the build system defines MODULES, and where they
   disagree the build system is right.
2. **Scan (read-only):** `ctx-optimize scan --json` (`--depth N` if the tree
   is deep; default 5). It finds every project by build-file markers —
   nothing is written. Treat it as a CROSS-CHECK on step 1, not a substitute:
   it cannot group scattered folders, so a src/tests split appears as two
   modules and would sever the test→source call edges.
3. **Reconcile into `modules[]`.** For every logical unit the build system
   names, decide the shape: single-path `{"name","path"}` for an independent
   deployable, multi-path `{"name","paths":[...]}` for one module living in
   several folders (src + tests). Paths may glob. Schema: `./config-json.md`.
   **This grouping is the whole point of the research** — it is the one thing
   `scan` and `up` can never do for you.
4. **Show the user the FULL list** — every module, not a sample, with the
   shape you chose and why any were grouped. Ask them to confirm. If something
   is missing, re-scan deeper or add globs. Do NOT skip this and do NOT
   silently build a single graph.
5. **On their okay:** write `.ctxoptimize/config.json` with your reconciled
   `modules[]`, then `ctx-optimize init`. (`init --scan --yes` is the shortcut
   that writes the RAW scan list — correct only when step 1 found no grouping
   to do.)
6. **Gather:** `ctx-optimize add .` at the root fans out one worker per
   module in parallel (`--jobs N` to tune), building one store per module
   plus the root navigator (`modules.json` + `navigator.md`).
7. **Verify before declaring done:** `ctx-optimize status --json` (nodes > 0
   per module), then one `query` and one `card` on a symbol you expect. For a
   grouped module, confirm a test→source edge resolved — that is the proof
   the grouping worked.

## Multi-project repos — the build system defines the module (not folders)

`scan` finds one module per build file, mirroring folders. That is wrong when
the BUILD SYSTEM groups scattered folders into one logical module — the classic
case being .NET (`src/Billing/Billing.csproj` + `tests/Billing.Tests/…` are ONE
module in two top-level folders), and any Gradle/Maven/Nx project whose test dir
is separate. Splitting them into two stores severs the test→source call edges.

**This is YOUR job, not the binary's** — the binary stays deterministic and only
consumes explicit config; you read the manifest and derive the grouping, then
write `modules[]` into `.ctxoptimize/config.json`. Each build system has its own
parser asset — do NOT improvise:

- **How the config file works (schema, the two module shapes)** →
  `./config-json.md`
- **Detect the build system → parse it → group src+tests** →
  `./modules/index.md`, which routes to the exact parser:
  - `.sln` / `.csproj` → `./modules/dotnet-sln.md`
  - `settings.gradle(.kts)` → `./modules/gradle.md`
  - reactor `pom.xml` → `./modules/maven.md`
  - Nx / pnpm / yarn / npm workspaces → `./modules/js-workspaces.md`
  - `go.work` / Cargo workspace / no manifest → `./modules/naming-fallback.md`

The shape you emit per group: **multi-path** `{"name","paths":[src,tests]}` when
source and tests are split (they gather into one store, calls resolve), else
single-path `{"name","path"}` for a self-contained deployable. Always show the
user the grouping you inferred before writing — you own the guess, they own the
final list.

## After onboarding

- Verify: `status --json`, then a `query` — cite a real hit back to the user.
- Customize if the graph misses their routes / deps / k8s / language →
  `./references/customize.md` (check `routes/manifests/languages list` first).
- Non-code sources (DB, docs, queues) → `./references/adapters.md`.
- Share the store with the team → `./references/push-pull.md`.
- Querying the built monorepo (scope-follows-cwd, navigator, merge) →
  `./references/multi-module.md`. Onboarding builds it; that guide drives it.
- Interactive setup instead of the CLI? `ctx-optimize serve` → Repos tab
  onboards, re-gathers, and removes repos from the dashboard
  (`./references/dashboard.md`).
