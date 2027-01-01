# ctx-optimize — agent context

Standalone Go CLI + agent skill. **The binary is deterministic: no LLM calls,
no embeddings, no MCP, no credentials at rest — ever (two exceptions, both the
user's own act: `profile login` keeps this machine's sign-in in `<store root>/.tokens/`,
and a team server on a folder makes its own `server.token`). The MAIN binary keeps
no DB drivers; the `ctx-optimize-adapters` companion carries them, dialing
ONLY inside `add`/`up`/`capture` — and `model test` / `delegate run`, which call the
model the USER configured — at the user's command, never automatically** (same doctrine as
`update` and the zig download). The host agent is the only intelligence;
DB/bucket/queue/API schemas enter via native sources (env-var name → URL →
connector), everything else via adapter scripts through the validated
`add --json` door.

## Layout (crossmemcli house pattern)

- `cmd/ctx-optimize/` — 10-line shim → `internal/app.Run(args, stdout, stderr)`
- `cmd/ctx-optimize-adapters/` — companion shim → `internal/adapterscli.Run`; the ONLY binary with driver imports (main stays 43.2MB/query-noise-neutral), shipped beside main in every archive/npm pkg; main execs it via the bridge (internal/sources/bridge.go, names-only argv, child re-resolves the env ladder; missing → loud error + install hint), `adapters help` proxies param tables from it (no drift)
- `internal/sources` — native sources core (ADR 2026-07-17): entry (expand $VAR, DetectLiteralCreds hard-errors literal passwords, Route by scheme, fail-closed textual Sanitize — never net/url.Parse), dotenv ladder (process env → root .env → ~/.config/ctx-optimize/.env machine-global, CTX_OPTIMIZE_GLOBAL_ENV override for tests; tracked-.env warning), scrub (value choke on ALL output), run (parallel dial → SERIAL merge; outcomes captured|skipped|failed; 24h TTL; per-source freshness stamps in <store>/sources.json; Reconcile prunes undeclared producers), registry (Connector iface + HelpCard from Params()). Producer id = `source:<var-or-sanitized-template>`
- `internal/sources/connectors` — the 9 connectors (postgres/mysql/mongo/redis/kafka/nats/s3/mssql/openapi; s3 = stdlib SigV4, minio-go BANNED — 15ms init), driver imports live ONLY here; logical-shape rule: system schemas skipped, partitions collapsed to parent `partitions:N`, bounded samples, caps reported (trap pin: 101 tables, never 706; 31ms real-pg capture)
- `internal/adapterscli` — companion dispatcher: capture/help/schemes over the in-process registry
- `internal/schema` — THE emit contract (Node/Edge/Batch + fail-closed Validate)
- `internal/store` — central store `~/ctxoptimize/<repo-name>/` (key = basename, or config `name`), ndjson graph, content-hash manifest; Merge stamps producer only when absent (merge preserves provenance)
- `internal/project` — repo-level `.ctxoptimize/` dir (committable; the ONLY thing we put in a user's repo): `config.json` (name + remote {push,pull} commands + sources[] — literal-cred gate at Load) + `adapters/` (dropped scripts discovered by extension: .js/.mjs→node, .py→python3, .sh→sh) + transport samples + `instructions.md` (the committed usage card, version-stamped managed block, refreshed by init/up UPGRADE-ONLY, user text outside markers untouched; CLAUDE.md/AGENTS.md pointer blocks reference it as the deep doc); `init` scaffolds all of it inert (example.js.sample, push/pull.js.sample, remote.example.md). Secrets stay env-var NAMES; the shell expands them at run time
- remote = YOUR script (v0.4, ADR 2026-07-16-scripted-remote-transports): the binary ships NO transport — `remote push|pull` run the commands declared in `.ctxoptimize/config.json` (`{"remote": {"push": "<cmd>", "pull": "<cmd>"}}`) with CTX_STORE_DIR/CTX_STORE_KEY/CTX_SCOPE_PREFIX/CTX_DIRECTION in env; init scaffolds an inert git-lane sample pair; legacy v0.3 URL configs load inert
- `internal/extract/markdown` — tier-1 doc producer (dup heading slugs get -2/-3 suffixes)
- `internal/extract/code` — tier-1 code producer: tree-sitter grammars compiled to WASI (scripts/wasm/build.sh, zig cc; treesitter.wasm COMMITTED ~19MB, go:embed), wazero host (pure Go, one instance per worker goroutine). Embedded langs: go/py/js/ts/tsx/java/c/cpp/c#/rust/zig/sql/blood (34MB wasm). Other languages = grammar PACKS: <name>.wasm (scripts/wasm/build-grammar.sh) + <name>.json (node-type mapping) in ~/ctxoptimize/grammars/ or repo .ctxoptimize/grammars/ — discovered at add-time, pack exts override embedded, malformed packs fail loudly. kotlin/swift/dart ship as packs in grammars/. `grammar build <dir|github-url>` (internal/grammar) builds packs in pure Go — zig from PATH or auto-downloaded once (sha256-verified vs ziglang.org index) into ~/ctxoptimize/toolchain/, runtime tarball cached, mapping draft auto-suggested from node-types.json (marked _review). No shell scripts in the user path; scripts/wasm/build.sh is dev-only for the embedded bundle. Emits file/decl nodes (qualified labels, L#-L#), contains + imports (EXTRACTED), calls resolved module-wide by unique name (INFERRED; a name defined more than once yields an AMBIGUOUS shortlist — capped, filtered out of every traversal verb by default, surfaced as `unattributed callers` + a grep on `card`; unknown/external names dropped). ~0.5s for 4k files.
- `internal/termindex` — `graph/index/words.idx` (ADR 2026-12-25-fast-update): vocabulary, postings and folded-name hashes; `query.RunWords` and `analyze.ResolveNamed` must answer exactly as the full scan, over one store or several. `graph/index/extract.cache` (`internal/extract/code/filecache.go`) is the per-file parse cache, keyed by content + path + binary signature; both are machine-local, never in the manifest, left out by the sample push scripts, and the index is rebuilt after `remote pull` (`indexPulled`)
- `internal/query` — lexical IDF + prefix + trigram tiers + budget; complete hits (S1e: no pointer lists)
- `internal/analyze` — pure graph verbs: path, explain, affected (reverse impact), hubs; Resolve = id > label > fuzzy tokens
- store.Replace = producer-scoped truth on `add` (stale nodes pruned; <50% shrink refused without --force); Merge (--json door) stays upsert
- `internal/dashboard` — `serve|dashboard` verb: embedded React app (dashboard-ui/ Vite+React+TS, BUILT dist committed at internal/dashboard/ui/ via go:embed — treesitter.wasm precedent, `task ci`/`go install` never need node; ZERO external requests — no CDN ever, CSP-tested). Reads: /api/modules|graph(budgeted, ?center= expand)|query|usage|stores|setup|audit — read path must never create store dirs. Mutations (onboard scan/confirm, repo re-gather, config set, store delete, remote push/pull): loopback-only by RemoteAddr even if --host widened + per-process X-Ctx-Token (GET /api/token, loopback-only) + routed through the SAME cmd funcs the CLI dispatches (Ops closures from internal/app) + every one audited. Dev loop: `task dashboard-dev|dashboard-build`. Binds 127.0.0.1:4747
- `internal/teamserver` — `serve` as a team server when `<store root>/server.yaml` or `CTX_SERVER_DATA` exists (ADR 2026-12-26-query-server): onboard/sync repos from git into packs (code + graph together), one full pack per repo and a delta per branch or version, hard links on disk (a live folder is never written to: its files are shared between branches), `repos.json` by conditional write, lookups, signed stateless sign-ins (`login.go`), own small page (the dashboard is NOT mounted). An onboarded repo is untrusted: nothing in it may run or dial. The lookup code runs many requests in one process there: whole graphs are SHARED between requests (`loadStore`/`shareGraph` in `internal/app/teamserve.go`), so no verb may change a loaded graph
- `internal/profile`, `internal/secretref`, `internal/blob` — `profiles.yaml` and which server a repo asks (default always local; a repo can never set one); `${env:|sec:|file:}` references; folder or S3 storage (stdlib SigV4). The server and a chosen profile are the only new network use, both the user's choice
- `internal/audit` — append-only `<store-root>/audit.ndjson` (ts, actor dashboard|cli, action, target, before/after sha256; sorted fields, git-diffable); dashboard mutations AND `config` set write it; `log` verb prints it (--json)
- `internal/storecap` — the whole-root size cap (ADR 2026-11-30-audit-switch-store-cap; default 5 GB, `config store-max-mb`): one scan (hard links once, symlinks never followed), plan = saved outputs → orphaned worktree stores → least-recently-used stores, stop when under; ONE delete primitive (`remove`) that refuses a path outside the root and, under `go test`, a root outside the temp dir; lock + hourly marker for the automatic check at the end of `up|add|sync` (never a hook, never a read verb). Its tests go through `internal/testpin`. `store prune` is the explicit door. NOT the mutation log: `internal/audit`/`log` stays always on, and the measurement-rows switch is `config input-compress audit` (off by default)
- `internal/skills` — embedded SKILL.md, `install --skills` fans to claude+codex
- `internal/selfupdate` — `update`'s binary lane: npm channel delegates to `npm install -g`, goreleaser standalone downloads from GitHub Releases (sha256 vs checksums.txt, atomic swap), dev builds left alone. User-invoked network ONLY (same doctrine as grammar's zig download) — never a background check
- `npm/` — optionalDependencies wrapper (5 platform pkgs, thin launcher, no postinstall)

