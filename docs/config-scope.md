# Switches: global, per project, and the machine veto

Status: **built on branch feat/ctx-config-scope, not released.** Design and decisions: [ADR 2026-12-06 config scope](../openspec/changes/2026-12-06-config-scope/proposal.md).

Two different things are called "scope", and only one of them is a switch:

- **Feature switch** — is this optimization ON or OFF. Stored globally (`~/ctxoptimize/config.json`) and/or per project (`.ctxoptimize/config.json`, committable). Read by the hooks at run time from the working directory the host sends.
- **Install scope** — which host files carry the hooks (`hooks`, `skills`, `instructions`, `install`). Hook files live in your user-level host config, so installing is always machine-wide. A project setting never installs or removes them.

## The switches

| switch | CLI | default | kind |
|---|---|---|---|
| tool-result (text) compression | `config input-compress text on\|off\|unset` | off | plain |
| image shrink / OCR card | `config input-compress image …` | off | plain |
| measurement rows | `config input-compress audit …` | off | **gated** |
| output delegation | `config output_delegation …` | off | **gated** |
| shunt (route a big read to ctx-scout) | `config shunt …` (stored as `compress.shunt_mode`) | off | **gated** |
| graph pointer in the user-prompt / session-start hooks | `config graph-injection …` | **on** | plain |
| all | `config all …` | unset | master |

Every one takes `on`, `off`, or `unset` (`inherit`), globally (default) or with `--project`. `unset` removes the key from that one file only. Not switches: `read-lines` recovery (always on), the delegate host install (user-level files; no project scope on purpose: a repo must not choose which model runs), and store-wide settings (`store-max-mb`, `keep-days`, `max-store-mb`).

Tuning (`input-compress lines 40`, `image-max-edge`, …) follows the same two levels; `--project` writes the project file and never the global one, including the dotted `config compress.lines 5 --project` form.

## Precedence

For one switch, from a directory, first match wins:

1. `all = off` in either scope turns it off (audit and graph injection are exempt: audit is its own switch, and `all off` never silenced the graph pointer; only `graph-injection off` does).
2. **Machine veto, gated switches only:** a *global* explicit `off` beats a project `on`. A project may narrow (turn off) but never widen past it.
3. The project's explicit value, then the global explicit value. **Gated switches only:** a project `on` counts only if the repo is trusted (`ctx-optimize trust`) or the global already says `on`; otherwise it is ignored and `config` warns once on stderr. A project `off` always counts.
4. `all = on` enables an unset plain switch (never shunt, audit or the graph pointer).
5. The default.

So a fresh clone cannot switch on file writes, output delegation or shunt routing (and shunt never routes to a ctx-scout agent the repo ships unless the repo is trusted). Text and image compression follow rule 3 both ways (global off, on for this repo is a supported setup). For everything that installs, executes, routes or writes to your files, a global off is final. `ctx-optimize config all off` is the master off for text and image compression, output delegation and shunt, not a hard stop for everything: measurement rows (audit) keep their own switch and still write if `input-compress audit` is on (turn it off to stop them), and the graph pointer is only silenced by `graph-injection off`.

The CLI explains instead of staying silent: setting a project `on` that cannot take effect prints `note: effective value stays off — …`, and the listing shows the cause (`off  (all, global)`, `off  (vetoed by global off)`).

## Reading a value and where it came from

```
ctx-optimize config                      # every switch: effective value + source
ctx-optimize config input-compress text  # stdout: on|off   stderr: source: project (/repo/.ctxoptimize/config.json)
ctx-optimize config shunt --project      # that ONE file: on|off|unset
```

Single reads keep the bare value on stdout so scripts keep parsing it; the source is one line on stderr. The dashboard has a **Scope** tab: pick Global or Project (a directory anywhere inside the repo), see the global value, the project value, the effective value and its source per switch, and set one scope.

## Which project?

