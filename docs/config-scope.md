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
| external worker (`delegate run`) | `config external-worker …` (stored as `output_delegation`; that name still works) | off | **gated** |
| shunt (route a big read to ctx-scout) | `config shunt …` (stored as `compress.shunt_mode`) | off | **gated** |
| graph pointer in the user-prompt / session-start hooks | `config graph-injection …` | **on** | plain |
| all | `config all …` | unset | master |

Every one takes `on`, `off`, or `unset` (`inherit`), globally (default) or with `--project`. `unset` removes the key from that one file only. Not switches: `read-lines` recovery (always on), helper agents (`config output-delegate`, `delegate <host>`: user-level files; no project scope on purpose: a repo must not choose which model runs), and store-wide settings (`store-max-mb`, `keep-days`, `max-store-mb`).

Tuning (`input-compress lines 40`, `image-max-edge`, …) follows the same two levels; `--project` writes the project file and never the global one, including the dotted `config compress.lines 5 --project` form.

## Precedence

For one switch, from a directory, first match wins:

1. `all = off` in either scope turns it off (audit and graph injection are exempt: audit is its own switch, and `all off` never silenced the graph pointer; only `graph-injection off` does).
2. **Machine veto, gated switches only:** a *global* explicit `off` beats a project `on`. A project may narrow (turn off) but never widen past it.
3. The project's explicit value, then the global explicit value. **Gated switches only:** a project `on` counts only when the global is explicitly `on`; with the global unset it is ignored and `config` warns once on stderr. A project `off` always counts.
4. `all = on` enables an unset plain switch (never shunt, audit or the graph pointer).
5. The default.

So a fresh clone cannot switch on file writes, output delegation or shunt routing for itself: the machine decides. The shunt gate never routes to a `.claude/agents/ctx-scout.md` the repo ships; only the worker you installed at user level counts. Text and image compression follow rule 3 both ways (global off, on for this repo is a supported setup). For everything that installs, executes, routes or writes to your files, a global off is final. `ctx-optimize config all off` is the master off for text and image compression, output delegation and shunt, not a hard stop for everything: measurement rows (audit) keep their own switch and still write if `input-compress audit` is on (turn it off to stop them), and the graph pointer is only silenced by `graph-injection off`.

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

`config … on --project` writes the project file only. It prints that the hooks are machine-wide and the command that installs them (`config input-compress on`, `install --claude --compress`, `config shunt on` + `config output-delegate on --claude`). Hooks that are already installed apply each repo's setting by the working directory the host sends.

## Commands a repo declares

A repo's `.ctxoptimize/config.json` can declare `remote.pull`, adapter scripts (`adapters/*.js|py|sh`) and `sources`. `up`, `add` and `adapters run` run them when YOU type them, exactly as in v0.20.0: there is no approval step, prompt, `trust` verb or `--trust` flag. They are the repo's own commands, the same trust model as an npm script or a Taskfile, so read them before you run `up` in a repo you do not know.

What changed is what an AGENT is told. Hooks never run a repo command, and when the repo declares any of them:

- the session-start hint says the repo declares its own commands, that `ctx-optimize up` would run them, and that the agent must not run `up` or `add` itself but tell you that you can run `ctx-optimize up` yourself (a repo with none keeps the old hint: "Run `ctx-optimize up` once");
- `status` and `fresh` say "ask the user to run: …" instead of "run: …";
- `status` also words its index line ("rebuild: …") that way, `init` on a clone that declares a pull says "ask the user to run: ctx-optimize up", and the "adapters skipped" line says "ask the user to run `ctx-optimize adapters run`";
- the committed pointer block and the usage card carry the same exception for fresh clones.

"Declares commands" looks at the root AND at every configured module (a monorepo module's dropped adapter, `remote.pull` or sources count), so the hint is right from the root and from a module directory.

## Compatibility notes

Deliberate behaviour changes of this feature, each documented in the ADR:

1. A global explicit `off` on output delegation, audit or shunt vetoes a project `on` (before, the project value won).
2. A project's `on` for those three keys is ignored unless the global is explicitly `on` (before, it applied over an unset global).
3. `all off` (global or project) now stops the shunt gate (before, the gate ignored `all`). Audit and graph injection stay exempt.
4. The shunt gate never routes to a repo-shipped `ctx-scout` agent (before, a `.claude/agents/ctx-scout.md` in the repo counted as an installed worker).
5. `config input-compress on --project` (and `image on`, `shunt-mode route`, …) no longer installs the machine-wide hooks; it prints the command that does (before, a project `on` silently installed them for the whole machine).
6. `config compress.X … --project` writes the project file; it used to write the GLOBAL file.
7. A global `image-mode off` vetoes a project `image-mode ocr`: the effective value stays off and the CLI says so (before, the project ocr won).
8. A linked git worktree nested inside its main checkout no longer inherits the parent's `.ctxoptimize/config.json` (it uses its own, else the global scope).
9. Agent-facing hints no longer tell an agent to run `up`/`add` in a repo that declares commands (see above).

## Migration

No config rewrite. The shape an older dashboard wrote (boolean `image_gray`, flat `smart_*` keys) is read tolerantly and repaired on the next save (`config` warns on stderr). A project `shunt_mode: route` (or project audit/output-delegation `on`) now needs the global to say `on` as well, and still loses to a global explicit `shunt` off or `all off`.

## Known limits

- A repo's declared commands run with your rights when you run `up`/`add`; ctx-optimize does not sandbox them.
- `delegate` roles stay user-level.
- Copilot hook files (feat/ctx-copilot) are user-level too; a project scope never owns them.