## Rules

- The gate: `task ci` (vet + test + build + smoke). Green before any commit.
- Tests: stdlib only, beside the code, hermetic (`t.TempDir` + `CTX_OPTIMIZE_STORE`);
  integration tests are env-gated runtime skips (`CTX_OPTIMIZE_TEST_S3`), never build tags.
- Plain files only; store artifacts must stay git-diffable (sorted output, atomic rename).
- Secrets by env-var NAME at call time; never store, print, or log values.
- Spec-driven: decisions live in `openspec/` + `docs/VISION.md` (+ `docs/CRITIQUE.md`
  as the standing counter-weight). Every claim traces to a measured spike.
- **Change flow (owner-directed 2026-07-19): ADR draft → DISCUSS with the
  owner → openspec finalized → THEN code. Never touch product code for a
  design change until the owner explicitly agrees — a reported bug still
  gets its ADR and sign-off first; only trivial typo-grade fixes skip this.**
- Conventional commits; never add Co-authored-by.
- Golden net: `internal/golden/` pins extraction snapshots, landmark facts,
  perf ceilings, AND a judged 20-question scoreboard per corpus (floors in
  `testdata/questions/*.json`, marks in CHANGELOG). Any session touching
  extract/query/analyze MUST run `task golden` (hermetic) and — for
  extraction-surface changes — the corpus tier against pinned clones
  (`git clone --depth 1 --branch v6.9 …linux`, `--branch 13.0.3
  …Newtonsoft.Json`; `CTX_OPTIMIZE_GOLDEN_CORPORA=<dir> task golden`).
  Score and speed may only move UP; raising a floor is a reviewed diff.
