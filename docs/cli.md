# CLI reference — every verb: what, when, why

The mental model: **gather once, refresh cheaply, answer from the store.**
Verbs split into five groups — setup, gather, ask, share, maintain. Pick by
intent, not by habit; `query` is not the answer to everything.

Global flags on most verbs: `--path DIR` (which repo/module, default cwd) ·
`--store DIR` (store root, default `$CTX_OPTIMIZE_STORE` or `~/ctxoptimize`)
· `--json` (machine-readable output).

`CTX_OPTIMIZE_PARSE_MAX_MB` is the most memory one file's parse may hold in a
release binary: 1024, or a quarter of the machine's or container's memory when
that is less. A file that needs more is reported (`skip <file>: needs more than
N MB to parse`), left out, and read again once the limit changes. A value that
is not a whole number of MB stops the run. A binary built with `go install` or
`go build` parses with WebAssembly, which has its own limit of 1 GB.

---

## Setup

### `up` — THE command

```sh
ctx-optimize up
```

**When**: always. Bare repo, fresh clone, teammate machine, CI, stale store —
run it whenever, it's idempotent.
**Why**: it looks at the state and does the right thing: no config →
bootstraps (monorepos via scan) and gathers · config present but templates
missing → fills in the inert samples (never overwriting anything you wrote) · committed config with a
`remote.pull` and no local store → pulls the team's prebuilt graph (falls
back to gathering, loudly) · declared module stores missing → gathers exactly
those · stale vs git HEAD → fast re-gather · fresh → no-op (except once after an upgrade, when it re-reads the repo). Recorded
[native sources](sources.md) re-capture after the gather (24h TTL;
`--sources=always|never`, `--strict`, `--prune-sources`).

### `init` — author-side control

```sh
ctx-optimize init [--instructions CLAUDE|AGENTS|ALL|NONE] [--scan [--yes]]
```

**When**: you want control over what `up`'s bootstrap would decide — curate
the module list, pick which agent files get the pointer block, scaffold
without gathering.
**Why**: writes the committable `.ctxoptimize/` (config.json, instructions.md,
adapter + transport samples) and the agent pointer blocks. `--scan` is the
monorepo lane — see [monorepos](monorepos.md). Re-init never rewrites
identical content.

### `.ctxoptimize/config.json` — the committed knobs

| key | what |
|---|---|
| `name` | store key override (default: repo basename) |
| `remote` | `{push, pull}` — ANY shell line; the binary ships no transport |
| `sources` | native source entries, env-var **names** only |
| `modules` | generated module list of a multi-module root |
| `wiki` | `false` skips wiki generation on `add`/`up` — the graph is the query source, and `ctx-optimize wiki` still builds a complete one on demand. **Absent = true**, so adding this key never turns it off for an existing repo. Exists because the cost is unbounded and paid forever: onboarding chromium wrote 434,597 pages / 1.7 GB into one directory, and the stale-page cleanup re-reads that directory on every later gather |
| `autosync` | `off` (default) / `lazy` / `block` — code-only re-sync on a stale read |
| `instructions` / `skills` / `hooks` | which agent surfaces `install` writes |

Sibling files: `resolutions.json` (below), `adapters/`, the `push`/`pull`
transport scripts, `instructions.md`.

### `scan` — read-only preview

**When**: before `init --scan`, to see exactly which modules would be
declared. **Why**: prints every project found and the exact config.json
`init --scan` would write. Changes nothing.

### `config` — settings, git-style two levels

```sh
ctx-optimize config instructions AGENTS            # machine-global
ctx-optimize config instructions AGENTS --project  # this repo, committable
```

**When**: you want different agent files targeted, or per-repo pinning.
Keys: `instructions`, `skills`, `hooks` (each `CLAUDE|AGENTS|ALL|NONE`).

To keep ctx-optimize out of a repo's agent files entirely, run `ctx-optimize config instructions false --project` (commit `.ctxoptimize/config.json`): `init`/`up` then write no pointer block and no `.ctxoptimize/instructions.md`. For one run, `up --instructions NONE` does the same. An unchanged card is never rewritten.

**Compression is OFF until you turn it on** (`on|off`; also accepts true/false/1/0/yes/no, always prints on|off).
One command, and it installs the hooks for you:

