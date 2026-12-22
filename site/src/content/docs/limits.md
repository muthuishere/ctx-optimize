---
title: What we do not claim
description: "The sentences we will not print. Each one died on a measurement, or was never ours."
---

## We do not save you 79× tokens

The category’s number. Independent 2026-08 session bench: **nobody hit 60%**. JetBrains on rtk: advertised 60–90%, measured **more expensive**. Us: **−0.2%** Claude Code, **+3.0%** Codex. A thin mini harness did cut tokens (−36%, 4 questions). That is not “saves tokens.” What moves every time is **15 tool calls vs 43**.

## We are not the fastest query at kernel scale

CodeGraph answers about **4× faster**: **0.86 s** against our **3.64 s** median on five kernel questions, measured side by side. ripgrep returns matching lines sooner still. They get the line (or a type name) sooner. We get the **symbol** — 4 of 5 useful top hits on that set, against CodeGraph’s 0. On gather we are ahead of those graphs (recorded together at 118 s vs 290 s vs 528 s, when our gather still built the markdown wiki; **61 s** on v0.15 alone; GitNexus did not finish). “Fastest code graph” is not a sentence we use.

## Compression is not the same on every host

Compression is off until you run `ctx-optimize config input-compress on`. Result replacement was verified on Claude Code and Devin CLI, then on opencode and Copilot CLI (v0.20.0). agy came after v0.21.1, is experimental and was tested with a fake model only. Other hosts are not verified ([#48](https://github.com/muthuishere/ctx-optimize/issues/48)). Host by host: [what works on which host](/ctx-optimize/#what-works-on-which-host). Claude does not let a hook replace a failing Bash command, and `Read` over about 25k tokens fails before the hook runs. Claude `@file.png` and pasted images are never shrunk. Bytes saved per result are not session cost: in a test of 30 short Claude Code sessions (15 with everything on, 15 without), the full product used about 6% more tokens and cost about 7% more ([method and numbers](https://github.com/muthuishere/ctx-optimize/blob/main/docs/savings.md)). [Details](/ctx-optimize/compression/#limits).

## Measurement and the store are capped, not unbounded

Since v0.18.1. The numbers behind `usage --compress` are collected only with `ctx-optimize config input-compress audit on` (off by default). The whole store root is capped at 5 GB (`config store-max-mb`): over it, `up`, `add` and `sync` delete saved outputs first, then orphaned worktree stores, then the least recently used stores, never the repo you are in; a deleted graph is rebuilt by `up`, but its reflections and usage history are not. `ctx-optimize store prune` shows what would go; `config store-auto-prune off` stops the automatic part.

## We do not replace grep

Exact strings, comments, config **values** stay ripgrep. Locate questions: grep **47%**, us **42%**. The store is callers, blast, what this talks to.

## The agent will not always call us

Claude often never looks at an MCP graph (Graphify 3/15, code-review-graph 0/15 on the same bench Codex used every time). We do not ship MCP. We do not block Grep. If it ignores the store, [say this](/ctx-optimize/guide/#if-claude-does-not-use-it).

## The store is not always fresh

Autosync default is **off**. A watcher you never invoke is not freshness. After you edit: `ctx-optimize sync` (no-change ~0.25 s). `"autosync": "lazy"` is a key, not the default.

## We do not invent callers

A name declared more than once is **AMBIGUOUS** — a shortlist, filtered out of `affected` / `change-plan` / `path` unless you ask. Blast radius is a **floor**. TypeScript and JavaScript functions bound to `const` are in the graph (from the next release), but calls to and from them are not tracked yet; `card`, `affected` and `change-plan` say so. `Match` eight times in mux returns the file, not a guessed caller.

## We have not beaten Serena or potpie on a clock

No row. Empty stays empty. Serena’s LSP edges are more precise than our name-resolve. That is their column.

## `query` is not a concept engine and not embeddings

“What does it shell out to” is `boundaries`, not a smarter embedding. Ranking sees **label + path**, not doc bodies. Neighbours are shown, not re-scored. The next retrieval ADR does not add a vector index.

Standing counter-weight in the repo: [CRITIQUE.md](https://github.com/muthuishere/ctx-optimize/blob/main/docs/CRITIQUE.md).