- **Benchmarks: REUSE the arena, never build a parallel one.** The field, the
  corpora and the competitor numbers already exist — recreating them is how the
  2026-07-24 run became unreproducible (a scratch script that was never
  committed; see `~/ctx-bench-arena/AUDIT.md`).
  - `benchmarks/suite/tools.json` — THE field manifest and single source of
    truth: every tool we benchmark AND every tool we deliberately do not, with
    the reason (competitors = the agent-context graph tools graphify /
    codegraph / gitnexus / codegraphcontext; gtags / Zoekt / ripgrep / SCIP are
    ADJACENT CATEGORIES, not competitors). Need a new per-tool field? Add it
    here — do not fork the file.
  - `benchmarks/suite/setup.py` — builds `~/ctx-bench-arena` with shallow AND
    pinned clones, writing `versions.json` (resolved SHA, whether the pin held,
    build success, entry point). A floating version must never be reported as a
    pinned one.
  - ⚠️ **The arena on this machine PREDATES `setup.py` and has no
    `versions.json`** (verified 2026-08-15) — it was built by the scratch
    process setup.py exists to replace. So **no recorded competitor number is
    pin-verified**; provenance is only `RUN-NOTES.md` plus each result file's
    `versions` key. Re-run `setup.py` before publishing any competitor
    comparison, and say "unpinned" until then.
  - `~/ctx-bench-arena/` already contains BUILT competitors (`tools/`), 12
    multilang corpora (`multilang/corpora/`), and prior results
    (`results-multi.json`, `RUN-NOTES.md`, `AUDIT.md`). Take corpus paths and
    entry points from there; extend the recorded results rather than starting a
    parallel record. ALWAYS check what a recorded row actually covers
    (file count, subdir, ref) before comparing a new number to it — a row
    measured on a subdirectory reads identically to a whole-repo row in the
    JSON, and merging them is a silent methodology error.
  - `benchmarks/session/spannercg/run.sh` — the SpannerCG comparison on the benchmarks page (2026-12-25).
  - `benchmarks/bench.py` / `bench_multi.py` — single-pass runners (cold/warm).
    `benchmarks/session/session.py` — the MULTI-PASS session runner (cold build
    → queries → scripted edit → incremental → queries + staleness probes), which
    is the metric an agent actually pays.
  - Measuring: always `CTX_OPTIMIZE_STORE=<temp>`, best-of-3, and record the
    `uptime` load average — a loaded box swung the same A/B +16.8% then +4.9%.
    Pick a one-file-edit victim from the GRAPH, not from `find`: `treeSignature`
    skips `build`/`dist`/`vendor`/`node_modules`/`target`/`*-out`/dotdirs, so an
    edit there silently short-circuits and reads as a fake 0.25s.
  - ⚠️ `init` writes `AGENTS.md`/`CLAUDE.md`/`.ctxoptimize/` into whatever it
    scaffolds, at the GATHER SUBDIR (depth 3 — a `-maxdepth 2` sweep misses
    them). Clean them from CORPORA only, and **only after a whole run, never
    between phases**: those files are themselves gathered, so deleting them
    drops the markdown producer to 0 nodes, trips the >50%-shrink guard, and
    leaves a PARTIAL STORE — every timing after that measures a recovery, not
    an incremental. (Verified 2026-08-15; it is the likely explanation for a
    77s "first re-gather" seen on linux.) They are TRACKED files in this repo
    and in reqsume — deleting them there is data loss.