```sh
ctx-optimize config input-compress on             # text + image; installs the hooks (Claude Code, Devin, Copilot CLI) if missing
ctx-optimize config input-compress text on|off    # tool-result (text) compression only
ctx-optimize config input-compress image on|off   # image shrinking only
ctx-optimize config input-compress audit on|off   # the measurement rows behind usage --compress; OFF by default (not the mutation log)
ctx-optimize config store-max 5%                  # limit for everything we write: 5% | 2GB | 800MB (default: 5% of the disk, at most 3 GB)
ctx-optimize config store-auto-prune on|off      # up / add / sync enforce that cap by themselves (default on)
ctx-optimize config input-compress on --project   # this repo only (committable; hooks are still user-level, a project setting never installs them)
ctx-optimize config input-compress text unset --project  # inherit again (unset|inherit work on every switch; see config-scope.md)
ctx-optimize config input-compress on --global    # the machine-wide default (same as no flag)
ctx-optimize config input-compress                # every setting: value, default, range, source; usage; where results are
ctx-optimize config input-compress max-lines 100  # a setting (add --project for this repo; keep-days and max-store-mb are machine-only); keys: lines, bytes, line-bytes, max-lines, keep-days, max-store-mb, image-max-edge, shunt-mode, shunt-lines, shunt-bytes, smart-test-run, smart-diagnostics, smart-listing, smart-collapse
ctx-optimize config                               # every key with its effective value + source (default|global|project)
```

