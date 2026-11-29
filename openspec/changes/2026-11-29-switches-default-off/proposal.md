# ADR 2026-11-29: the compression switches ship OFF, one command turns them on

Status: **accepted by the owner, 2026-11-29**. Amends 2026-11-29-config-switches (the switches existed, absent meant on).

## Decision (owner, verbatim, in the order given)

1. "i want config level on or off , make it off by default so deploy dark"
2. "ctx-optimize install --claude --compress :: i think ctx-optimize config compress on :: should do automatic on or of no need install"
3. "or ctx-optimize config compress text on and compress image on or compress on so its better"
4. "and input-compress instead of compress"
5. "yes ctx-optimize config input-compress max-lines 100"
6. "put whatever available can in command itself"
7. "anbd also add --project for project level or --global for global and default global"
8. "and put a skill"

## What changes

- Absent means **off** for input compression (text), image compression and output delegation. A release changes nothing for a user until they run `ctx-optimize config input-compress on`.
- That one command sets the switches and installs the compression hooks that are missing, for every host found (Claude Code, Devin CLI), honouring the `hooks` config key (`NONE`: no hook file is written, the manual command is printed). Idempotent, audited (`config.hooks <host>`). `config` with no verb, and every read, never writes anything.
- `off` leaves the hooks installed; they pass through with reason `disabled` (a `--project off` under a global `on` needs them to stay). `uninstall` removes the files.
- `install --claude|--devin --compress` still installs the hooks (manual path), never flips the switch, and prints `run: ctx-optimize config input-compress on` while either switch is off.
- User-facing words: `input-compress` with optional `text` / `image`. Stored keys are unchanged (`input_compression`, `image_compression`, `output_delegation`, `all`), so no migration; the old spellings are still accepted by `config` and read from files, but not documented. Rejected: renaming the stored keys (churn for nothing).
- Tuning settings move under the same word: `config input-compress max-lines 100`. The released dotted keys (`compress.max_lines` ...) keep working unchanged and are no longer documented. One table in code (`tuningKeys`) feeds the help, the bare listing, the wrong-word error and the accepted words; a test pins that they agree.
- `--project` writes `.ctxoptimize/config.json`; `--global` (new explicit flag, also the default) the machine config; both together is an error. Reads with no flag show the effective value and its source (default | global | project); with a flag only that file. Tuning settings are global only.
- Precedence is unchanged: project beats global; `all off` beats every key; an explicit key (on or off) beats `all on`; an unset key follows `all on`.

## Behaviour table (effective value of one key, e.g. input_compression)

| key set | all set | result | source shown |
|---|---|---|---|
| nothing, any scope | nothing | **off** | default |
| on (global or project) | nothing | on | global / project |
| off | nothing | off | global / project |
| nothing | on | on | all, <scope> |
| nothing | off | off | all, <scope> |
| on | off | off (all off wins) | all, <scope> |
| off | on | off (explicit key wins) | key's scope |
| global x, project y | | project y | project |
| `all` itself, nothing set | | off | default |

`input-compress on` writes `on` to both keys; `input-compress text|image on` to one. The hook fails closed: a store root that cannot be resolved means off.

## Migration

`git tag --contains 7e7db00` prints nothing: no released version has the switches (v0.17.0 predates them). Only someone on a main build who relied on absent = on must now run `ctx-optimize config input-compress on`.

## Readings chosen

- `all on` turns on unset keys (otherwise `all on` would do nothing now that absent is off); an explicit key still beats it. `config all on` also installs the compression hooks, as it turns compression on.
- `output_delegation` gets the same default; it is parked (#27) and not documented as a feature.
- `status` always prints a `switches:` line while anything is off, and says "off by default" with the command when nothing was set.

## Proof

Unit tests for every row above and every hook path (Claude bash/read/mcp, Devin exec, image pre-tool); install hint; config output source `default`; hooks written into temp HOME/XDG only. Real-host e2e on Claude Code (haiku) and Devin (swe-2-flash-medium): e2e/results/2026-11-29-switches.md.