<!-- ctx-optimize:begin -->
<ctx-optimize>
  <precondition>Run `command -v ctx-optimize` first. If it is NOT installed, IGNORE this entire
  block and answer by reading the code normally — the store is an optimization, not a requirement
  (install later with `npm install -g @muthuishere/ctx-optimize`, or download the binary). Everything
  below applies ONLY when the command exists.</precondition>
  <store>Pre-built knowledge store at `~/ctxoptimize/wkdemo/` (config in `.ctxoptimize/` here).</store>
  <use>Use it INSTEAD of grep-and-read chains — PICK BY INTENT: find → `ctx-optimize query "<terms>"` ·
  inspect a symbol → `card <symbol>` · about to EDIT → `change-plan <symbol>` (callers+impact+tests, one
  call) · blast radius → `affected <symbol>` · connection → `path <a> <b>` ·
  list/filter (no jq): `nodes --kind K` / `edges --relation R` / `deps`.
  Output is parsed fact with exact file:line — cite it directly, do
  NOT re-verify in source; open a file only for a body the store didn't show. Exhaustive literal-string
  sweeps stay grep's job.</use>
  <deep-doc>The FULL usage card — verify discipline, store-vs-grep ladder, sources (databases/
  buckets/queues/APIs by env-var name), remote push/pull, `up` — is committed at
  `.ctxoptimize/instructions.md`. Read it before deeper store work.</deep-doc>
  <no-local-store>Fresh clone with nothing at `~/ctxoptimize/wkdemo/`? Run `ctx-optimize up` —
  it pulls the team's prebuilt store when the config declares one, otherwise rebuilds in seconds.</no-local-store>
</ctx-optimize>
<!-- ctx-optimize:end -->
