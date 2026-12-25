# Fast update and lookup on big repos

**Status:** built, 2026-12-25. Decision, proof and numbers: `docs/adr/2026-12-25-fast-update.md`.

## Why

An agent pays for an update after every edit and for a lookup on every question. On Kubernetes those were 8.0 s and 0.34 s.

## What changes

- An update parses only the files whose content changed.
- A linked worktree without a store of its own reads the extractions of a sibling checkout, whatever branch either is on.
- `query`, `card`, `affected` and `change-plan` answer from the index, for one store or for a multi-module repo.

## Must hold

- The graph files after any update equal a cold build of the same tree, byte for byte.
- Every verb prints the same with the index and without it.
- A missing, stale or damaged index or cache costs time, never an answer.
- Nothing new is pushed to a remote or listed in the manifest.
