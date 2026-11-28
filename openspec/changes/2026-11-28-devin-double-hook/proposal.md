# Devin double-runs ctx-optimize hooks (owner-directed fix, 2026-11-28)

## Problem
Devin 3000.15.14 runs the hooks in `~/.claude/settings.json` AND in its own
`~/.config/devin/config.json`, in parallel, each with the original payload (verified live).
With ctx-optimize installed for both hosts, every Devin tool call is compressed twice
(PostToolUse) and logged as two stats rows; an image read is shrunk twice (PreToolUse).

## Decision (option b)
- The entries written into Devin's config carry `--host devin`:
  `ctx-optimize hook post-tool --host devin`, `ctx-optimize hook pre-tool --host devin`.
  Install migrates an older unflagged Devin entry to the flagged one (no duplicate).
- A `post-tool` / `pre-tool` call WITHOUT `--host devin` that is running under Devin exits
  as a silent no-op (no output, no stats row) when Devin's config holds the flagged entry
  for that event. Devin then gets exactly one decision: from its own entry.
- "Running under Devin" = env `DEVIN_PROJECT_DIR` set (Devin sets it for every hook; Claude
  does not) AND the payload has no `transcript_path` (Claude always sends one). Both must hold,
  so a Claude session started from inside a Devin shell still runs its hook.

## Why not (a)
Installing one host's hook only when the other's is absent breaks the moment either is
uninstalled or installed later, and Claude itself would lose its hook. (b) needs no
install-order coupling and is correct with either one alone:
- only Claude installed, Devin running: Devin config has no flagged entry → the Claude entry runs (one decision).
- only Devin installed: only the flagged entry exists → it runs.
- Claude running: the guard never fires (no DEVIN_PROJECT_DIR / has transcript_path).

## Out of scope / known edges
- `devin --config <other>`: the guard reads the default Devin config path; an unusual
  config with our flagged entry would still double. Documented, not fixed.
- SessionStart: only installed in Claude settings, so Devin runs it once already.
- UserPromptSubmit: Claude's `hook-context` and Devin's `pointer` are different commands with
  different jobs; not a double of the same work. Unchanged.

## Live finding (2026-11-28, ctx-optimize0test)
PreToolUse was NOT actually doubled: Devin matches matchers case-sensitively, so Claude's
`Read` entry never fires for Devin's `read` (one pre-tool call per read before and after).
The pre-tool guard stays as a cheap safeguard for a user-widened matcher (e.g. `*`).
Side effect seen: with ONLY Claude installed, Devin gets no image shrink (pre-existing; separate gap).

## Proof
Unit tests for the guard and the install migration; live Devin + Claude runs in the klark
session ctx-optimize0test counting compressions and stats rows before and after.
