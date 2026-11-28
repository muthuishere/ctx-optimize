# ADR 36 — run repowise-bench's benchmark on ours; change nothing on theirs

Status: DRAFT — owner direction 2026-09-14: **no changes to repowise-bench, no
MCP, ever.** Fix ctx-optimize until it wins their protocol as shipped.
Follows: `compact-run-evidence-projection/research-2026-09-14.md` §5a
("ctx-optimize is absent from the only independent benchmark of the category").

## Why

`repowise-dev/repowise-bench` is the only third-party harness in our category
with public arms, pinned commits, pre-registrations and published losing rows.
Its Codex table (48 django questions, `gpt-5.6-sol`) is the number the field
quotes: repowise −31.6% output tokens vs a bare agent, CodeGraph −24.4%, Serena
−14.8%, Graphify −8.9%, code-review-graph −6.0%. ctx-optimize is not in it.
Publishing our own comparison instead (ADR 33 action 5) would be the
self-graded benchmark this field distrusts. Entering theirs is the honest move.

## Owner direction (2026-09-14) — supersedes the harness-patch plan below

1. **repowise-bench is not modified.** The ~65-line `cli:` harness patch was
   reverted in the local clone (`b7b8e69`); the clone now differs from upstream
   only by `configs/arms.d/ctx-optimize.yaml`, the arm page, the smoke config
   and its results.
2. **No MCP.** `2026-08-16-never-mcp-local-is-the-path` stands.
3. **Their benchmark is added to OUR arena**, not the other way round: their
   48 django questions, pinned commit `3b161e60964a`, Codex + `gpt-5.6-sol`,
   `NEUTRAL_COACHING` wording, output tokens as the metric, sign test vs a bare
   agent. It becomes a tier of `benchmarks/` beside `session/`.
4. **The work is product-side**: ADR 35 lists what the gate exposed as wrong in
   ctx-optimize. The target is to be first on that protocol — beat repowise's
   −31.6% — before anything is said publicly.

Consequence recorded honestly: their harness as shipped builds an index and
coaches only MCP arms, so it cannot measure a CLI tool without a patch. Our
number therefore comes from our reproduction of their protocol, and is labelled
that way, never as a repowise-bench row.

## What was done (2026-09-14, before the direction above)

Local clone at `~/ctx-bench-arena/repowise-bench`, branch `arm/ctx-optimize`,
commit `5b12031`. Not pushed.

1. **A `cli:` arm type.** Their harness only knew MCP servers; we are never MCP
   (`2026-08-16-never-mcp-local-is-the-path`). Patch, ~65 lines:
   - `Arm.cli` / `uses_cli`; `NEUTRAL_CLI_COACHING` = their `NEUTRAL_COACHING`
     sentence for sentence, "server/tools" → "command-line tool/commands",
     ToolSearch paragraph → "Run these commands in your shell."
   - CLI arms build their index through the same `ensure_arm_index`.
   - `arm_exercised` for a CLI arm = the executable appears in Codex's own
     `command_execution` log.
   - `BENCH_JUDGE_CLAUDE_HOME`: macOS keeps the Claude credential in the
     keychain, so their isolated judge home cannot authenticate.
2. **The arm** `configs/arms.d/ctx-optimize.yaml`: 13 read-only commands under
   their allowlist rule, every exclusion named; no hooks (same rule as
   `repowise-hooks`); index `init --instructions NONE && add .` —
   `--instructions NONE` is required or `init` writes an `AGENTS.md` that Codex
   auto-loads, which is standing context no other arm gets.
3. **Arm page** `head-to-head/arms/ctx-optimize.md` in their format, traps first.
4. **Gate** `configs/layerb_codex_ctxoptimize_smoke_django.yaml`: 2 arms ×
   django_014 (symbol lookup) + django_017 (multi-hop), django @ `3b161e60964a`
   (their pinned commit), 0 errors, $0.26.

| question | arm | exercised | output tokens | calls | judge |
|---|---|---:|---:|---:|---:|
| django_014 | c0-bare | – | 1,858 | 7 | 9.2 |
| django_014 | ctx-optimize | yes | **1,292 (−30.5%)** | 4 | 9.0 |
| django_017 | c0-bare | – | 1,707 | 6 | 9.2 |
| django_017 | ctx-optimize | yes | 1,935 (+13.3%) | 8 | 8.8 |

n=2. Not a claim. Cold index, best of 3, empty store: **1.93 s** for 7,029
files / 48,992 nodes, load average 5.8, this Mac — not comparable to their
build-cost curve (different machine).

## Findings from the gate

- **F1 — our bug:** one in-cell `query` returned 0 bytes, exit 0. → **ADR 35**.
  Blocks any published number.
- **F2 — their harness, worth an upstream issue:** `swe_qa_runner` refuses to
  *import* without a repowise source checkout (`REPOWISE_ROOT`) and a repowise
  console script (`REPOWISE_EXE`), even when no repowise arm is in the run. A
  third party must clone repowise and stub its binary (we used a stub exiting
  97, so any accidental call fails loudly).
- **F3 — measurement trap:** `add` short-circuits on an unchanged tree, so the
  harness-timed build read 0.2 s after our preflight. Build times must come from
  an empty store.
- **F4 — Claude Code arm not supported yet:** the Claude runner appends
  `client_tools` to `--allowed-tools` only for MCP arms, and Bash is off for
  SWE-QA. A CLI arm there needs `Bash(ctx-optimize:*)` allowlisted — a second
  harness patch, and a parity argument (it is Bash, narrowly) to make upstream.

## Decisions proposed

*D1–D5 below predate the owner direction; D4 (upstream) is dropped, D1–D3 apply
to the in-arena reproduction.*

- **D1 — Codex first, then Claude Code.** Codex is their headline instrument and
  the shell is native there, so the arm adds no surface the control lacks.
  Claude Code is where MCP arms went uncalled (code-review-graph 0/15), which is
  our plausible edge — measured second, with its own pre-registration.
- **D2 — pre-register before spending.** Commit
  `configs/layerb_codex_ctxoptimize.PREREGISTRATION.md` (reading rule, n=48, the
  sign test they use, arm-order randomisation to address their −0.487 cache
  confound, what counts as exercised, what invalidates a cell) *before* the run.
- **D3 — publish the loss too.** The arm page carries every row including
  F1 and any loss, in their format. No ctx-optimize marketing surface quotes a
  repowise-bench number until the upstream PR is merged or explicitly declined.
- **D4 — upstream is owner-gated.** Opening the PR and the F2 issue on
  `repowise-dev/repowise-bench` is outward-facing: owner says go.
- **D5 — the bench stays in the arena.** Clone lives at
  `~/ctx-bench-arena/repowise-bench`, recorded in
  `benchmarks/suite/tools.json` as the external harness we enter, not a
  parallel arena (CLAUDE.md benchmarks rule).

## Impact

- No product code in this change. Product changes it triggers go through ADR 35.
- Repo: `benchmarks/suite/tools.json` entry for repowise-bench (task 4.1).
- Spend: full Codex run ≈ 48 × 2 cells × ~$0.07 ≈ $7 at the gate's rate.
