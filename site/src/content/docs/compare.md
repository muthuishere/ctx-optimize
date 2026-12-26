---
title: Compared with other tools
description: "Features compared with Graphify, CodeGraph, SpannerCG, GitNexus and CodeGraphContext, including where they are ahead."
---

Also below: [Serena](https://github.com/oraios/serena) · [potpie](https://github.com/potpie-ai/potpie).

ctx-optimize is a Go CLI plus an agent skill: no server needed, no model in the gather, no MCP.

## Features

All of these build a code graph. They differ in what they do around it. This table is about features only, checked on 2026-12-22 against each project's current source and documentation. **"Not found" means we searched and could not confirm it, not that the tool cannot do it.** Projects move fast; check theirs. The Monorepos row was added on 2026-12-25 from slightly older checkouts, [listed here](https://github.com/muthuishere/ctx-optimize/blob/main/docs/compare-evidence-2026-12-22.md).

[Graphify](https://github.com/safishamsi/graphify) `2229fd5` (0.9.132) · [CodeGraph](https://github.com/colbymchenry/codegraph) `6b9839f` (1.6.7) · [SpannerCG](https://github.com/cloudspannerecosystem/spannercg) `0be8aa4` (0.1.19, derived from CodeGraph) · [GitNexus](https://github.com/abhigyanpatwari/GitNexus) `38461ce` · [CodeGraphContext](https://github.com/Shashankss1205/CodeGraphContext) `2148986` (0.6.15)

| | ctx-optimize | Graphify | CodeGraph | SpannerCG | GitNexus | CodeGraphContext |
|---|---|---|---|---|---|---|
| Code graph | yes; CLI + skill | yes; CLI, skill, MCP | yes; MCP, CLI | yes; MCP, CLI, skill | yes; CLI, MCP, skills, web UI | yes; CLI, MCP, HTTP |
| Shared team graph | yes: [self-hosted server](/ctx-optimize/team-server/), or your own push/pull scripts | yes: committed graph, self-hosted or hosted MCP | not found (hosted product announced) | yes: central Cloud Spanner graph | yes: self-hosted server; SaaS offered | yes: graph bundles, registry, remote database |
| Compiler-accurate edges | no; names resolved from tree-sitter | not found | not found | yes, with SCIP files, for some languages | not found; own type inference | opt-in SCIP, some languages |
| Plain-English lookup | lexical, no embeddings | lexical; your agent expands terms | lexical full-text | lexical full-text | lexical; optional embeddings | keyword; an LLM writes queries in the web view |
| Non-code sources | 9 live connectors (databases, Kafka, NATS, S3, OpenAPI), Markdown, your adapters | Postgres, SQL, documents, PDF, Office, images, audio, video, URLs | in-repo Terraform, config keys, SQL maps, routes | in-repo Terraform, SQL maps, some config | Markdown, notebooks, API spec files | MySQL, Cassandra, Redis schemas, Terraform, build files |
| Tool-output compression | yes, off by default | not found | not found | not found | not found | not found |
| Image shrink | yes, off by default | not found | not found | not found | not found | not found |
| Delegation agents | yes, off by default | partly: its skill hands indexing to subagents | not found | not found | partly: its review skill ships reviewer prompts and runs subagents | not found |
| Large-read gate | yes, by size, off by default | partly: hooks steer reads and searches to the graph; strict mode refuses once | not found; a prompt hook adds graph context | not found; a prompt hook adds graph context | not found; search hooks add graph context | not found |
| Monorepos | one committed config that a scan writes; a store per module; questions from the root cover all modules | build per subfolder, then merge the graphs | an index per sub-project; the agent passes its path | an index per sub-project; the agent passes its path | repository groups | finds the index folders of sub-projects |
| Hosts | Claude Code, opencode, Devin, agy (experimental), Codex, Copilot | 20+ assistants | 18 named | 8 named | 8+ and any MCP client | many, by setup wizard |
| Runtime needed | one Go binary | Python; no key for code only | bundled runtime, SQLite | Node; Cloud Spanner, or Spanner Omni in Docker for a shared graph | Node, embedded database | Python, embedded or server graph database |
| License | MIT | Apache-2.0 | MIT | MIT | PolyForm Noncommercial | MIT |

All five of the others limit or compact the size of their own answers; we did not find any of them shortening other tools' output or shrinking the images an agent reads.

What compression, images, delegation and the gate do on each of our hosts differs: [what works on which host](/ctx-optimize/limits/#what-works-on-which-host). Some of our column is new in 0.22.0. We have not shown a lower total bill: in a test of 30 short Claude Code sessions (15 with everything on, 15 without), the full product used about 6% more tokens and cost about 7% more ([method and numbers](https://github.com/muthuishere/ctx-optimize/blob/main/docs/savings.md)). And when Claude Code runs tools from inside a script, those results are not compressed (from 0.22.0; v0.21.1 and earlier hand the script a preview).

### Where others are ahead

- **Team sharing:** SpannerCG, Graphify, GitNexus and CodeGraphContext ship a shared or served graph. So do we, as an [optional server](/ctx-optimize/team-server/) in your own bucket, or push and pull hooks with your own transport. Your local graph follows your branch and your edits; the server is there for repos you have not checked out.
- **Exact references:** SpannerCG and CodeGraphContext can use SCIP compiler indexes. We resolve by name and mark ambiguous ones.
- **Breadth of input:** Graphify takes documents, PDF, Office files, images, audio and video into the same graph.
- **Deeper analysis:** GitNexus offers optional data-flow and taint analysis, API route impact and rename.
- **Plain-English questions:** SpannerCG did better than us on its own Elasticsearch cases, and its `impact` found more callers in our small set. [Numbers](/ctx-optimize/benchmarks/#next-to-googles-spannercg-on-kubernetes).
- **Framework and cross-language links:** CodeGraph links routes to handlers across many web frameworks and bridges languages such as Swift and Objective-C.

Serena and potpie are a different shape (a language server over MCP; a Neo4j platform with agents) and are not in the table.

## Where the numbers are

**Newest: [ctx-optimize 0.25.0 and SpannerCG on Kubernetes](/ctx-optimize/benchmarks/#next-to-googles-spannercg-on-kubernetes), 25 December 2026.** The tables below are older.

Serena and potpie have no rows below — we have not run them, and an empty cell stays empty.

### Linux kernel · v6.9 · 144,011 files <span class="prov">ᴬ</span>

| | gather | query |
|---|---|---|
| ctx-optimize | <span class="win">118.2 s</span> — 2.85M nodes, 5.54M edges | <span class="lose">4.11 s</span> |
| CodeGraph | 289.9 s | <span class="win">0.98 s</span> |
| Graphify | 527.7 s | 22.8 s — only after raising its 512 MB cap |
| GitNexus | did not finish within 45 min | — |

On that run we built the graph 2.5× faster, and we are the only tool that produces a complete kernel graph. CodeGraph answered **~4.2× faster than we did** on that run: it seeks in SQLite, we loaded the whole graph every time. Since 0.25.0 `query` reads an index and a five-word question on this graph takes about 0.09 s; CodeGraph has not been rerun, so we state no new ratio. (An earlier version of this page said 0.79 s and 7.5×. That came from a single-word query against everyone else's full phrase; re-measured fairly on 2026-08-16 it is 0.98 s and 4.2×. The original figure is left in the result file so the error stays visible.)

### Small corpora · 253–1,474 files <span class="prov">ᴮ</span>

ctx-optimize leads all four tools on cold gather, warm re-gather, query and disk.

### Big repos · 723–10,142 files <span class="prov">ᴬ</span>

Cold gather: we lead all six. **Warm re-gather: we lost all six to CodeGraph**, 10–31× (v0.8.0; since 0.25.0 an update parses only changed files, not rerun against CodeGraph). Full tables on [benchmarks](/ctx-optimize/benchmarks/).

### Graded agent · gorilla/mux · gpt-4o-mini <span class="prov">ᶜ</span>

| | ctx-optimize | Graphify |
|---|---|---|
| Correct | <span class="win">67%</span> | 40% |
| Tool calls per session | <span class="win">15.0</span> | 26.0 |

---

ᴬ **Unpinned.** Kernel and big-repo runs predate our pinning harness and were measured on ctx-optimize v0.8.0–v0.12.0 (HEAD is v0.15.2); single run, not best-of-3. Being re-run — the drift runs against us, since v0.14 roughly halved gather. **Our column in that run included wiki generation**, which left the default path in v0.12 — so it measures work the tool no longer does. Re-measured on HEAD, the same kernel gather is **61.2 s median** (60.13 / 61.17 / 63.24, byte-identical output). Competitors have not been re-run, so we state no new ratio until they are.
ᴮ **Pin-verified** 2026-08-15 (CodeGraph `572d22bf`, Graphify `2fa6cd3d`, GitNexus `91b22676`), but recorded at load average 8.77.
ᶜ 12 questions × 3 runs, n = 36, no LLM judge, one small repo. [Transcripts](https://github.com/muthuishere/ctx-optimize/blob/main/proof/agent/RESULTS-QUALITY.md).

## Who to pick

| If you want | Take |
|---|---|
| MCP on every host today | CodeGraph |
| Fastest queries on a very large repo | CodeGraph (not re-measured since our 0.25.0) |
| Deepest Claude MCP (noncommercial) | GitNexus |
| Type-exact rename | Serena — LSP is more precise than any static graph, ours included |
| A funded Neo4j platform | potpie |
| One hosted graph for a whole team, with compiler-accurate references | SpannerCG |
| Documents, PDFs and media in the same graph as code | Graphify |
| An exact string | ripgrep — and your agent should still use it |
| One binary, no server needed, no model, cited `file:line`, and what your system talks to | <span class="win">ctx-optimize</span> |

What we will not claim: [limits](/ctx-optimize/limits/).