**Why**: nothing changes for a user until they run it. `on` writes the switch, then installs the missing hooks for every
host found (honouring the `hooks` key: `NONE` writes no hook files and prints the manual command) and prints what it did per
host. `off` leaves the hooks installed: they pass through untouched (reason `disabled` in `compress.ndjson`);
`ctx-optimize uninstall` removes the files. Project beats global; `all off` beats everything; an explicit key beats `all on`.
Hooks go where the host reads its settings: `$CLAUDE_CONFIG_DIR/settings.json` when that variable is set, else `~/.claude/settings.json` (from 0.23.0, `install --claude` puts the skill and the `CLAUDE.md` rule in the same folder; Devin, OpenCode and Copilot keep `~/.claude/skills`). Reads never write: with no flag a read shows the effective value and its source, with `--project` or `--global` only that
file. `--project` and `--global` together is an error. The explicit verbs you type (`compress`, `image shrink`,
`read-lines`, `usage`) keep working. `status` shows a `switches:` line while anything is off.
Manual path: `install --claude --compress` (also `--devin`, `--copilot`) installs only the hooks and prints `run: ctx-optimize config input-compress on`. Copilot's hook file lives in `$COPILOT_HOME/hooks` (default `~/.copilot/hooks`); details and limits: [hooks.md](hooks.md#github-copilot-cli-adr-2026-12-06-copilot-host).
OpenCode (v2): `config input-compress on` also writes the managed plugin `<config>/plugins/ctx-optimize.js` when OpenCode is found and `hooks` is `ALL`; `install --opencode --compress` does it by hand. A 1.x runtime is refused with a message, a user file of the same name is never overwritten. Details and limits: [hooks.md](hooks.md#opencode-adr-2026-12-06-opencode-host).

**Scope, precedence, the machine veto for gated switches (shunt, audit, output delegation), what an agent is told about repo-declared commands, and the dashboard Scope tab:** [config-scope.md](config-scope.md).

**Audit (measurement) is its own switch, off by default (v0.18.1).** `config input-compress audit on` makes the hooks write the `compress.ndjson` rows that `usage --compress`, `status` and the dashboard read. Off, the hooks build and write nothing for it and compression is unchanged; `usage --compress` then says "audit is OFF" and prints the command instead of showing old rows as current (older rows stay readable). `all on|off` never touches it. It is not the mutation log: `audit.ndjson` (`ctx-optimize log`: who changed which config or store) is always on.
(`external-worker` and `all` are the other two switches; `delegate run` refuses while `external-worker` is off. It is stored as `output_delegation`, and that name still works. It is not `output-delegate`, below.)

### `model` — optional ToolNexus models (off by default)

```sh
ctx-optimize model status                    # what is configured (names only, no dial)
ctx-optimize model test decision|completion  # ONE explicit call to your configured endpoint
```

**When**: you opted into a model via the global `~/ctxoptimize/config.yaml`
(sample: `config.example.yaml`) and want to prove it works. No other verb calls
a model. Full schema, credential rules and limits: [model.md](model.md).

### `install --enable-all` — everything on

```sh
ctx-optimize install --enable-all             # every installed agent
ctx-optimize install --claude --enable-all    # one agent
ctx-optimize install --enable-all --dry-run   # show the changes, write nothing
```

The same as `install`, `config input-compress on`, `config output-delegate on` and `config shunt on`, in that order. A part an agent does not support is reported, not an error. If one part fails the others still run and the exit status is non-zero. With an agent flag only that agent's files are written, but compression and the gate are machine-wide switches, so they also apply to other agents that already have our hooks. `external-worker` and `audit` are not touched, and your `advisorModel` is never changed.

### `config output-delegate` — helper agents on or off

```sh
ctx-optimize config output-delegate                 # status for every agent, changes nothing
ctx-optimize config output-delegate on --claude     # also --devin --opencode --copilot --agy; flags combine
ctx-optimize config output-delegate off             # no agent flag = --all
ctx-optimize config output-delegate on --dry-run    # show the changes; --json for a machine
```

The same code as `delegate <host> on|off`, which keeps the model options. Machine-wide only (`--project` is refused). Not available on Codex. `--all` changes only installed agents (the program is on `PATH`, or its config folder holds a file the agent itself wrote) and prints one line each: changed, already on, already off, not installed or failed. One failure does not stop the others; the exit status is then non-zero. An agent you name that is not installed is an error. `off` also works after the agent's program is removed. A second `on` writes nothing, and a file you wrote is never overwritten.

### `delegate <host>` — host-native subagent & model routing (opt-in)

```sh
ctx-optimize delegate hosts [--json]
ctx-optimize delegate claude models [--json]
ctx-optimize delegate claude setup
ctx-optimize delegate claude on [--dry-run] [--subagent-model M] [--subagent-effort E] [--force-model] [--fix-advisor]
ctx-optimize delegate claude off [--dry-run]
ctx-optimize delegate claude status [--json]
ctx-optimize delegate claude audit [--days 14] [--json]
ctx-optimize delegate copilot models|setup|on|off|status|audit   # GitHub Copilot CLI: managed ctx-*.agent.md files in $COPILOT_HOME/agents (see delegate.md)
```

OpenCode: `ctx-optimize delegate opencode models|setup|on|off|status|audit` (same flags; models are `provider/model`, a role with none inherits the lead's; `audit` is empty).

**When**: you want your lead session on a frontier model (e.g. Opus `high`) while routing subagents (`ctx-scout` Haiku, `ctx-builder`/`ctx-researcher`/`ctx-verifier` Sonnet) and untyped spawns to cheaper tiers. Strictly idempotent, ledger-backed uninstall (`off`), dynamic model discovery (aliases auto-upgrade across model versions), and explicit `restart_required` reporting. Full details: [delegate.md](delegate.md).

---

## Gather

### `add .` — full gather

**When**: first build, and whenever you want adapter scripts included.
**Why**: code (tree-sitter, 13 embedded languages + packs), markdown docs,
framework routes, build-tool manifests, k8s topology, git co-change — plus
every adapter script in `.ctxoptimize/adapters/`. Re-gather prunes stale
nodes (producer-scoped truth). A >50% shrink of one producer is refused
unless `--force` — that guard protects module stores; the monorepo root
residual is exempt (its scope legitimately follows the module list). At a
multi-module root it fans out one worker per module (`--jobs N`) and
refreshes the navigator, printing live `[3/17] services/api` progress to
stderr while the detailed results stay ordered on stdout.

### `add --rebuild` — the guaranteed resync

**When**: you want the store rebuilt from nothing, or a *retired* producer's
nodes gone for certain.
**Why**: `Replace` is producer-scoped, so a producer that stops running is never
replaced and its nodes survive every incremental gather — delete an adapter
script and its nodes stay in the graph, even under `--force`. A normal `add` now
**reports** those:

```
note: 1 retired producer(s) still in the graph: mine — they no longer run, so their nodes are stale.
      prune with `ctx-optimize add . --force` (a complete run), or `store delete --yes && add .` to rebuild.
```

Reported rather than auto-pruned, because absence means either "retired" *or*
"did not run this time" (`--no-adapters`, unchanged git HEAD, a failed lane), and
deleting a lane's data because it did not run would be far worse than a stale
node. Pruning needs a run with no skips and no failures.

`--rebuild` drops the store(s) this `add` will write and gathers into an empty
one. It uses the same task plan as the gather, so it cannot drop a key the gather
will not rewrite; nested module stores are kept (each is rebuilt by its own
task); audited.

### `sync` — fast lane

**When**: "code changed, refresh the store" in your inner loop.
**Why**: `add .` minus adapter scripts — safe because Replace is
producer-scoped, so adapter nodes stay put.

### `add <ENV_NAME>` — native source

**When**: getting a database / bucket / queue / external API into the store.
**Why**: the env var's value is a URL; the scheme picks a wire-native
connector. See [sources](sources.md).

### `add --json -` — the universal door

**When**: anything else that can print a batch. **Why**: strictly validated
upsert; the whole [adapter contract](adapters.md) in one flag.

### `adapters run [name]` / `adapters list` / `adapters help <scheme>`

**When**: run the slow adapter scripts on demand (all, or one by name); see
what's registered; get the paste-ready setup card for a source scheme.

### `capture <ENV_NAME>` — debug primitive

**When**: a source misbehaves, or an adapter script needs to compose.
**Why**: one connector dial → Batch JSON on stdout, no store write.

---

## Ask — pick by intent

| Intent | Verb | Why this one |
|---|---|---|
| **Find** — you have words, want locations | `query "<2-4 terms>"` | ranked, cited, signatures; complete hits under a token budget |
| **Inspect** a known symbol | `card X` | signature + doc + callers + callees, no file read |
| **About to EDIT** | `change-plan X` | ONE call: signature + callers + blast radius + which tests to run + co-change history; replaces a query/card/affected/grep chain |
| **Chain 3+ calls** | `code run -` | ONE process, one program: query, then card on the hits, then change-plan; returns only what you filter (see [`code`](#code--one-program-instead-of-many-verb-calls)) |
| **Blast radius** only | `affected X [--depth N]` | reverse impact: what breaks if X changes |
| **Connection** | `path "A" "B"` | shortest path between two nodes |
| **Orient** in a new repo | `hubs --top 10` | most-connected nodes; also read the generated `wiki/` |
| **Explain** a node | `explain X` | plain-language node + neighborhood |
| **Boundaries** — what does this call out to / expose | `boundaries` | CONSUMES/PROVIDES split, grouped by transport, secrets by NAME, `file:line` each. `query` cannot reach these |
| **Check a citation** | `verify "file.go:L10-L20"` | node exists, file exists, range in bounds, drift vs gather-time HEAD; exit 0 only when ALL claims hold |

Scope follows your cwd: inside a module dir you get that module (zero hits
escalate repo-wide); at a monorepo root, queries federate via the navigator
(`--modules all|a,b`, `--root`). Name resolution is honest: fuzzy matches
announce themselves, fuzzy ties refuse with candidates (`--fuzzy` overrides). A bare method name resolves to its one `Type.method`;
a name that does not exist says so (exit 1) instead of answering with a look-alike.

### `code` — one program instead of many verb calls

`ctx-optimize code run - --input '{"terms":"refund"}' --json` runs a small
JavaScript-subset program in ONE process. The six read-only verbs are
operations (`ops.ctx.query`, `card`, `change_plan`, `affected`, `path`, `hubs`);
each `await`ed call resolves to the verb's JSON object, so you filter inside the
program and only the result is printed. Nothing that writes the store is exposed.

```js
const words = Array.isArray(input.terms) ? input.terms.join(" ") : input.terms;
const q = await ops.ctx.query({args: [words, "--budget", "1500"]});
const hits = (q.result ? q.result : q).hits.slice(0, 5); // multi-module scopes answer {scope, result}
const cards = await Promise.all(hits.map(h => ops.ctx.card({args: [h.node.label]})));
const plan = await ops.ctx.change_plan({args: [hits[0].node.label]});
({symbols: cards.map(c => c.signature), plan})
```

Guard rails (a program cannot see the stderr notes the CLI prints, so these
are errors, not warnings): a mistyped flag throws (`unknown flag --bogus ...,
accepted: ...`), and a name that is not found exactly throws with the nearest
match (`"X" was not found exactly; the nearest match is "..."`); pass `--fuzzy`
to accept a near match. `check` catches syntax errors and a typo'd operation
(`did you mean "ctx.query"?`), a hyphenated name, and wrong literal argument
types or unknown properties, all without running anything; non-literal arguments are
checked when the call runs.

**Modules first.** The binary ships four tested JS modules so an agent imports a
recipe instead of composing raw ops: `ctx:edit` (`planEdit`, `planEdits`: signature,
callers, impacted files, tests to run, co-changed files; many symbols merged),
`ctx:find` (`findCards`), `ctx:impact` (`blastRadius`) and `ctx:orient` (`orient`,
`connect`). `code modules` lists them and `code describe ctx:edit` shows each export's
doc. Example: `import { planEdits } from "ctx:edit"` then `await planEdits(input.symbols)`.
Modules can only call the six operations, so they add no privilege.

Use it for 3+ dependent calls; a single question stays a plain verb. Also
`code operations`, `code describe <op>`, `code check <file|->` (validates, runs
nothing), `code docs`. `--json` prints one object `{ok, value, error?,
diagnostics?, ms}`. Exit codes: 0 ok, 1 ran and failed, 2 nothing ran. A
failing verb throws, so use try/catch. Measured (query, card x5, change-plan;
best of 5 on this repo): seven processes 63 ms / 22,538 bytes back, one
`code run` 29 ms / 825 bytes back.

### `compress` and `read-lines` — shrink a large output, keep every byte recoverable

`some-command 2>&1 | ctx-optimize compress --command "some-command" --exit-code $?` is deterministic and
needs no model. Output of at most 25 lines (and 8 KB) is printed unchanged. A larger one is saved exactly as an
artifact (`<store>/artifacts/<hash>.txt`, owner-only, removed after 7 days, kept as `.txt.gz` after three days) and replaced by the first three, middle
three and last three lines plus every line with an error, warning, exception, failure or pass/fail verdict:

```text
1 | Build started
2 | Restoring packages
3 | Restore complete
...
25 | WARNING: Deprecated API
...
36 | ERROR: Compilation failed
...
499 | Processing modules
500 | Validating dependencies
501 | Running checks
...
998 | Tests passed: 98
999 | Tests failed: 2
1000 | Build failed
exit status: 1

Original: /Users/you/ctxoptimize/artifacts/3f9a0c7e12b4d5a6.txt
Read specific lines: ctx-optimize read-lines /Users/you/ctxoptimize/artifacts/3f9a0c7e12b4d5a6.txt --from 4 --to 24
```

Line numbers are the original's; `...` marks omitted lines; `exit status` appears only when you pass the real
`--exit-code` (never guessed). `read-lines <artifact> --from N --to M` returns exactly those lines, uncompressed, and
only reads artifacts (a source path is refused as "not a saved output"). Output of `ctx-optimize` commands (`--command`), a result that already points at an
artifact, a preview that would not be smaller, or any storage failure is returned unchanged. A line over 400 bytes
is clipped in the preview (the artifact keeps it whole). Tune: `ctx-optimize config input-compress lines 40`
(also `bytes`, `line-bytes`, `max-lines` (preview budget, default 100), `keep-days`, `max-store-mb` (total size cap of saved outputs, default 1024); 0 = default; `ctx-optimize config input-compress` lists them all); `--lines/--bytes/--line-bytes/--max-lines`
override per call. `--json` prints `{text, changed, artifact}`.

### `image shrink` — a smaller copy of a screenshot for the model

`ctx-optimize image shrink shot.png [--edge N] [--json]` prints the path of a copy whose long edge is at most N (default
`input-compress image-max-edge`, 1024), in `<store>/artifacts/images/`. The original is never changed. A PNG stays a PNG, a JPEG is
re-encoded at quality 85; an image already at or under the edge, a GIF/WebP, or a missing or corrupt file is printed back
unchanged, so the output is always safe to read. Deterministic (the same bytes every run). `--json` prints
`{path, changed, reason, from, to, bytes_in, bytes_out, edge}`; put the file name before `--json`. The agent hook that does this
automatically is in [hooks.md](hooks.md#images-the-agent-reads-adr-55).

### `image card` — the OCR card the hook would give the model

`ctx-optimize image card shot.png [--host claude|devin] [--json]` prints the card for an image with the current `image-*` settings (ADR 56): the OCR text,
then a menu of pixel copies, which it writes to `<store>/artifacts/images/`. Needs an OCR engine; `ctx-optimize config input-compress image ocr-check` runs
the engine on a built-in sample and says what is wrong when it cannot. Settings: `image-mode off|shrink|ocr`, `image-ocr-engine auto|os|command`,
`image-ocr-command`, `image-ocr-format text|json|tesseract-tsv`, `image-ocr-timeout-ms`, `image-variants`, `image-small-floor`, `image-gray`.
The opt-in large-read gate has its own three words (defaults `off`, 350, 65536; `ctx-optimize config input-compress shunt-mode route` installs the Claude hook, `off` leaves it passing through, `uninstall` removes it): `shunt-mode off|route`, `shunt-lines`, `shunt-bytes` ([hooks.md](hooks.md#the-shunt-gate-large-reads-go-to-the-cheap-worker-adr-2026-12-06)).

### A filter that cannot possibly match says so

`--kind` and `--relation` are OPEN vocabularies — adapters mint their own — so
an unknown value must NOT be rejected. But an unknown value used to come back as
a plausible empty answer: `nodes --kind route` printed `(0 nodes)`, exit 0, and a
reader concluded the repo serves nothing. (There is no `route` kind. A served
route is a `port` node with `direction=provides`.)

The fix is disclosure, not rejection. When a result is empty AND a value in the
filter appears NOWHERE in the store, the verb names it and lists what does
exist:

```
$ ctx-optimize nodes --kind route
(0 nodes)  — no node in this store has kind "route";
            kinds present: class, config, dependency, document, file, function,
            method, module, port, section, service, type
```

- **Exit code stays 0.** An empty result is a legitimate answer and scripts
  depend on that. This is disclosure, never an error.
- **A legitimate empty is never decorated.** `--kind file --label zzz` returns a
  bare `(0 nodes)`: `file` exists, the filter simply matched nothing. Only a
  value that is present on no record at all gets the note — otherwise the note
  would be noise and readers would learn to skip it.
- **Covered dimensions:** `--kind`, `--file-type`, `--relation`, `--confidence`,
  `--producer`, `--scope`, and `--where k=v` — the KEY (`no node carries the key
  "transprt"`, with the keys that exist) and the VALUE (`no node has
  direction="provded"`, with the values that exist). `--label` and `--id-prefix`
  are free-text searches and are deliberately left alone.
- **Covered verbs:** `nodes`, `edges`, `deps`, `query`, `affected`, `hubs`,
  `report`, `export`.
- **Suggestions are bounded and deterministic** — sorted, capped at 20, with
  `(+N more)` when capped, and suppressed entirely for a high-cardinality key
  rather than guessing from an arbitrary sample.
- **`--json` / `--ndjson` never touch stdout.** `nodes`/`edges`/`deps` emit a
  bare array and `export` emits a data document, so there is no envelope to add
  a field to without breaking every existing parse. The disclosure is written to
  **stderr** as one JSON line:

  ```json
  {"filter_disclosure":{"misses":[{"dimension":"kind","stream":"node","value":"route",
    "present":["file","function","port"],"omitted":0,
    "message":"no node in this store has kind \"route\""}]}}
  ```

- **Cost:** nothing on the fast path. The scan that enumerates what exists runs
  ONLY when the result is empty, over the graph the verb had already loaded.

### These verbs answer with facts only — and say when that isn't everything

Call sites the extractor could not attribute are held back as an AMBIGUOUS
shortlist rather than guessed at, and `card`/`explain`/`affected`/`path`/
`hubs`/`change-plan` exclude them. Two things get held back:

- a callee **name defined more than once** in the repo;
- a **method** reached through a receiver whose type was never established —
  the store holds only *your* declarations, so it cannot tell `err.Error()`
  from a call to your own `Error`.

So **a method's blast radius is a floor, not the full set**, and `card` prints
`unattributed callers: N` with the grep that settles it. To walk the shortlist
anyway, add **`--include-ambiguous`** to any of those verbs: widened rows are
marked (`?` on `affected`, a `MAYBE …` heading on `card`/`explain`) and are
candidates to verify, never callers. For a flat list instead:
`edges --relation calls --confidence AMBIGUOUS --to <id>`.

`report` stays facts-only by design — it has its own section for what could
not be resolved.

### Settling an abstention for good — `.ctxoptimize/resolutions.json`

`--include-ambiguous` lets you *look* at a shortlist. This lets the repo **settle**
one, so the same question is not re-derived by every agent forever:

```json
{ "external_methods": ["Error", "String", "Close"] }
```

Bare **method** names whose receivers are never types you own. The store holds only
*your* declarations, so it can never tell `err.Error()` from a call to your own
`Error` — it abstains and shows a shortlist. Listing the name retires that
shortlist. On this repo one declared line retired 98 of them.

Deliberately the one key that **cannot make the graph wrong**: it is consulted
only on the abstention path, so it never deletes a resolved edge
(`MyErr.Error()`, which names its own receiver, still resolves) and there is no
code path from a declaration to an emitted edge at all. It applies only to
receiver-qualified calls — an unqualified `Error()` is a plain function call and
may well be yours.

Malformed is a **hard error, never a warning** (bad JSON, unknown key, a
qualified name, parens, an empty entry): a silently ignored declaration is the
worst outcome, because the author believes it is in force. A declared name that
matches no call site is reported on every gather, so the file cannot rot in
silence.

`init` scaffolds an inert `resolutions.json.sample`.

### `boundaries` — what this system talks to

**When**: "what external APIs do we call", "which env vars are secrets", "what
does it shell out to", "what endpoints does it expose". A C4-style system
context, read from `port` nodes the gather already produced.

```sh
ctx-optimize boundaries                                   # the whole surface
ctx-optimize boundaries --sensitive                       # credential NAMES only
ctx-optimize boundaries --transport network.http --direction consumes
ctx-optimize boundaries --all                             # no budget cap
ctx-optimize boundaries --json                            # otel.* under semconv names
ctx-optimize boundaries verify [--strict] [--record]      # rule drift vs a local floor
```

```
boundaries: 76 ports

CONSUMES (what this system calls out to)
  config.env     30 · 30 external · 1 SENSITIVE · 3 dynamic
      OPENROUTER_API_KEY     INFERRED   SECRET  proof/agent/agent.mjs:L28 (+1 sites)
  process.exec   12 · 12 external · 7 dynamic
      git                    AMBIGUOUS   internal/app/githistory_cli_test.go:L28 (+13 sites)

PROVIDES (what this system exposes)
  network.http   17
      /api/graph             INFERRED    internal/dashboard/dashboard.go:L119

UNRESOLVED  10 port(s) carry a dynamic identifier — os.Getenv(varName) and
            friends. The SITE is certain, the value is not; --all lists them.
```

Read it honestly:

- **A port list is a floor, not a census.** Tiers differ by rule because the
  evidence does: `config.env` is INFERRED and `process.exec` is AMBIGUOUS
  because `os.Getenv(varName)` and `exec.Command(bin)` hide the value behind a
  variable. We report the site and refuse to invent the name.
- **Secrets are NAMES.** A value is never read, stored, or printed.
- **`scope` says `internal`, or says nothing.** There is no `external` value.
  The field is written only when the join fires — a consumed identifier
  matching a `provides` port in the same gather — and on the shipped rules it
  never fires, because consumed identifiers are hosts and provided ones are
  route paths. Absence therefore means "not proven internal" and is NOT
  evidence that a call is third-party. `--external` means "everything not
  proven internal".
- **`query` will not find these.** A hostname scores as prose; use this verb or
  `nodes --kind port`.
- Truncation is always stated (`… 15 more not shown (of 30)`), never silent.

In a monorepo the summary federates: one entry per identifier, carrying the
modules that reach it, rather than the same host counted once per module.

### `status` / `fresh`

**When**: "can I trust this store right now?" `status` prints store facts +
freshness vs git HEAD; `fresh` is the scriptable gate — wire it into hooks/CI
before trusting answers.

| exit | state | what it means | the fix |
|---:|---|---|---|
| 0 | fresh | store matches git HEAD | — |
| 1 | stale | the code moved on | re-gather (`add .`) |
| 2 | unknown | no git provenance | nothing is wrong; freshness just cannot be determined |
| 3 | **partial** | the last gather had producer **lanes fail**, so the store is **incomplete** | look at *why* — re-gathering may not fix it, and `up` retries a partial store in full (adapters included) rather than taking the fast path |

`partial` is a distinct code, not a reuse of `stale`, because the two need
different responses: stale means "old but complete", partial means "a producer
is missing from this graph". `status` and `fresh --json` name the failed lanes.
A hook that gates on `!= 0` keeps working unchanged.

---

## Share

### `remote push` / `remote pull`

**When**: team sharing — one person gathers, everyone pulls.
**Why**: the binary ships NO transport; these run the commands YOU declare in
committed config. See [remote & GitHub](remote-github.md).

### `merge` / `export`

**When**: `merge api worker --into everything` builds one combined view
(derived — re-derive after pull, never sync it). `export --format
json|dot|graphml|csv|obsidian` dumps the graph for OTHER tools — that's not
team sharing.

---

## Maintain

| Verb | When / why |
|---|---|
| `serve` (alias `dashboard`) | visual store management on 127.0.0.1:4747 — repos, onboarding, graph viewer, query, settings; mutations stay loopback-only and audited |
| `log` | print the mutation audit trail (`audit.ndjson`: ts, actor, action, hashes) |
| `wiki` | regenerate the deterministic markdown wiki. Every `add` does this unless the repo sets `"wiki": false` in `.ctxoptimize/config.json` — this verb always builds a **complete** one, so "off" never means "unavailable" |
| `store delete` | delete THIS repo's stores — the root store **and** every module store, at any depth, always the whole repo whichever directory you run it from. Key resolved like `add`/`status` (no path argument), so a sibling repo is never in scope. Prints the full blast radius, then **asks** `[y/N]`; off a terminal nothing is asked and nothing is deleted (`--yes` to opt in). `.ctxoptimize/` is never touched — it is committed config, not a cache. Audited |
| `store gc` | list (dry run) or, with `--yes`, delete linked-worktree stores (`<name>--wt-<id>`) whose checkout no longer exists and is not a live git worktree. Prints the count, the size and how much deleting really frees (a file hardlinked from a live store frees nothing). Scans the whole store root; never touches a main store. Audited |
| `store` | `store [--json]`: what everything we write takes, by kind, the limit and what would go next. |
| `store prune` | apply the limit (`config store-max`, or `store-max-mb`). Dry run by default; `--yes` deletes, audited. Deletes in this order and stops as soon as under: temp leftovers a day old, saved outputs and images, zig and the compiled-wasm cache, log lines past keep-days, stores of worktrees whose checkout is gone, least recently used stores. Never: the repo you run it in, settings, sign-ins, profiles, `audit.ndjson`, grammar packs, a team server's data, anything not ours, symlink targets, anything touched in the last 10 minutes. `up`, `add`, `sync` and session start do the same in a detached background process, at most hourly; over the default limit you are told first and it starts an hour later. `config store-auto-prune off` stops that. |
| `languages add <name\|url>` | any tree-sitter grammar → drop-in pack, no toolchain to install (zig auto-downloaded once, sha256-verified) |
| `routes add` / `manifests add` | teach it your framework's routes / your build tool's manifests via JSON packs |
| `save-result` / `reflect` | record how answers worked out; aggregate into `reflections/LESSONS.md` |
| `install` | skills + hooks for every agent CLI detected — see [agents](agents.md) |
| `update` | update everything: binary (sha256-verified; dev builds left alone), then skills/hooks/global rule. User-invoked ONLY — never a background check. `--check` reports without touching |
| `uninstall` | remove what install wrote; stores + committed repo pointers stay |

---

## The design contract (why you can trust the above)

The binary is deterministic: **no LLM calls, no embeddings, no database, no
credentials at rest**. Network happens only when you ask: your remote
scripts, `update`, `grammar build`'s one-time zig download, and source
capture at your explicit `add`. The only intelligence in the system is the
agent (or human) running the verbs.

### The core promise: we do not invent structure that isn't there

**If it cannot be parsed honestly, it is not indexed — and you are told to
grep.** Every abstention in this tool is one rule wearing different clothes:

| where | what we refuse to invent | what you get instead |
|---|---|---|
| a callee name defined more than once | which one this call site meant | an AMBIGUOUS shortlist + the grep that settles it |
| a method reached through a receiver we never typed | that it targets *our* method | the same, plus `unattributed callers: N` on the card |
| `#` at the start of a line in a `.txt` | that it is a heading | the file as a `document` node, and nothing else |
| a fuzzy name lookup that ties | a winner | ranked candidates and a refusal |
| a credential-shaped value | that it is safe to show | `[redacted]`, on every path |
| a gather whose producer lanes failed | that the store is complete | `fresh` exit 3, naming the lanes |

The measured case for the `.txt` rule: across **30,289 real `.txt` files in 22
repositories**, markdown parsing produced 6,902 `section` nodes of which
**95.1% were comment lines or mid-sentence prose fragments** — `#` is a comment
character in shell, python, conf, `requirements.txt`, `CMakeLists.txt`,
`robots.txt` and licence headers. Linux's 1,695 `.txt` files yielded **zero**
genuine headings. And they were not harmless: they ranked **first**, taking
26–30% of top-10 slots wherever they existed.

A threshold rule ("is `#` a comment character in *this* file?") was designed,
measured, and **rejected** — it needed two invented numbers, and a number nobody
can justify is exactly what this project refuses elsewhere. 95% junk means the
extraction is not worth having, not that it needs tuning.

The cost is stated rather than hidden: a `.txt` that genuinely *is* markdown
(`llms.txt`, prompts kept as `.txt`, a manuscript) is reachable by filename
instead of by content. Rename it `.md`, or grep it — which is what the
[tool-choice ladder](agents.md) already tells you to do for literal text.

**A smaller, predictable loss beats a heuristic that misfires in ways nobody can
enumerate.** That is the whole promise.
