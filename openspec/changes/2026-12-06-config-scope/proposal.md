# ADR 2026-12-06 config scope — every optimization switchable ON/OFF globally and per project, with a machine-level veto

Status: IMPLEMENTED on branch feat/ctx-config-scope (ADR first, then code; the 2026-12-06 task brief stands in for the owner sign-off; on 2026-12-06 Muthu decided OPTION 2: no trust system, see decisions 2 and 10); `task ci` green; real-host e2e passed (Evidence). Local commits only: no push, no PR, no release.
Audit: `.klark-audit.md` (verdict FIX, 12 gaps, checked against HEAD 101c3d5). P0 (gap 1, the dashboard corrupting the global config) already landed as 2d42dab so it can be cherry-picked into v0.20.0.
Builds on: 2026-11-29-switches-default-off, 2026-11-30-audit-switch-store-cap, 2026-12-06-shunt-gate, ADR 55/56 (image), 2026-11-29-worktree-aware-store (scope boundary).

## Problem
Owner request: every optimization individually ON/OFF globally and per project; project beats global; explicit on/off plus inherit; effective value and source visible in the CLI and a simple dashboard. The audit found it is true for the text/image/audit switches and false for the rest:
no machine-level veto (a repo's `all: on` beats a global off, so a fresh clone can turn on image rewriting, audit writes and shunt routing to a repo-shipped agent), no unset command, `all=off` loses to a project key, the shunt gate sits outside the switch system, two different project-root walks, no graph-injection switch, `config compress.* --project` writes the GLOBAL file, a dashboard that only shows global, `--project on` installs machine-wide hooks, no delegate scope, `autosync`/`wiki` unsettable through `config`.

## Vocabulary (the distinction the request asks for)
- **Feature switch** — is this optimization ON or OFF. Scope: global (`<store-root>/config.json`), project (`.ctxoptimize/config.json`, committable), or unset (inherit). Read on the hook hot path, so two small JSON reads.
- **Install scope** — which host files carry the hooks/skills/rules (`hooks`, `skills`, `instructions` keys, `install`/`uninstall`). Always machine-wide for hooks (they live in the user's host config). A project switch never changes install scope (decision 6).
- **Tuning** — numbers/enums for a feature that is on (`lines`, `image-max-edge`, ...). Project tuning beats global per key; unchanged.

## Decisions

### 1. The switch inventory (one table, generated into the CLI listing and the dashboard)
| switch key (stored) | CLI word | default | class | what it controls |
|---|---|---|---|---|
| `input_compression` | `input-compress text` | off | plain | tool-result compression (PostToolUse) |
| `image_compression` | `input-compress image` | off | plain | image shrink / OCR card (PreToolUse Read) |
| `compress_audit` | `input-compress audit` | off | **gated** | measurement rows written to the user's compress.ndjson |
| `output_delegation` | `output_delegation` | off | **gated** | output delegation (a configured model) |
| `shunt` (stored as `compress.shunt_mode`: route=on, off=off) | `shunt` | off | **gated** | PreToolUse gate that routes a big read to ctx-scout |
| `graph_injection` | `graph-injection` | **on** (today's behaviour) | plain | the user-prompt and session-start hooks printing the graph pointer |
| `all` | `all` | unset | master | see 3 |

Not switches, by design: `read-lines` recovery (always on: it is how a compressed result is recovered), graph gather/serve (explicit verbs), `delegate <host> on` (user-level install of subagent files; delegate scope is documented, not added: roles are files under the host's user dir, the per-role JSON lives in the machine config; a project scope would mean a repo choosing which model runs, which decision 2 forbids), `store-max-mb`/`store-auto-prune`/`keep-days`/`max-store-mb` (store-wide by nature; `--project` refuses them, as today).

### 2. Precedence and the machine-level veto
Resolution for one key from a directory (first match wins):
1. **`all = off`** in either scope, global checked first: the feature is OFF. (`all` stays the one master off for text/image compression, output delegation and shunt.) Two keys are exempt: audit (its own switch) and graph injection, which `all=off` never covered; only `graph-injection off` silences the pointer. (Review fix 3: an earlier draft of this change made `all=off` silence it, a silent behaviour change.)
2. **Machine veto (new, gated keys only):** the GLOBAL file holds `key = off` explicitly: OFF, source `global`, even when the project says `on`. A project can narrow a gated feature (turn it off for that repo) but can never widen past an explicit global off.
3. The project's explicit value, then the global explicit value (project beats global; unchanged for plain keys, including project `on` over global `off`, which keeps today's behaviour for text/image and the e2e requirement "project on vs global off").
4. `all = on` enables an unset plain key (unchanged). It never enables a gated shunt/audit (audit already ignored `all`; shunt is opt-in routing and stays opt-in).
5. The default (table above).
**Machine rule for the gated keys (output delegation, audit, shunt; Muthu's decision 2026-12-06):** a project may turn one of them `on` only when the GLOBAL is explicitly `on`. With the global unset the project `on` is ignored: it reads as unset and `config` prints one warning (`this repo sets <key> on, but the machine setting is not on, so that is ignored — a project can only turn it on when the global says on`). A global explicit `on` already enables the key, so the project value is harmless there; a global explicit `off` is the veto of rule 2; a project `off` always narrows. Text and image compression stay project-settable. The shunt gate never routes to a `.claude/agents/ctx-scout.md` the repo ships: only the worker at user level (`$CLAUDE_CONFIG_DIR/agents` or `~/.claude/agents`) counts, even under a global `shunt on`. (An earlier draft let a trusted repo through; the trust system was removed.)
`image-mode ocr` from a repo is held to the same rule: a global `image-mode off` is a veto, and `image-ocr-command` stays machine-only (already true).
Why only the gated keys: text/image rewriting changes what the agent sees but executes nothing and writes nothing outside the store; a veto there would break the legitimate "global off, turn on for this repo" flow the owner asked for. Gated keys install, execute, route or write to user files, so a repo must not turn them on against a stated machine decision. A user who wants a hard machine-wide stop for everything sets `all off` globally (rule 1 beats any project key).

### 3. `all=off` vs a project key `on`: defined and warned
Rule 1 stands (global or project `all=off` beats a project key `on`). What changes: the CLI no longer reports silent success. Setting a key `on` in a scope where it will not take effect prints `note: effective value stays off — <why> (<source>)`, the listing shows the cause (`off  (all=off, global)`, `off  (vetoed by global off)`), and the dashboard shows the same text.

### 4. The shunt gate joins the switch system
`hook shunt` resolves `switches.Effective(shunt)`: `all=off` and the machine veto now stop it (today `all=off` does not). Stored value unchanged (`compress.shunt_mode`, project beats global through the same `withProject`), so existing configs behave identically unless they set `all off` or a global `shunt-mode off` over a project `route`. `config shunt on|off|unset [--project]` is the switch spelling; `input-compress shunt-mode route|off` keeps working.

### 5. Explicit on/off plus unset (inherit)
`config <switch> on|off|unset|inherit [--project|--global]` (and `input-compress text|image|audit ...`, `shunt`, `graph-injection`): `unset` and `inherit` are synonyms and delete the key from that one file. A tuning key's `0` keeps restoring its default; `unset` is accepted there as the same thing.

### 6. A project `on` never installs machine-wide hooks implicitly
`--project` writes only the project file and prints what a global switch would have installed plus the command that does it (`ctx-optimize config input-compress on` or `install --claude --compress`, `delegate claude on` for the shunt worker). The hook files are shared by every repo on the machine; a repo-scoped command editing the user's host config was the surprise. Global `on` installs hooks exactly as today. Hooks already installed keep deciding per repo at run time from the payload's cwd.

### 7. One project-root resolver (new package `internal/projroot`)
`projroot.Find(start)` is the only walk: from `start` upward to the nearest dir holding `.ctxoptimize/config.json`; the top of a linked worktree is a hard boundary (a worktree nested in its main checkout never inherits the parent's config, or its switches); a `module_of` child config still stops the walk (unchanged). `projroot.WriteRoot(start)` is where a `--project` WRITE goes when no config exists yet: the git checkout top (`.git` file or directory, nearest above start), else start. `switches.Load`, `projectCompress`/`withProject` and `resolveScope` all use it, so the file a write goes to is the file a hook later reads, from any subdirectory and any nested worktree.

### 8. Graph injection switch, honoured from the hook payload
`cmdHookContext` (UserPromptSubmit) and `hookSessionStart` read the host payload (cwd) when stdin is piped and resolve `graph_injection` from that directory; off means silent (empty output, exit 0). A bare terminal run (stdin a TTY) still uses the process cwd.

### 9. `config compress.* --project` never writes the global file
The dotted `compress.*` form routes through the same writer as `input-compress <word>`: `--project` writes the project file (store-wide words refuse, as today), no flag writes global. A read without a flag shows the effective value and its source.

### 10. Repo-declared commands: no trust system; agents are never told to run them
A repo's `.ctxoptimize/config.json` can declare `remote.pull`, adapter scripts and native `sources`. `up`, `add` and `adapters run` run them when the USER types them, exactly as in v0.20.0 (the same trust model as an npm script or a Taskfile). An earlier draft of this change added a trust record (`trust.json`, a `trust` verb, `--trust`, a prompt, a content hash). **Muthu decided OPTION 2 on 2026-12-06: no trust system.** It is removed entirely (`internal/trust`, the verb, the flag, the gates on `up`/`add`/`adapters run`); the hash could only ever cover part of what a command can reach, and it gated the user's own typed command. What remains is about the AGENT:
- A hook never runs a repo command (unchanged).
- The session-start hint, when the repo declares `remote.pull`, adapters (declared or dropped into `.ctxoptimize/adapters/`) or sources, says the repo declares commands that `ctx-optimize up` would run, tells the agent NOT to run `up` or `add` itself, and says the user can run `ctx-optimize up` themselves. A repo with none keeps today's hint ("Run `ctx-optimize up` once").
- "Declares commands" is evaluated at the root and recursively over every configured module (`declaresCommands`), so a module's dropped adapter, `remote.pull` or sources count, from the root and from a module directory.
- Every other agent-facing sentence that told an agent to run `up`/`add` is conditional or carries the exception (`status`/`fresh` provenance and index lines, `init` on a declaring clone, the "adapters skipped" line): `status` and `fresh` say "ask the user to run: …" for a declaring repo; the committed pointer block's fresh-clone sentence (static, so right for both cases) and the usage card, SKILL.md and onboarding text state the exception.
- `PUT /api/scope` edits the file's own JSON object for the one key, keeping key order and original value spelling (no HTML escaping), so unknown keys and other settings survive; a value equal to what the file already says (JSON `true` counts as on) is a no-op: no write, no audit row.
- Explicit `remote push|pull` typed by the user are untouched.

### 11. Dashboard: scope selector, effective value and source
`GET /api/scope?path=<dir>` returns, per switch, `{key, global, project, effective, source, why, default, class}` for the project resolved from `path` (omitted = global only). `PUT /api/scope` (loopback + token + audited, like every mutation) sets `on|off|unset` for one key in ONE scope; a project write uses `projroot`, never touches the global file. The Settings screen gets a Global/Project selector (project path field) and shows the effective value with its source. The P0 compression form is unchanged.

### 12. `autosync` and `wiki`
`config autosync off|lazy|block` and `config wiki on|off|unset` (global where the config has a global field, project via `--project`), shown in the bare listing with source.

### 13. Every CLI read shows value and source
Listings already do. A single-key read keeps its bare stdout (`on`/`off`/the value: scripts parse it) and adds one line to **stderr**: `source: project (/path/.ctxoptimize/config.json)` or `source: default`. The `--project`/`--global` forms stay "that one file only" and say `unset` when it holds nothing.

## Out of scope / known limits
- Declared commands run with the user's rights when the user runs `up`/`add`; nothing sandboxes them.
- Delegate roles remain user-level (decision 1).
- Compression stays dark by default; nothing here changes a default.

## Migration
**Compatibility notes (deliberate behaviour changes):**
1. A global explicit `off` on output delegation, audit or shunt vetoes a project `on` (decision 2); before, the project value won.
2. A project `on` for those three keys is ignored unless the global is explicitly `on` (decision 2); before, it applied over an unset global.
3. `all = off` (global or project) now stops the shunt gate; before, the gate ignored `all`. Audit and graph injection stay exempt.
4. The shunt gate never routes to a repo-shipped `.claude/agents/ctx-scout.md`; before, it counted as an installed worker. The user-level worker is unaffected.
5. **`config input-compress on --project` (and the other project `on` forms) no longer installs the machine-wide hooks**; it prints the command that does (decision 7). Before, a project `on` silently installed hooks for the whole machine.
6. **`config compress.X … --project` no longer writes the global file** (decision 9); it writes the project file. Before, the dotted form went to the GLOBAL config whatever the flag said.
7. **A global `image-mode off` vetoes a project `image-mode ocr`** (decision 2); the effective value stays off and the CLI reports it (`config input-compress image-mode` prints `off` with source "vetoed by global off"; writing the project ocr prints a note). Before, the project ocr won.
8. **A nested linked worktree no longer inherits the parent's config.** The project-root walk stops at the top of a linked worktree (`projroot.Find`, `gitwt.IsLinkedTop`), so a worktree that lives inside its main checkout (for example `<repo>/.klark/...`) now reads and writes its own `.ctxoptimize/config.json`, not the parent's, for switches, compression tuning and the `--project` write target. Before, the old per-feature walks climbed out of it and the worktree silently shared the parent's switches. A worktree is a git checkout, so it carries its own committed `.ctxoptimize/config.json`; one without a config now falls back to the global scope only.
9. Agent-facing hints no longer tell an agent to run `up`/`add` in a repo that declares commands (decision 10). `up`, `add` and `adapters run` themselves behave as in v0.20.0.
No config rewrite. A config written by the P0 dashboard shape is repaired by the loader (2d42dab). Existing `shunt_mode: route` repo configs (and project audit/output-delegation `on`) now need the global to say `on` as well; they keep losing to a global explicit off.

## Test plan
Unit: `switches` precedence table (veto, all=off, unset, shunt, graph default-on), `projroot` (nested dirs, nested linked worktree, no-config write root), the hint rules. Integration (hermetic, host config pinned): config verbs with --project never writing global, project on printing instead of installing, hooks honouring the payload cwd for text/image/shunt/graph, up/add/adapters run executing declared commands with no approval, the session-start/status/fresh/pointer wording for declaring repos, dashboard scope API. Real host (klark session ctx-optimize0test, Claude + Devin): project off vs global on and the reverse, for text, image and shunt.

## Evidence (2026-12-06, commit f209eea + e2e scripts)
- `task ci` green (vet, test, build, smoke). New tests: `internal/switches/scope_test.go` (precedence table, 21 rows), `internal/projroot`, `internal/app/config_scope_test.go`, `declares_test.go`, `internal/dashboard/scope_test.go`.
- Behaviour changes to existing tests, deliberate: `TestShuntProjectConfigBeatsGlobal` (a global explicit `shunt_mode: off` now vetoes a project `route`; split into an unset-global case and `TestShuntMachineVetoAndAllOff`), `TestConfigInputCompressProjectWithNothingGlobalStillInstallsHooks` (now asserts `--project` does NOT install), the `config all maybe` message, and the absent-switch table (graph injection is on by default).
- Real host, klark session ctx-optimize0test, Claude Code 2.1.337 and Devin 3000.16.16 (`e2e/switches` cells S1 S2, `e2e/scope/shunt.sh`): text + image, global on / project off: pass-through on both hosts (reason disabled, image left at the host's own size); global off (explicit) / project on: compressed and image shrunk to 1024 on both hosts. Shunt on Claude: global on / project off: not denied; global off / project on: not denied (machine veto); global unset / project on: not denied (the project cannot widen past an unset global); global on, project unset: denied (control). Devin is not wired to the shunt gate (the binary answers only for Claude Code), so there is no Devin shunt cell. One SH3 run in three had the model not write its answer after the denial; the cell asserts the denial only (a denied lead may route to ctx-scout).
- Not done: delegate project scope (documented as out of scope, decision 1).

## Re-run after removing trust (2026-12-06)
See e2e/results/2026-12-06-scope-shunt.md and 2026-12-06-scope-hint.md: the shunt cells (veto and ignore) and a real Claude session in a repo that declares a pull and an adapter, whose session-start hint carries no instruction to run up and which never ran either command.
