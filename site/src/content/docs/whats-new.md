---
title: What's new
description: One short entry per release, newest first.
---

Newest first. The full record is [CHANGELOG.md](https://github.com/muthuishere/ctx-optimize/blob/main/CHANGELOG.md); each entry links its GitHub release.

## Unreleased

**An optional server for a team**

- One container holds the graphs of your team's repos and answers for the branch each person is on. One full copy per repo; a branch adds only what differs. [Team server](/ctx-optimize/team-server/).
- `profile login` signs a machine in through the browser; `profile use` chooses the server for a repo. The default stays your own graph.
- A public image, with compose, Kubernetes and Kamal files.

## 0.25.0 — 2026-12-25

**Faster updates and lookups on big repos**

- An update parses only changed files: Kubernetes 8.0 s to 2.4 s after one edit.
- `query`, `card`, `affected` and `change-plan` read an index: about 330 ms to 20 ms on Kubernetes. Same answers.
- A new worktree on another branch reuses what a sibling checkout parsed.
- [Measured next to SpannerCG](/ctx-optimize/benchmarks/#next-to-googles-spannercg-on-kubernetes), including where it is ahead.

[Release notes](https://github.com/muthuishere/ctx-optimize/releases/tag/v0.25.0) · 0.19 to 0.24: [CHANGELOG.md](https://github.com/muthuishere/ctx-optimize/blob/main/CHANGELOG.md)

## 0.18.2 — 2026-12-01

**Test-runner safety fixes and internal host work**

- The real-host test runners now refuse an empty, unset or real store, and fail the run if the machine config changes while it runs.
- Internal host work for compression. No change to the commands you type.

[Release notes](https://github.com/muthuishere/ctx-optimize/releases/tag/v0.18.2)

## 0.18.1 — 2026-11-30

**Measurement is opt-in, and the store has a size cap**

- `config input-compress audit on|off`: the rows behind `usage --compress` are off by default. Compression itself is unchanged.
- The whole store root is capped at 5 GB (`config store-max-mb`). `store prune` shows and applies it; `up`, `add` and `sync` enforce it. [More](/ctx-optimize/cli/#store-prune).
- `status` no longer says compression is off while it is on.

[Release notes](https://github.com/muthuishere/ctx-optimize/releases/tag/v0.18.1)

## 0.18.0 — 2026-11-29

**Input compression, and one store per worktree**

- Input compression for Claude Code and Devin CLI, off by default: `ctx-optimize config input-compress on`. Big tool results become a preview; `read-lines` gets the full text back. Images are shrunk before the agent reads them. [More](/ctx-optimize/compression/).
- Each linked git worktree gets its own store. Unchanged modules are reused by git proof; `store gc` removes the stores of worktrees that are gone. [More](/ctx-optimize/guide/#working-in-worktrees).
- Behaviour change: git submodule files are no longer gathered into the parent graph.

[Release notes](https://github.com/muthuishere/ctx-optimize/releases/tag/v0.18.0)

## 0.17.0 — 2026-11-25

**Code Mode modules**

- `ctx-optimize code` ships four modules to import instead of composing raw operations: `ctx:edit`, `ctx:find`, `ctx:impact`, `ctx:orient`.
- `code modules` lists them; `code describe ctx:edit` shows each export. [More](/ctx-optimize/code-mode/).

[Release notes](https://github.com/muthuishere/ctx-optimize/releases/tag/v0.17.0)

## 0.16.1 — 2026-11-23

**Code Mode security patch**

- Updates the embedded interpreter: a symlink inside the module root could let an `import` read outside it. Resource limits are now uncatchable.
- No behaviour change otherwise.

[Release notes](https://github.com/muthuishere/ctx-optimize/releases/tag/v0.16.1)

## 0.16.0 — 2026-11-23

**Code Mode**

- `ctx-optimize code run`: one read-only program over `query`, `card`, `change-plan`, `affected`, `path` and `hubs` instead of several process calls.
- Measured on this repo: seven processes 22,538 bytes back, one run 825 bytes. [More](/ctx-optimize/code-mode/).

[Release notes](https://github.com/muthuishere/ctx-optimize/releases/tag/v0.16.0)

## 0.15.5 — 2026-10-01

**A shorter skill description that routes better**

- The bundled skill description went from 858 to 198 characters. Recall stayed at 1.000 and the store verb was the first tool reached for in 0.941 of runs, up from 0.776.

[Release notes](https://github.com/muthuishere/ctx-optimize/releases/tag/v0.15.5)

## 0.15.4 — 2026-09-21

**Skill description cut**

- The bundled skill description went from 4,443 to 858 characters; hosts were cutting it silently.

[Release notes](https://github.com/muthuishere/ctx-optimize/releases/tag/v0.15.4)

## 0.15.3 — 2026-09-14

**Docs-only**

- The README on npm stopped quoting retracted numbers. No code changes.

[Release notes](https://github.com/muthuishere/ctx-optimize/releases/tag/v0.15.3)

## 0.15.2 — 2026-09-14

**`affected` answers from the index**

- Linux `blk_mq_submit_bio`: 3.54 s to 13 ms, output byte-identical.
- Fixed: on small stores the index could answer for a neighbouring symbol when one hub dominated the file.

[Release notes](https://github.com/muthuishere/ctx-optimize/releases/tag/v0.15.2)

## 0.15.1 — 2026-09-13

**Literal sweeps and onboarding**

- `ctx-optimize search` is now what agents are told to use for literal strings, with its own row in the intent table. It is not faster than ripgrep and says so.
- Onboarding researches the build system before it builds, instead of bootstrapping a default config on a monorepo.

[Release notes](https://github.com/muthuishere/ctx-optimize/releases/tag/v0.15.1)

## 0.15.0 — 2026-08-17

**Modules as cards, and three browser storages**

- The repo is the unit: modules are drawn as cards, and an arrow between two is one module declaring a package the other publishes, read from manifests.
- `storage.local` is split into `storage.browser.local`, `.session` and `.cookie`. A store gathered before this reports the old name until `add . --force`.
- `status` can report DATED: the store matches git HEAD but the boundary rule vocabulary has moved.
- `query` on linux: 4.11 s to 2.73 s.

[Release notes](https://github.com/muthuishere/ctx-optimize/releases/tag/v0.15.0)
