---
title: How to use it
description: Onboard a repo, pick the verb, read Flow, and what to say if Claude greps anyway.
---

Field claims vs numbers live on [compare](/ctx-optimize/compare/) and [limits](/ctx-optimize/limits/). This page is the work.

## Onboard a repo

```bash
cd your-repo
ctx-optimize up
```

The first `up` in a repo writes `.ctxoptimize/` and a pointer block in `CLAUDE.md` / `AGENTS.md` (commit them), gathers into
`~/ctxoptimize/<name>/`, and is a no-op when the store is already fresh (from 0.22.0 it re-reads once after an upgrade). Monorepos: it
scans modules; curate `config.json` if the list is wrong, then `up` again.

Later `up` runs leave `CLAUDE.md` / `AGENTS.md` alone; `ctx-optimize init` refreshes the pointer block. Optional, for your agent CLI: `ctx-optimize install --claude` (or
`--codex` / `--copilot` / `--devin`). Grok already reads the Claude skill directory.

There is no API key and no server.

## As a developer

Pick the verb by intent. Do not default to `query` for everything.

```bash
ctx-optimize query "refund tax"          # find — 2–4 words
ctx-optimize card Store.Merge            # inspect — signature, callers, callees
ctx-optimize change-plan Store.Merge     # about to edit — callers, blast, tests
ctx-optimize affected Store.Merge        # blast radius only
ctx-optimize path A B                    # how A connects to B
ctx-optimize boundaries                  # what this talks to
ctx-optimize sync                        # you edited — refresh the store
```

Cite the `file:line`. Open the file only for a body the store did not show. If `card`
says `unattributed callers`, believe that. If `change-plan` or `affected` says the answer is incomplete, the test list is not the whole list.

## As an architect

```bash
ctx-optimize serve
# Viewer → Flow
```

Same store. A card is a directory, an arrow is real edges, plates are
[`boundaries`](/ctx-optimize/boundaries/) (names, never values). [How to read it](/ctx-optimize/see/).

## Shrink what your agent reads

```bash
ctx-optimize config input-compress on      # off until you run this; installs the hooks for Claude Code and Devin
```

A big tool result (a build log, a long file, a 10 MB JSON reply) is replaced by a preview of up to 100 lines before it enters the model's context. The full output is saved. The preview ends with the command that gets any range back:

```bash
ctx-optimize read-lines ~/ctxoptimize/artifacts/2e57c67a8bbe706a.txt --from 1000 --to 1002
```

An image is shrunk to a long edge of 1024 before the agent reads it. Turn it off without uninstalling: `ctx-optimize config input-compress off`, or just one half with `input-compress text off` / `input-compress image off`; add `--project` for one repo. See [compression, images and switches](/ctx-optimize/compression/).

> Since v0.18.0.

## Working in worktrees

A linked git worktree gets its own store, `~/ctxoptimize/<name>--wt-<id>`. `<name>` is what the main checkout resolves to; `<id>` is git's own worktree id. The main checkout keeps its key.

```bash
git worktree add ../feat -b feat
cd ../feat && ctx-optimize up      # store ready: ~/ctxoptimize/myrepo--wt-feat
```

For you: a worktree on another commit never reads or overwrites main's graph, and `up`, `fresh` and `status` judge the tree you are in. The first `up` in a worktree reuses the modules of the repo's existing store when git proves them unchanged (linked at the same commit, copied at another), and otherwise gathers, parsing only the files no sibling checkout has parsed already (since 0.25.0).

For your agent: it reads the store of the checkout it runs in. Nothing to configure. `init` in a worktree writes the repo's name, not the directory's, into a new config.

The gather skips any subdirectory that has its own `.git`: a nested checkout, a worktree inside the repo, a submodule. To get a submodule's graph, gather the submodule itself.

> Since v0.18.0.

## If Claude does not use it

`CLAUDE.md` is not a contract. We do not block Grep.

```text
Use ctx-optimize for searching and all structural work — query, card, change-plan,
affected, path, boundaries. Grep only for exact literal strings. Cite the file:line.
```

If the next turn still only Greps: `run ctx-optimize change-plan <that name>`. Do not
forbid Grep. After you edit, `sync`.
