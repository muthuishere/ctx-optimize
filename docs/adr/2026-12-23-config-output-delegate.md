# Turn helper agents on from `config`

Status: ACCEPTED by the owner on 2026-12-23, built for 0.23.0.

## Why

Compression is switched on with `config input-compress on`, but helper agents need a different command
(`delegate claude on`). The owner expected the four quick-start commands to set up helpers too, and wants all of it
under `config`.

## Proposal

```
ctx-optimize config output-delegate on  --claude | --devin | --opencode | --copilot | --agy | --all
ctx-optimize config output-delegate off --claude | ... | --all
ctx-optimize config output-delegate                 # status for every agent, changes nothing
```

- Several agent flags can be combined. `--dry-run` shows the changes.
- `on` or `off` with no agent flag means `--all`, as `input-compress on` does.
- `--all` changes only agents that are installed and prints one line for each: changed, already on, not installed, failed.
  One failure does not stop the others; the exit status is then non-zero.
- An agent named by flag but not installed is an error, and nothing is written for it.
- Safe to repeat: a second `on` reports "already on" and writes nothing. A missing or outdated file of ours is rewritten.
  A file the user wrote is never overwritten.
- `--codex` says helpers are not supported there.
- Machine-wide only: `--project` is refused.
- `delegate <agent> on|off` keeps working and runs the same code. Model options stay there.

### What counts as installed

The agent's program is on `PATH`, or its config folder holds a file the agent itself wrote. A folder alone is not
enough: our own `install --copilot` creates `~/.claude/skills`, so `~/.claude` can exist without Claude.

### Name clash

`config output_delegation` already exists and controls something else: jobs sent to an external model. Two names this
close will be mixed up. Proposal: show that one as `external-worker` and keep the old name working.

## Two bugs to fix with it (0.22.0, reproduced in temporary folders)

1. With `CLAUDE_CONFIG_DIR` set, `install --claude` puts the hook in the custom folder, but the skill and the
   `CLAUDE.md` rule in `~/.claude`. All three should go to the custom folder.
2. There is one undo record per machine, not per Claude folder. Helpers on in folders A and B, then off in A and off in B,
   leaves `CLAUDE_CODE_SUBAGENT_MODEL` and `CLAUDE_CODE_SUBAGENT_EFFORT` in B. The record should be per folder, and
   an existing record must still be readable.

## Checks

On twice and off for each agent; `--all` with none, some and all installed; a user's own `ctx-scout` file; two Claude
folders on and off in both orders; upgrade from an existing 0.22.0 record; one real Claude and one real Devin session.

## Not included

This does not make agents use the helpers by themselves. Claude used none in 24 Kubernetes sessions.