One resolver finds it: the nearest `.ctxoptimize/config.json` above the directory; the top of a **linked git worktree is a boundary** (a worktree nested inside its main checkout never inherits the main checkout's switches). A `--project` write with no config yet goes to the repo root (the git checkout top), not the subdirectory you ran it in. Hooks and `config --project` use the same resolver, so the file you write is the file the hook reads, from any subdirectory.

## Hooks and project settings

`config … on --project` writes the project file only. It prints that the hooks are machine-wide and the command that installs them (`config input-compress on`, `install --claude --compress`, `config shunt on` + `delegate claude on`). Hooks that are already installed apply each repo's setting by the working directory the host sends.

## Trust: commands a repo declares

A repo's `.ctxoptimize/config.json` can declare `remote.pull`, adapter scripts (`adapters/*.js|py|sh`) and `sources`. `up` and `add` run them only for an approved repo:

```
ctx-optimize up                 # untrusted: prints what was skipped; the code/markdown graph still builds
ctx-optimize trust              # review + approve (also: up --trust, adapters run --trust)
ctx-optimize trust --status     # trusted | untrusted | untrusted (changed since you approved)
ctx-optimize trust --revoke
```

On a terminal `up`/`add` ask once. The approval (`<store-root>/trust.json`) is tied to a hash of the declared commands; the repo files a command names directly as a word on its command line (quoted or not, `--opt=path`, one level inside `sh -c "…"`) that resolve to a regular file inside the repo; the top-level build file of the runner it uses (Makefile for make, Taskfile.yml for task, package.json for npm/pnpm/yarn/bun, justfile for just); and every regular file under `.ctxoptimize/` (symlinked subdirectories are not followed) except the ones the binary writes itself (config.json is covered by the command lines; `instructions.md`, baselines and `*.sample` are skipped). Editing any of them needs a new approval. Trust is a record of what you approved, not a sandbox: a command can still read or run other files in the repo, so it covers the declared command and those files only. See "Not covered" below. Hooks never run a repo command; the session-start hint says `up` skips them until you run `trust`, and tells the agent not to approve for you. Explicit `remote push|pull` that you type are unchanged. **This is a behaviour change for existing repos that declare pull/adapters/sources: one approval each (CI: `up --trust`).** The other deliberate changes: a project's audit/output-delegation/shunt `on` counts only for a trusted repo; a global explicit `off` of one of those now vetoes a project `on`; `all off` (global or project) now stops the shunt gate; `adapters run` exits 1 when the repo is untrusted (it used to run and exit 0); a repo-shipped `ctx-scout` agent is ignored by the shunt gate until the repo is trusted; and a linked git worktree nested inside its main checkout no longer inherits the parent's `.ctxoptimize/config.json` (it uses its own, else the global scope).

## Migration

No config rewrite. The shape an older dashboard wrote (boolean `image_gray`, flat `smart_*` keys) is read tolerantly and repaired on the next save (`config` warns on stderr). A project `shunt_mode: route` (or project audit/output-delegation `on`) now needs one `ctx-optimize trust` for that repo, and still loses to a global explicit `shunt` off or `all off`.

## Trust: not covered

Changes to these do NOT re-prompt, because the hash cannot see them:

- Taskfile `includes:` and Makefile `include` (only the top-level build file is hashed)
- what an npm/pnpm/yarn script target runs (`pull.js` behind `npm run pull`): only `package.json` is hashed
- scripts called by other scripts and files a script `require()`s, sources or imports, unless they sit under `.ctxoptimize/`
- a path held in an environment variable (`"$PULL_SCRIPT"`) and a repo `.env` that supplies a `$VAR`
- absolute paths and symlink targets outside the repo
- files under a symlinked `.ctxoptimize/` subdirectory that no command names (the tree walk does not follow symlinks)

If a repo's pull or adapter reaches any of these, review them yourself before running `trust`.

## Known limits

- Trust covers commands the binary itself runs from repo config; it does not sandbox your agent or host.
- `delegate` roles stay user-level.
- Copilot hook files (feat/ctx-copilot) are user-level too; a project scope never owns them.
