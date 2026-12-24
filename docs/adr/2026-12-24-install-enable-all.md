# One install command that turns everything on

Status: ACCEPTED by the owner on 2026-12-24, built for 0.24.0.

## Why

`install` adds the skill, hook and rule only. Compression, helper agents and the large-read gate each need another
command. The owner expects `install` to offer all of it (2026-12-24).

## Proposal

```
ctx-optimize install --enable-all             # every installed agent
ctx-optimize install --claude --enable-all    # set up Claude only
```

It runs the same code as these, in this order:

1. `install` for the chosen agents
2. `config input-compress on` (text and images)
3. `config output-delegate on` for the same agents
4. `config shunt on` (large-read gate; it needs the helpers from step 3)

- Not `--all`: in `config output-delegate` that means every agent, not every feature.
- Plain `install` stays as it is: the optional parts remain off.
- Prints one line per part and agent: on, already on, not supported, failed. One failure does not stop the rest; the exit
  status is then non-zero. Safe to repeat.
- Compression and the gate are machine-wide switches. With `--claude` they still apply to other agents that already
  have our hooks, and the output says so.
- It never changes the user's advisor model: that stays a question asked by `delegate claude on`.
- Left off: `external-worker` (needs a model the user sets up) and `audit` (measurement only).
- `--dry-run` lists the changes and writes nothing. It works only with `--enable-all`.
- With an agent flag, only that agent's files are written.

## Checks

None, some and all agents installed; run twice; one part failing; a custom Claude folder; one real Claude and one real
Devin session.
