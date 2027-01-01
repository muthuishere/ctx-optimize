# ctx-optimize

[![CI](https://github.com/muthuishere/ctx-optimize/actions/workflows/ci.yml/badge.svg)](https://github.com/muthuishere/ctx-optimize/actions/workflows/ci.yml)
[![npm](https://img.shields.io/npm/v/@muthuishere/ctx-optimize?logo=npm)](https://www.npmjs.com/package/@muthuishere/ctx-optimize)
[![Go Reference](https://pkg.go.dev/badge/github.com/muthuishere/ctx-optimize.svg)](https://pkg.go.dev/github.com/muthuishere/ctx-optimize)
[![license](https://img.shields.io/badge/license-MIT-green)](LICENSE)
[![Discord](https://img.shields.io/badge/AgentNexus-join%20the%20community-5865F2?logo=discord&logoColor=white)](https://discord.gg/V9C2kvHC8D)

**[muthuishere.github.io/ctx-optimize](https://muthuishere.github.io/ctx-optimize/)** — docs, demos, benchmarks, and the use-case tour.
**[Releases & changelog](CHANGELOG.md)** — what shipped in every version, newest first.

### Know what breaks before you change it.

**More than a code graph.** ctx-optimize works on your agent's context in five ways: a code knowledge graph, shorter
big text results, smaller images, cheaper subagents for delegated work, and a gate on whole reads of large files. The
graph is the base; the other four are **off until you switch them on**. Support differs on Claude Code, opencode,
Devin and agy (Google Antigravity CLI), and some of it is experimental:
[what works on which host](https://muthuishere.github.io/ctx-optimize/limits/#what-works-on-which-host). We have **not shown a
lower total bill**: in a test of 30 short Claude Code sessions (15 with everything on, 15 without), the full product used
about 6% more tokens and cost about 7% more ([docs/savings.md](docs/savings.md)). And when Claude Code runs tools from inside a script, those results are not
compressed (0.22.0 and later; v0.21.1 and earlier hand the script a preview).

One static Go binary gathers a repo — and, via native sources, its databases,
buckets, queues and APIs — into a local knowledge graph your agent answers
from in one call instead of a grep-and-read chain. On a graded benchmark it
answered **79% of "what calls this / what breaks if I change this" questions
correctly, against 29% for a grep-armed agent**. It indexes the **linux
kernel — 84,300 files — in about a minute** (61 s median on v0.15), and is the
only one of the four tools we tested that produces a usable kernel graph at all.
Deterministic: no LLM, no embeddings, no database, no MCP, no credentials at
rest. The only intelligence in the system is the agent you already run.

Where it does **not** win: `ripgrep` is faster at finding a string and better
at "where is X" (47% vs 42%), and CodeGraph answers free-text kernel queries
about 4× faster than we do (0.86s vs ~3.6s, measured side by side on
2026-08-16) — though on five kernel questions its top hit was
useful 0 times to our 4. Numbers for all of it in [Proof](#proof).

## Why

1. **Best at impact questions** — **79% vs 29%** (grep) and 42% (graphify) on
   8 graded "who calls this / what breaks" questions, 3 runs, n=36 per arm.
   Zero false claims and zero empty answers, in 15 tool calls per run against
   grep's 42.7. [Full method + failures](proof/agent/RESULTS-QUALITY.md).
2. **The agent finishes sooner even though each query is slower** — ripgrep
   answers a single lookup faster than we do (2.06s for `rg` on one kernel
   symbol against 2.96s for our free-text `query`, same machine, 2026-09-10).
   But an agent does not make one call: on the graded run it made **42.7 tool
   calls per question with grep against our 15.0** — grep, read a file, grep
   again, chase a caller, re-read. End to end it finished in **40.1s with
   ctx-optimize against 65.5s with grep, 1.6x faster overall**, and answered
   67% correctly against 35%. Per-call latency is not the unit; the question is.
3. **Fastest to build, by a wide margin** — linux v6.9 in **118.18s** vs
   CodeGraph's 289.86s and graphify's 527.72s; GitNexus did not finish in 45
   minutes. Those four were measured together, when our gather still generated
   the markdown wiki (off by default since v0.12); re-measured alone on v0.15
   our kernel gather is **61.2s** median. The competitors were not re-run, so
   no newer ratio is claimed. A 1,476-file repo in **0.648s** vs 5.123s / 1.323s / 10.649s. And
   the graph is the most complete: 2,849,719 nodes in 2.0GB, against
   CodeGraph's 1,838,442 in 4.1GB.
4. **Instant symbol lookup** — `card` on the kernel resolves an exact symbol in
   **under 20ms** (it was 1.8s), via a plain-text index that is 20% of the
   graph. Since v0.15.2 `affected` answers a blast radius from the same index:
   **3.5s → 7-95ms** on ordinary kernel walks, byte-identical output. Since v0.25.0 `query` and `change-plan` do too (Kubernetes: about 20 ms).
   A name that is nowhere in the graph still costs a full scan, to rank near names.
5. **Complete answers, not pointer lists** — `card` returns signature + doc +
   callers/callees with `file:line`, so the agent doesn't reopen the file.
   `change-plan` composes the whole "I'm about to edit X" answer — callers,
   blast radius, which tests to run (and when that list is incomplete) — in a single call. What we measured and
   kept: **impact-answer correctness**, onboarding traces, wall time. What we
   measured and dropped: token savings — Claude Code −0.2%, Codex +3.0%, so we
   don't claim it ([CRITIQUE.md](docs/CRITIQUE.md)).
6. **It maps the edges of the system, which no other tool we benchmarked does** —
   `boundaries` answers "what does this call out to, and what does it expose"
   in one command: external hosts, env vars with credentials flagged **by name**,
   spawned binaries, exposed routes — each with `file:line`. graphify, CodeGraph
   and GitNexus model none of it.

   ```
   $ ctx-optimize boundaries
   boundaries: 76 ports

   CONSUMES (what this system calls out to)
     config.env     30 · 30 external · 1 SENSITIVE · 3 dynamic
         OPENROUTER_API_KEY     INFERRED   SECRET  proof/agent/agent.mjs:L28 (+1 sites)
     network.http   17 · 17 external
         api.github.com         INFERRED    internal/app/app.go:L3149
     process.exec   12 · 12 external · 7 dynamic
         git                    AMBIGUOUS   internal/app/githistory_cli_test.go:L28 (+13 sites)

   PROVIDES (what this system exposes)
     network.http   17
         /api/graph             INFERRED    internal/dashboard/dashboard.go:L119

   UNRESOLVED  10 port(s) carry a dynamic identifier — os.Getenv(varName) and
               friends. The SITE is certain, the value is not.
   ```

   Read the tiers: a port list is a **floor, not a census**. `config.env` is
   INFERRED and `process.exec` is AMBIGUOUS because `os.Getenv(varName)` and
   `exec.Command(bin)` hide the value behind a variable — we report the site and
   refuse to invent the name. Two more limits worth stating: `scope` says
   `internal` or says nothing — there is no `external` value, because the join
   that would prove one compares consumed HOSTS against provided ROUTE PATHS
   and so has no input on the default rules; absence means "not proven
   internal", never "third-party". And `query` cannot retrieve
   these — use `boundaries` or `nodes --kind port`. `--json` carries the
   `otel.*` keys under their OpenTelemetry semconv names, so a static boundary
   joins a runtime trace on the same key.
7. **Your infrastructure goes in the graph too** — databases, buckets, queues
   and APIs enter by env-var **name**; the value is a URL and its scheme picks
   the connector. Nine of them: **postgres · mysql · mongodb · redis · kafka ·
   nats · s3 · mssql · openapi**. The secret value is never read into config,
   stored, or printed. [docs/sources.md](docs/sources.md)

   ```sh
   export BILLING_DB_URL='postgres://reader:$PG_PASS@db.internal:5432/billing'
   ctx-optimize add BILLING_DB_URL      # same door for s3, kafka, mongo, redis, nats, mssql, openapi
   ```
8. **Extensible without a fork** — languages are drop-in tree-sitter
   [grammar packs](docs/languages-packs.md) (12 embedded, `languages add` builds
   any other), external systems are [dropped scripts](docs/adapters.md) through
   one validated JSON door, and the [remote is your script](docs/remote-github.md).
   The store is plain sorted ndjson at `~/ctxoptimize/<repo>/` — diffable,
   portable, greppable.

## Install

**Already in Claude Code, Codex or Copilot? Paste this and it does the setup:**

```text
Install ctx-optimize for this repo and set yourself up to use it:
1. npm install -g @muthuishere/ctx-optimize
2. cd into the repo root and run: ctx-optimize up
3. run: ctx-optimize install --claude     (or --codex / --copilot, or plain
   `install` for every agent CLI you detect)
4. tell me to commit .ctxoptimize/ and the CLAUDE.md / AGENTS.md pointer block
   that `up` wrote, so my teammates' agents inherit it too

From now on answer my code questions with its verbs — query, card,
change-plan, affected, boundaries — instead of grep-and-read, and cite the
file:line it returns.
```

Every line is a command you could have typed. No `curl | sh`, nothing behind a
shortener: you can read what will run before an agent runs it.

The skill is **always installed globally** (`~/.claude/skills/` or
`~/.agents/skills/`) with a session hook; the agent flag only picks which agent
gets wired up. The one optional piece is the always-on rule added to your
**global** `~/.claude/CLAUDE.md` / `~/.codex/AGENTS.md` — that is what makes an
agent reach for the store unprompted. `ctx-optimize uninstall` removes all
three. `init` (or `up`, the first time in a repo) adds `.ctxoptimize/` and a pointer block in `CLAUDE.md` / `AGENTS.md` (the ones you already have; both if you have neither), all meant to be committed. Later `up` runs refresh only our own marked block in `.ctxoptimize/instructions.md` and add back any missing sample file.
Running `init` again refreshes the pointer blocks.

By hand:

```sh
npm install -g @muthuishere/ctx-optimize     # prebuilt binaries, macOS/Linux/Windows
go install github.com/muthuishere/ctx-optimize/cmd/ctx-optimize@latest   # or from source

ctx-optimize install     # skills + hooks for every agent CLI it detects
ctx-optimize install --enable-all   # ...plus compression, helper agents and the large-read gate
ctx-optimize update      # binary + skills + hooks; network only when YOU run it
```

`ctxo` is the short form: every command works as `ctxo <verb>` (same binary). npm installs it with the package; for a release binary or `go install`, `ctx-optimize install` creates it beside the binary (a symlink on macOS/Linux, `ctxo.cmd` on Windows).

## Shrink what your agent reads (optional, off by default)

```sh
ctx-optimize config input-compress on   # big tool results and images shrink before the model sees them; installs the hooks
```

Claude Code and Devin CLI since v0.18.0; other hosts differ, see [what works on which host](https://muthuishere.github.io/ctx-optimize/limits/#what-works-on-which-host). [Compression, images and switches](https://muthuishere.github.io/ctx-optimize/compression/).

Everything it writes is kept under one limit, 5% of the disk and at most 3 GB (`config store-max`); `ctx-optimize store` shows what takes the space. Each linked git worktree gets its own store since v0.18.0. `ctx-optimize code run` runs one read-only program instead of several process calls (Code Mode, since v0.16.0): [Code Mode](https://muthuishere.github.io/ctx-optimize/code-mode/). Per release: [what's new](https://muthuishere.github.io/ctx-optimize/whats-new/).

## Quick start

```sh
ctx-optimize up                        # the only onboarding verb: bootstraps config,
                                       # pulls the team store or gathers. Idempotent.
ctx-optimize query "refund flow"       # complete, citable hits under a token budget
ctx-optimize change-plan RefundService # callers + blast radius + which tests to run
ctx-optimize serve                     # → 127.0.0.1:4747, embedded dashboard, zero external requests
```

## What you ask it

| You want to… | Verb |
|---|---|
| find something by intent | `query "<terms>"` |
| inspect one symbol (signature, doc, callers, callees) | `card <symbol>` |
| edit safely — callers, impact, tests, co-change | `change-plan <symbol>` |
| blast radius of a change | `affected <symbol>` |
| how are these two connected | `path <a> <b>` |
| why does this node exist / where from | `explain <node>` |
| the load-bearing symbols | `hubs` |
| chain several of the above in one process, return only the filtered answer (import a shipped recipe: `ctx:edit`, `ctx:find`, `ctx:impact`, `ctx:orient`) | `code run - --input ... --json` ([docs/cli.md](docs/cli.md#code--one-program-instead-of-many-verb-calls)) |
| what this calls out to & exposes — hosts, env vars, secrets, spawned binaries, routes | `boundaries` |
| list & filter without jq | `nodes --kind K` · `edges --relation R` · `deps --scope dev` |
| add a database / bucket / queue / API | `add BILLING_DB_URL` |
| feed anything else in | `<your-script> \| add --json -` |
| re-gather code only / run adapters only | `sync` · `adapters run [name]` |
| is my store trustworthy right now | `fresh` · `status --json` |
| share it with the team | `remote push` / `remote pull` |
| combine or dump the graph | `merge a b --into all` · `export --format dot` |
| a human-readable wiki of the codebase | `wiki` |
| browse it | `serve` |
| (optional, off by default) check a configured ToolNexus decision / completion model | `model status` · `model test decision` ([docs/model.md](docs/model.md)) |

Full reference with when-and-why for each: [docs/cli.md](docs/cli.md).

## Proof

Apple M5 Pro (18 cores, 48 GB). ctx-optimize on the build that became
v0.13.0, graphify 0.9.12,
CodeGraph 1.5.0, GitNexus 1.6.9, ast-grep 0.45.0, ripgrep 15.2.0. Each tool on
its own fastest deterministic path, no LLM anywhere. Cold gather best-of-3,
query median-of-5.

| corpus | ctx-optimize | CodeGraph | graphify | GitNexus |
|---|---|---|---|---|
| **linux v6.9** · 84,300 files | **118.18s** / 4,039ms | 289.86s / **880ms** | 527.72s / 22,799ms\* | **did not finish** (>45 min) |
| graphify-src · 1,476 files | **0.648s** / 27ms | 1.323s / 101ms | 5.123s / 373ms | 10.649s / 779ms |
| ctx-optimize-src · 409 files | **0.326s** / 12ms | 0.762s / — | 1.352s / 120ms | 12.85s / — |
| flask · 344 files | **0.314s** / 12ms | 0.438s / 102ms | 0.845s / 106ms | 6.355s / 794ms |
| gin · 253 files | **0.342s** / 11ms | 0.593s / — | 0.777s / 110ms | 7.56s / — |

Kernel gather on v0.15, re-measured alone on 2026-09-09: **61.2s median**
(60.13 / 61.17 / 63.24, byte-identical output). The 118.18s row above was taken
when our gather still built the markdown wiki; the other columns were not re-run
alongside, so the row is kept as recorded rather than mixed with a newer number.

*gather / free-text query. `—` = not measured. GitNexus burned 137 CPU-minutes
with a 36 GB heap on the kernel and produced no index; that is recorded as a
non-finish, not as a win for anyone.*

On the kernel, ctx-optimize emits **2,849,719 nodes in a 2.0 GB store**;
CodeGraph 1,838,442 in 4.1 GB; graphify 910,778 in 3.1 GB.

**Where we lose: free-text query LATENCY at scale.** CodeGraph answers a kernel
query about 4.2× faster than we do — 0.86s against 3.64s median on the five
questions below, measured side by side — because 54% of their 4.1 GB is
B-tree index. (An earlier draft said 536ms; that was CodeGraph answering a
single word while every other tool answered the full phrase. Fixed in the
harness.) They are faster and, on the five kernel questions below, less useful:
Ours is 20%, and it currently accelerates exact symbol lookup only — `card` on
the kernel went 1.8s → **under 20ms** — not the lexical ranking `query` runs. A
postings index for `query` is not built and not claimed.

\* **graphify cannot query the kernel graph at default settings.** It builds
the 1.2 GB `graph.json`, then querying it fails with `exceeds
536_870_912-byte cap`. The 22,799ms is only reachable after raising
`GRAPHIFY_MAX_GRAPH_BYTES` by hand.

### Query: speed *and* relevance, on the same questions

Five real kernel questions, linux v6.9, median of 3. Grading rule, applied
identically: **does the top hit name a symbol actually related to the question,
with `file:line`?** The hit is shown so you can judge it yourself.

| question | ctx-optimize | CodeGraph | graphify |
|---|---|---|---|
| mq deadline dispatch request | **3.20s** ✅ `dd_dispatch_prio_aged_requests` block/mq-deadline.c:564 | 0.99s ❌ `struct request` | 23.10s ❌ `u64` |
| ext4 write iter | **3.28s** ✅ `ext4_buffered_write_iter` fs/ext4/file.c:285 | 0.90s ❌ `function iter` | 22.45s ❌ `u32` |
| spinlock irqsave | **3.64s** ✅ `__raw_spin_lock_irqsave` | 0.66s ❌ `type_alias SpinLock` | 23.07s ❌ `u32` |
| tcp congestion control | **3.79s** ✅ `proc_tcp_available_congestion_control` | 0.86s ❌ `struct tcp` | 23.69s ❌ `u64` |
| page allocation failure | 4.31s ❌ `enum …` | 0.85s ❌ `constant page` | 22.77s ❌ `kcalloc()` |
| **median / useful top hit** | **3.64s · 4 of 5** | 0.86s · **0 of 5** | 23.07s · **0 of 5** |

ripgrep returns matching **lines** for these, sooner than any graph — genuinely
useful, a different artifact, so it isn't scored against a symbol rule.

**CodeGraph is 4.2× faster and got none of them.** FTS5 OR-matches each word and
ranks by frequency, so a multi-word question returns the generic struct literally
named `request` / `tcp` / `spinlock`. graphify returns `u64`/`u32` from
`netfilter/x_tables.h` for four different questions — a constant, not an answer.

We are the slowest graph tool that answers the question. Caveats: this is a
5-question judged sample against a stated rule, not a blind graded run like the
one below — and **we got one of five wrong too.**

> **The CodeGraph column was re-measured on 2026-08-16 and these numbers
> replace the earlier ones.** The first harness passed only the FIRST WORD of
> each question to CodeGraph while every other tool got the whole phrase, so
> its timings were taken on an easier question than ours — the bug is recorded
> at `benchmarks/bench_multi.py`'s codegraph spec. Re-run against the same
> pinned index (sha `572d22bf`, `versions.json pinned:true`) with the full
> phrase, its median moves 0.79s → 0.86s and the ratio 4.7× → 4.2×. Its
> ANSWERS are unchanged: still `struct request`, `function iter`,
> `type_alias SpinLock`, `struct tcp` — 0 of 5.
>
> Our column was re-taken at the same time on a machine at load average 15.5,
> so if anything it is pessimistic. Neither column is a quiet-box number.

### Answer quality — graded, not asserted

gorilla/mux, 12 hand-verified questions, 3 runs, n=36 answers per arm,
`gpt-4o-mini`. Scored deterministically against expected facts; the grader
never sees which arm produced the answer.

| | shell (ripgrep) | **ctx-optimize** | graphify |
|---|--:|--:|--:|
| **correctness** | 35% | **67%** | 40% |
| · impact — "who calls this" (8q) | 29% | **79%** | 42% |
| · locate — "where is X" (4q) | **47%** | 42% | 36% |
| false claims | 0 | **0** | 1 |
| empty answers | 4 | **0** | 0 |
| tool calls / run | 42.7 | **15.0** | 26.0 |
| cost / run | $0.0051 | **$0.0040** | $0.0070 |

**grep wins "where is X". We win "what breaks if I change it."** Two caveats
that ride with these numbers: part of the gap is cheap-model weakness rather
than a tool ceiling — re-run on a frontier model before quoting it as a
ceiling — and a known defect (ambiguous method names collapse the call graph)
means the 79% was scored *despite* a live bug, not because the graph is
complete. Method, every failure, and the defects:
[proof/agent/RESULTS-QUALITY.md](proof/agent/RESULTS-QUALITY.md).

### ripgrep is faster than us, and that's fine

On raw latency, grep-class tools win: on flask, **ripgrep 11ms and ast-grep
17ms vs our 12ms** (plain grep: 253ms); on graphify-src, rg 23ms and ast-grep
56ms vs our 27ms. It's true and it isn't the point: ripgrep returns **matching
lines**; ctx-optimize returns a **resolved symbol** — signature, callers,
callees, blast radius, each with `file:line`. `rg` cannot answer "who calls
this". Exhaustive literal-string sweeps stay grep's job, and we tell agents
exactly that in the shipped instructions card.

Raw data and methodology: [`benchmarks/`](benchmarks/). Agent-level harness
(same model, three ways, provider's own accounting) and the model ladder:
[`proof/agent/`](proof/agent/) — reproducible from a clean runner via
[`.github/workflows/benchmark.yml`](.github/workflows/benchmark.yml).

## Worktrees

Each linked git worktree has its own store, `~/ctxoptimize/<name>--wt-<id>` (`<name>` is the main checkout's store name, `<id>` git's worktree id), so a worktree on another commit never reads or overwrites the main checkout's graph, and `up`/`fresh` judge the tree you are in. The main checkout's store is never touched from a worktree. A new worktree does not gather from scratch: for each module (and the root residual) it starts from a sibling store of the same repo, the main checkout's first, when git proves the module's paths are the same (`git diff` between the store's recorded HEAD and this HEAD is empty, neither checkout has an uncommitted or untracked change there, the ignore rules, packs and boundary rules are the same). At the same commit the graph and index files are hardlinked (no time, no extra disk); at another commit they are copied and only the git-history lane re-runs, so the result is byte-identical to a cold gather. `up` prints `reused (linked|copied) from <store>` for each module it took. Usage, feedback, metrics and the manifest are never shared. When worktrees are removed, `ctx-optimize store gc` lists the stores whose checkout is gone (dry run; `--yes` deletes, audited), and `up` prints one line naming how many this repo has.

## More

[CLI reference](docs/cli.md) · [monorepos](docs/monorepos.md) ·
[native sources](docs/sources.md) · [optional models](docs/model.md) · [sharing the store](docs/remote-github.md) ·
[custom adapters](docs/adapters.md) · [grammar & route packs](docs/languages-packs.md) ·
[agent integration](docs/agents.md) · [cookbook](docs/cookbook.md) ·
[troubleshooting](docs/troubleshooting.md) ·
[design & lineage](docs/design.md) · [vision](docs/VISION.md) ·
[standing critique](docs/CRITIQUE.md)

## Community & license

Questions, bugs, or you built something with it? Join
**[AgentNexus](https://discord.gg/V9C2kvHC8D)** — a Discord for people building
with AI agents, `#ctx-optimize` channel.

MIT © 2026 Muthukumaran Navaneethakrishnan · made by [muthuishere](https://github.com/muthuishere).
