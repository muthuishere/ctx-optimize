# Changelog

All notable changes to ctx-optimize. Format loosely follows
[Keep a Changelog](https://keepachangelog.com/1.1.0/); versions are
[semver](https://semver.org/) and match the published npm package
(`@muthuishere/ctx-optimize`) and the GitHub release tags.

The contract never changes: **the binary is deterministic — no LLM, no DB, no
embeddings, no MCP, no network except your configured remote or team server.**

## [Unreleased]

### Added
- **A team server.** `ctx-optimize serve` with `CTX_SERVER_DATA` (a folder or `s3://bucket/folder`) or a `server.yaml`
  builds and syncs the graphs of allowed git repos and answers `query`, `card`, `affected` and `change-plan` as the
  local CLI does, for the branch each person is on. A repo has one clone and one full copy; every branch and every new
  version is stored as what differs from it. With a bucket several containers share everything. Nothing in an onboarded
  repo is run.
- **Profiles.** `profile login NAME URL` signs this machine in through the browser. `profile add|use|remove`, `--profile`
  and `CTX_OPTIMIZE_PROFILE` choose a server. The default is always `local`. Secrets are written `${env:NAME}`,
  `${sec:NAME}` or `${file:PATH}`.
- `server repos|onboard|sync|remove`; `server sync` alone updates this checkout's branch. Anyone signed in may sync.
- **A public image**, `ghcr.io/muthuishere/ctx-optimize` (amd64, arm64), and compose, Kubernetes and Kamal files attached
  to the release.
- **Blood is an embedded language.** A repo with `.blood` files is indexed with no grammar pack: functions, tests,
  structs, enums, traits, services, layers and types, calls, signatures and docs; `package.blood` dependencies. Uses the
  official tree-sitter-blood grammar (MIT). The binary is about 2.5 MB larger. The first run after upgrading
  re-reads each repo once.

### Changed
- **Smaller files.** Saved outputs older than three days are kept gzipped (`read-lines` takes the printed path as before;
  `cat` on it works for three days), and a compression log past 8 MB moves into gzipped parts that `usage` and the
  dashboard still read. A background pass does it, started by a hook at most once an hour.
- **One disk limit for everything ctx-optimize writes** (`config store-max 5%|2GB|800MB`; default 5% of the disk,
  at most 3 GB, was 5 GB). It now also covers the zig build tool, the compiled-wasm cache in the user cache folder,
  old log lines and temp leftovers, and it cleans in the background after `up`/`add`/`sync` and at session start.
  Over the new default, you are told first and cleaning starts an hour later. Bare `ctx-optimize store [--json]`
  shows what takes the space. `store-max-mb` and `store-auto-prune off` keep working.
- Looking up a name that does not exist is about a quarter faster on a big repo (Kubernetes: 508 ms to 389 ms).

### Fixed
- **Two updates of one store at the same moment no longer mix.** One could leave its nodes beside the other's
  edges. Updates now take turns writing (reading and parsing still run together); lookups never wait. An update that
  another one overtook does not call the store unchanged, so the next one looks again.
- **A full disk keeps the old graph.** Both graph files are written before either replaces the old one, and the error
  says so.
- **The size limit no longer deletes one store too many** when stores share files (a worktree's store and the one it
  came from), and a shared file is counted as freed only when all its names go.
- Two cleaners can no longer both run after one of them died, and a log part written while a cleanup runs is kept.
- Pointing a module at another folder in the config and then back lost its code from the graph: the update said "unchanged".
- **A pulled graph answers from the index.** After `remote pull`, or an `up` that pulls, every lookup loaded the whole
  graph until the next gather. The pull now builds the index for every module.
- The sample push scripts (git and S3) leave `graph/index/` out. It is of no use on another machine and is about a third
  of a big store. If you already copied a sample, add the same line to your script: see `docs/remote-github.md`. An
  index already in a bucket stays there until you delete it; it does no harm.

## [0.25.0] — 2026-12-25

Highlights:
- On big repos an update after an edit is about three times faster, and a lookup takes milliseconds. Kubernetes: 8.0 s to
  2.4 s, and about 330 ms to 20 ms.
- A new git worktree or branch reuses what another checkout already parsed.

### Changed
- **An update parses only the files whose content changed.** The graph files are byte for byte what a build from nothing
  writes. `--force` still parses everything.
- **`query`, `card`, `affected` and `change-plan` answer from an index**, for one store or from the root of a
  multi-module repo. Answers and their order are unchanged. A name that is nowhere in the graph, a phrase given to `card`
  or `affected`, and a filtered `query` still load the whole graph.
- **A new worktree on another branch** starts from the files a sibling checkout has parsed: 2.4 s instead of 9.3 s on
  Kubernetes.
- First build: Kubernetes 9.3 s to 4.4 s. A first build of a multi-module repo is not faster.

### Good to know
- The first gather after upgrading parses every file once.
- The store grows by about 17% on Kubernetes and 25% on the Linux kernel. The new files are only useful on
  the machine that made them. (Corrected 2026-12-26: this said they are never pushed; the sample push scripts did copy them.)

### Added
- The benchmarks page compares 0.25.0 with Google's SpannerCG 0.1.19, including where it is ahead. Runner and raw rows:
  `benchmarks/session/spannercg/`, `benchmarks/results/spannercg-2026-12-25.md`.

## [0.24.0] — 2026-12-24

### Added
- **`install --enable-all`** sets up everything in one command: the skill and hook, compression for text and images,
  helper agents, and the large-read gate. For every installed agent, or only the ones you name (`--claude`, `--devin`,
  ...). `--dry-run` shows the changes first. A plain `install` still leaves the optional parts off.

### Changed
- `install` no longer stops when a `CLAUDE.md` or `AGENTS.md` holds a damaged older copy of our block before the good
  one: it updates the good one. A block without a closing line is still left alone, and the error now names the file.
- The large-read gate says "at least N lines": it stops counting once a file is over the limit, so the old number could be
  too low.
- The website's home page is much shorter. "What works on which host" moved to the limits page.

## [0.23.0] — 2026-12-23

Highlights:
- Helper agents are switched on from `config`, for one agent or for every agent installed.
- A custom Claude folder (`CLAUDE_CONFIG_DIR`) gets the skill, the rule, the hooks and the helpers.

### Added
- **`config output-delegate [on|off]`** switches helper agents on or off for Claude, Devin, OpenCode, Copilot and AGY:
  `--claude --devin --opencode --copilot --agy --all`, `--dry-run`, `--json`. No value shows the status. It runs the
  same code as `delegate <host> on|off`, which is unchanged.

### Changed
- The `output_delegation` switch (`delegate run`) is now shown as `external-worker`. The old name and the stored key
  still work.

### Fixed
- **`CLAUDE_CONFIG_DIR`:** `install --claude` puts the skill and the `CLAUDE.md` rule in that folder, with the hook.
  `uninstall` cleans that folder and `~/.claude`. A linked skill folder stays a link.
- **Helpers in two Claude folders:** each folder has its own undo record, so switching off in one no longer leaves the
  subagent settings in the other. A record written by 0.22.0 is still read.
- **`read-lines` on a source path** says it is not a saved output, instead of `artifact not found`.
- **`delegate devin status`** shows the configured subagent model and where it comes from, instead of "unset". With
  `--json`, `subagent_model` now carries that value and `subagent_model_source` is new.

## [0.22.0] — 2026-12-22

Highlights:
- Claude, OpenCode, Devin and AGY: text compression, image shrink, helper agents and the large-read gate; what works where is in docs/hooks.md. Devin helper agents and everything on AGY are experimental.
- Scripts in Claude code mode get real tool results again.
- Indexing uses far less memory on macOS and Linux.
- Ambiguous or missing names are refused with choices, and incomplete test lists say so.

Compression, image shrink, helper agents and the gate stay off until you switch them on.

### Fixed
- **A name with several definitions is refused** (bare or `Type.member`) by `card`, `change-plan`, `affected`,
  `explain` and `path` (choices listed, exit 1; `--fuzzy` takes the first, except on `path`), and `verify` says
  `ambiguous`. A non-test definition still wins over test ones.
- **`add . | head -3` writes the store.** `add`, `up`, `sync` and `init` no longer die when the reader of their output
  goes away.
- **Claude code mode: a script gets the real tool result.** A call made inside a script (`tool_use_id` `repl_...`, verified on
  2.1.355) is left untouched by the compression hook and the shunt gate and logged as `script-internal`; before, the script got
  a preview and parsed it as data. Images are still shrunk. In code-mode sessions this means command and file text is no longer
  compressed. On agy the same applies once the transcript shows a `run_workflow` script that may call tools.

### Changed
- **Upgrading re-reads each repo once:** the next `add` or `up` re-extracts even if no file changed.
- **A bare method name resolves** to its one `Type.method` in `card`, `affected`, `explain`, `change-plan` and `path`.
- **A name that does not exist now says so** (exit code 1, up to five similar symbols) instead of answering with a
  look-alike. `--fuzzy` takes the first suggestion.
- **TypeScript/JavaScript functions bound to `const` are in the graph.** Calls to and from them are not tracked yet, so
  their callers may be incomplete; `card`, `affected` and `change-plan` say so.
- **`change-plan` and `affected` say when call sites could not be attributed:** the test list is marked incomplete and
  possible test files are named, instead of "none reachable".
- **Skill:** the query table row now asks for likely code names, matching the rule above it.
- **`add` uses far less memory** on macOS and Linux: parser memory now lives outside the Go heap and is committed only as used, and the parse pool is capped at 10 workers. This change does not alter the graph. Windows gets the worker cap only.
- **`usage --compress` and the dashboard count "saved" honestly:** only results the model read directly, shown as gross, read
  back and net (net can be negative). Rows written by earlier versions, and hosts that do not say who reads a result, are listed
  apart and not counted. **Copilot CLI does not say who reads a result, so its savings are not counted yet.** Reading a saved
  original back with `cat` or a file read is now subtracted too. Image tokens are a separate estimate, not checked against what
  the model was billed (`images.unmarked`; `unmarked.bytes_cut`). JSON adds `bytes_gross`, `bytes_read_back`, `gross_only`, `script_internal`, `unmarked`; `bytes_saved`
  is now the net figure.

### Added
- **Devin: routed workers (EXPERIMENTAL).** `delegate devin on` writes four marker-managed user-level subagents (`~/.config/devin/agents/ctx-scout|ctx-builder|ctx-researcher|ctx-verifier.md`, tools scoped per role, model pinned to a discovered model) and sets `agent.subagent_model`, ledger-backed (`off` restores your previous value); it verifies with `devin doctor --json`, and does nothing when `subagents_enabled` is false. Devin labels custom subagents experimental, and so does every `delegate devin` result. A free-plan worker with no model fails, which is why the model is set.
- **Devin: the shunt gate.** `config shunt on` adds a Devin PreToolUse entry (`read`, `exec` cat of a big file, `run_subagent`, `read_subagent`); the first whole read is denied once with a reason the model sees, a worker's own reads are never blocked, and no worker means pass-through. Same keys (`shunt_lines`/`shunt_bytes`), config scope, machine veto and audit rows as Claude. See docs/hooks.md.
- **AGY (Google Antigravity CLI) host, EXPERIMENTAL** (ADR 2026-12-07-agy-host, verified on agy 1.6.2 with a fake model): text compression (savings counted against agy's own cut output), `delegate agy` (four agents on model tiers; routing proven, not quality or cost), and, both off by default, image shrink (`config input-compress agy-image on`; no token saving measured) and the large-read gate (`config shunt on`). `uninstall` restores `hooks.json` byte for byte. See docs/hooks.md.
- Real-host Devin e2e: `e2e/devin/run.sh` (deterministic delegate checks plus live cells, up to 3 attempts each, flakes reported), recorded payloads in `internal/app/testdata/devin/3000.16.16/`.

Limits (stated, not hidden):
- Devin sends no `agent_id` and fires the lead's hooks for a subagent's calls, so the gate identifies workers by a per-session window (foreground: dispatch to result; background: dispatch until `read_subagent` reports completion; 30-minute expiry). Parallel tool calls in one message, the Ctrl+B edge and background subagents can let a lead read pass; every error leans toward allowing. `SubagentStop` never fires on Devin.
- The GPT-class models Devin offers mostly read through `exec` (`cat`, `sed -n`), not the `read` tool; the gate handles both.
- Verified on Devin 3000.16.16 with the small connected models (lead gpt-6-sol-low, workers gpt-6-luna-none).

## [0.21.1] — 2026-12-06

- Release of 0.21.0's content. The v0.21.0 tag's release gate failed, so it published nothing; this is the same code plus the fix below.
- Fix (e2e harness, test-only): a contract's bare argv[0] was resolved on the test process's PATH instead of the isolated PATH the setup built, so `TestContractsPassAgainstTheRealHookBinary` failed wherever ctx-optimize was not already installed (CI, red since the harness merged).

## [0.21.0] — 2026-12-06 (tag only, not published)

Highlights:
- Per-feature switches at global and project scope (ADR 2026-12-06-config-scope): every switch takes on/off/unset (inherit); every read shows the effective value and its source; one project-root resolver for nested dirs and linked worktrees; a graph-injection switch; the shunt gate is inside the switch system; autosync and wiki keys; a dashboard Scope tab.
- Machine veto: a global explicit off beats a project on. A project can turn on shunt routing, audit or output delegation only when the global is explicitly on. The shunt gate never uses a repo-shipped ctx-scout.
- Agent hints never tell the agent to run `up`/`add` in a repo (or monorepo module) that declares remote.pull, adapters or sources; the agent hands that to the user. Commands you type behave as before.
- Dashboard overview: shows tokens saved (estimated), no dollar figure.
- `ctx-e2e`: a real-host e2e engine for contributors (tapes, replay with an egress guard, trace e2e.trace/v1, per-adapter known-egress declarations). It is not part of the main binary.

Behaviour changes (see docs/config-scope.md, "Compatibility"):
- `config input-compress on --project` no longer installs user-level hooks; it prints the global install command.
- `config compress.* --project` no longer writes the global file.
- `all=off` stops the shunt gate (not audit, not graph injection).
- A global `image-mode off` vetoes a project `ocr`.
- A linked worktree nested in a repo uses its own config, not the parent's.

Evidence: task ci green; real-host in klark session ctx-optimize0test on the release tree: Claude + Devin compression 15/0, Copilot 62/0 (scripted endpoint), scope hint H1-H4 pass, shunt veto SH2-SH5 pass. OpenCode was not re-run for this release (its code is unchanged since 0.20.0's 20/20).

## [0.20.0] — 2026-12-06

Highlights:
- GitHub Copilot CLI as a native host: tool-output compression, image shrink, and `delegate copilot` subagents.
- OpenCode (v2 plugin) as a native host: compression of shell, read, glob, grep, webfetch and MCP results, image shrink and OCR card, and `delegate opencode`.
- Fix: saving the dashboard's compression form no longer corrupts the global config; an already corrupted config loads with warnings and is repaired on the next save.

Everything stays off by default: nothing changes for an existing install until you switch compression on.

Known limitations (stated, not hidden):
- Copilot: Windows/PowerShell not driven on a real host; hosted subscription models not tested (verified against a scripted endpoint at zero cost); OCR card degrades to shrink; `view` of large text is refused by Copilot itself.
- OpenCode: verified with a free local ollama model (the default free model was unavailable); a `codemode: true` tool that the model calls directly in the same message as a program is left uncompressed (indistinguishable from an inner call); OpenCode keeps only the last 2000 lines of a shell result before the hook sees it; see docs/hooks.md.
- Shunt gate savings are task dependent (see 0.19.0).
- Real-host evidence for this release on the merged tree: Copilot 62/0, OpenCode 20/20, Claude compress 10/10 checks, Devin 7/7 (Devin's first run in the combined pass flaked 4 checks and passed 7/7 on an isolated re-run).

### Dashboard: saving the compression form no longer corrupts the global config
- The form wrote `image_gray` as a boolean, phantom defaults (`lines` 60, `image_max_edge` 1092) and flat `smart_*` keys; `config` then exited 1 and the hooks ignored every setting. The writer now round-trips what the CLI reads, an unchanged save leaves `config.json` byte-identical, and the loader tolerates the corrupted shape with warnings.

### GitHub Copilot CLI as a native host (ADR 2026-12-06-copilot-host)
- `config input-compress on` / `install --copilot --compress` write one user-level hook file, `$COPILOT_HOME/hooks/ctx-optimize-compress.json` (default `~/.copilot/hooks`), when `copilot` is on PATH: `postToolUse` (`bash|powershell|view|grep|rg|glob|web_fetch`) replaces large results through `modifiedResult` with the shared `compress.Decide`, switches, artifacts and `host: copilot` audit rows; `preToolUse` on `view` shrinks images through `modifiedArgs`. No new config keys; nothing changes until you switch compression on; `uninstall` removes the file.
- Copilot's command `preToolUse` is fail-closed, so the installed entry always exits 0 (a missing or crashing binary leaves the call and its result intact; proven by e2e). Shell exit codes come from the `<shellId: N completed with exit code C>` trailer (a result without it is left alone); a very large shell output that Copilot spilled to a temp file is compressed from the whole file, but only when the whole result is Copilot's stub and the file is one Copilot could have written (its own name pattern, directly in the system temp dir, a regular file you own, written within the hour, starting with the stub's preview, exactly one hard link, no future mtime, never a FIFO, the stub's >= 400-character preview equal to the file's start, opened without blocking and re-checked on the handle); the same notice inside a web page or log is only text (otherwise `spill-unreadable`).
- Saved originals and image copies live in `<tmp>/ctx-optimize-copilot-<uid>/artifacts` because Copilot limits file access (and its shell) to the working dir and the system temp dir; the preview names `read-lines <path> --store <temp root> …`, proven to work for the model through the shell (the default store path was denied in `-p`); OCR card mode degrades to shrink on Copilot (reason `host-file-scope`).
- `ctx-optimize delegate copilot models|setup|on|off|status|audit`: marker-managed `ctx-*.agent.md` custom agents in `$COPILOT_HOME/agents` with tool scoping (read-only roles stay read-only), models discovered never hard-coded, `audit` from `session-state/*/events.jsonl`. Proven on BYOK at zero cost: a lead `task` dispatch to `ctx-scout` sends the sub-agent's requests to the agent file's model with its scoped toolset (the lead keeps its own); `--agent X` as the main session keeps the session model on BYOK.
- Limits stated, not hidden: `view` of text above about 16-20 KB is refused by Copilot itself; images are out of band (only the path rewrite can shrink them); Windows/PowerShell was not driven on a real host (the interactive TUI was, for the image scenario).
- Evidence: `e2e/copilot/run.sh` drives the real Copilot CLI 1.0.117 against a scripted fake endpoint at zero cost (`e2e/results/copilot-2026-12-06.md`, 62 passed, 0 failed); `e2e/lib/guard.sh` now also pins `COPILOT_HOME` and watches the real Copilot hook and agent directories.
- Bundled skill: `references/hosts/copilot.md`.

### OpenCode as a native host (ADR 2026-12-06-opencode-host)
- `ctx-optimize install --opencode [--compress]` and `config input-compress on` write one managed OpenCode v2 plugin (`<config>/plugins/ctx-optimize.js`, `hooks = ALL` gate, never overwrites or removes a user file). It carries no logic: each completed tool call goes to `hook post-tool|pre-tool --host opencode` (the same `compress.Decide`, switches and artifacts as every host) and the plugin applies the reply, failing open.
- Input compression of `shell`, `read`, `glob`, `grep`, `webfetch` and MCP results (MCP recognised by matching the tool's namespace (`ctx.tool.list()`) against the configured servers (`ctx.mcp.list()`) because the 2.3.0 event carries no namespace, and never by a namespace alone; Code Mode programs' inner calls are left alone; non-zero shell exits keep their errors and print `exit status: N`); image shrink (ADR 55) and the OCR card (ADR 56) on `read`, done after the read so OpenCode's external-directory permission is not involved; metrics rows with `host: "opencode"`.
- `ctx-optimize delegate opencode on|off|status|models`: managed `ctx-*.md` subagent files with provider-qualified models (none hard-coded; no model = inherit).
- Platform limitations are listed in docs/hooks.md (v2 plugin API only, background shell, Code Mode, no audit). Verified on a real OpenCode v2.3.0 session with a free local model (20 of 20, including MCP direct and Code Mode, and failure paths): see the ADR evidence and `e2e/results/`. OpenCode keeps only the last 2000 lines of a shell result before the hook sees it. A 1.x `opencode` that shadows the installer's v2 on PATH no longer blocks the install (the version probe runs only what `exec.LookPath` and `~/.opencode/bin` resolve, with a 3 s cap that kills the process group and reads at most 4 KB; an unreadable version installs with a warning). The plugin's MCP registry reads are raced against a 2 s timeout so a hung list never blocks tool calls.

### OpenCode: parallel direct MCP call next to a Code Mode program (release-blocker fix)
- A direct MCP call that the model emits in the same message as an `execute` program was treated as the program's inner call and went to the model uncompressed. A program can only reach `codemode: true` tools, so with an `execute` in flight a call to a `codemode: false` tool (or a built-in) is now compressed; a tool the registry cannot place is still left alone. The registry-read timeout was not the cause (ADR 2026-12-06-opencode-host section 7).

## [0.19.0] — 2026-12-06

Highlights:
- `ctx-optimize run -- <cmd>`: run a build or test command and see only the failures and the exit status, with the full output kept (#54).
- OCR cards for images (opt-in, `config input-compress image-mode ocr`): the agent gets the image's text first and picks a smaller or full copy only when it needs the pixels. Uses the OS's own OCR on macOS, Windows and WSL; your own command (e.g. tesseract) elsewhere.
- `delegate claude on`: route Claude Code's subagents to a cheaper model, with four ready-made workers.
- Optional shunt gate (`shunt-mode route`, off by default): a whole read of a very large file is routed to the cheap read-only worker once.
- Code Mode `findCards` works in multi-module repos, and `query --json` / `card --json` print pure JSON (#53).

Everything is off by default or only acts when typed: nothing changes for an existing install until you switch it on.

### shunt gate: optional PreToolUse gates for large reads (ADR 2026-12-06-shunt-gate)
- New, OFF by default, Claude Code only: `ctx-optimize config input-compress shunt-mode route` installs one PreToolUse hook (`ctx-optimize hook shunt`, matcher `Read|Bash`). A whole `Read`, or a `cat`/`less`/`more`/`head -n BIG`/`tail -n BIG` dump, of a file over `shunt-lines` (350) lines or `shunt-bytes` (65536) bytes is denied once, with a reason that routes the lead to the cheap read-only `ctx-scout` subagent that `delegate claude on` installs. Modelled on Spotify's `shunt` plugin (read from its source); fixes what it gets wrong: `head -5 big` is not blocked, a minified one-liner is caught by bytes, a subagent's own reads are never blocked, and there is a fallback when no worker is installed.
- Targeted reads pass untouched: any `offset`/`limit`/`pages`, small files, images/PDF/notebooks, `sed -n`, `grep`, `head`/`tail` with a small count, and any command with a pipe, redirect, chain, quote, glob or substitution. Safe fallback: mode off, an unreadable config, a non-Claude host (Devin and Karya unchanged), no `ctx-scout` installed, an `agent_id` on the input, an empty session id or a failure to remember the denial all let the original call run. The second whole read of the same file in a session is allowed.
- The deny-once memory is atomic (an O_EXCL lock file per session; 24 parallel hook processes on one file: exactly one deny), a multi-file dump remembers every file it names, and one plainly quoted path (`cat "big file.log"`) is gated like an unquoted one.
- New settings `shunt-mode off|route`, `shunt-lines`, `shunt-bytes` (`compress.shunt_mode|lines|bytes`, per repo with `--project`); `input-compress on` never turns the gate on. The gate makes no model call.
- Real-host evidence and failure paths: `e2e/shunt/run.sh` (`TASK=lookup|enumerate|bigenum`, best of 3) and `e2e/shunt/failures.sh` (no worker, no binary, bad config, tool error, subagent read) with results under `e2e/results/shunt-*`; Claude Code sends `agent_id` for a ctx-scout subagent (verified live). The ADR records that the lead never delegated in the benchmark and that the saving is task dependent. `e2e/compress/run.sh` and `e2e/images/run.sh` now opt their throwaway stores in (compression ships dark), fixing their stale reds.
- Audit: `kind: "shunt"` rows in `compress.ndjson` behind the audit switch (tool, lines, bytes, reason; no path or command); `usage --compress` prints one `shunt:` line and never counts it as saved.
- Image shrink, OCR cards and PostToolUse compression are unchanged (tests pin them with the gate on).
- Test-only: `TestMainBinaryDoesNotLinkToolNexus` matched the substring `internal/delegate` and so failed on the allowed `internal/delegatehost` import (red at HEAD); it now compares exact package paths.

### host-native subagent routing (`delegate <host>`, ADR 2026-12-05)
- New expandable `internal/delegatehost` package (`HostAdapter` interface) with Phase 1 Claude Code adapter (`ctx-optimize delegate hosts`, `ctx-optimize delegate claude models|setup|on|off|status|audit`).
- Dynamic model discovery (`claude models`) reads live models from `settings.json` + recent session logs and defaults to stable family aliases (`opus`, `sonnet`, `haiku`, `fable`, `inherit`) so future model upgrades work without config edits.
- Strictly idempotent `on` and ledger-backed `off`: sets `env.CLAUDE_CODE_SUBAGENT_MODEL` / `CLAUDE_CODE_SUBAGENT_EFFORT`, installs 4 marker-managed subagents (`ctx-scout`, `ctx-builder`, `ctx-researcher`, `ctx-verifier`), installs fixed-text cache-safe `SessionStart` hook (`ctx-optimize hook routing-pointer`), optionally fixes inverted `advisorModel` (`--fix-advisor`), persists choices in `~/ctxoptimize/delegate-hosts.json`, and reports `restart_required`.
- Bundled skill updated with lazy-loaded host references (`references/hosts/claude.md`, `references/hosts/devin.md`) so each CLI loads only its own instructions.
- Live 3-scenario A/B benchmark in isolated worktree (`spikes/delegate-hosts-2026-12-05/AB_RESULTS.md`): -67.9% cost, -47.7% wall time, -81.8% Opus output tokens. **This is ONE run (n=1) of a forced fan-out task, not typical**; see [what ctx-optimize saves in measured sessions](docs/savings.md).

### Code Mode: `findCards` works in multi-module repos (#53)
- `ctx:find` `findCards` read `q.hits`, but from a module or the root of a multi-module repo `ops.ctx.query` answers `{scope, result: {hits}}`, so it threw on `.slice`. It now reads either shape, and also accepts the terms as an array of words.
- `query --json` no longer prints the `[module] no hits — escalating to root` banner on stdout ahead of the JSON (it goes to stderr), and `card --json` carries the `[not in X — found in Y]` note in a `scope` field instead of a line before the object. Both were unparseable, and Code Mode handed a program a string.
- Audit: `planEdit(s)`, `blastRadius`, `orient` and `connect` were checked against real single, module and root stores and read the right shapes. New tests pin every helper against real gathered stores.

### compression at the source (issue #54, ADR 2026-12-04-compress-at-source)
- `ctx-optimize run [--out FILE] [--append] -- <cmd> [args...]`: runs a build/test command, keeps its FULL output (a saved artifact, and FILE if given, live while it runs) and prints the same preview the post-tool hook shows (failures, verdict lines, `exit status: N`, a `read-lines` pointer). The command's own exit code is preserved (128+N for a signal, 127 if it cannot start). A failing Claude Code command is delivered by the host in full and cannot be replaced by a hook; through `run` it is already small. Nothing rewrites a command: it only acts when typed, and with input compression off (the default) it is a plain pass-through (`--out` still works).
- Audit rows (`input-compress audit on`): `run` writes a row (host `run`, session from `CLAUDE_CODE_SESSION_ID`, non-zero `exit`); a pass-through whose command redirects its output to a file is labelled `redirected` instead of `below-threshold`, so `usage --compress --session ID` says why nothing was compressed.
- The global instruction block, the usage card and the skill's compress reference name `run` as the alternative to `cmd > log 2>&1; tail log`.

### image OCR card (ADR 56)
OCR cards for images the agent reads (ADR 56). Opt-in: `config input-compress image-mode ocr` (default stays `shrink`, today's behaviour).
- The read is redirected to a text CARD: the OCR text of the image first, then a menu of pixel copies (your `image-variants`, a recommended size worked out from the smallest text, and the full-resolution copy), all in `<store>/artifacts/images/`. The model reads a copy itself only for colours, layout or exact characters. A read of anything in that folder passes through untouched, and the card never names the original's path, so there is no loop.
- OCR is the operating system's own (Apple Vision on macOS, Windows.Media.Ocr on Windows, and inside WSL the Windows OCR through aos.exe 0.20.0 or newer) via the `github.com/muthuishere/aos/ocr` library: nothing to install, no cgo. Elsewhere, or by choice, your own command: `image-ocr-command "tesseract {{file}} - tsv"` with `image-ocr-format text|json|tesseract-tsv` (run without a shell, 5 s timeout; machine-only, a repo cannot choose a program to run). Linux: `scripts/install-ocr.sh`.
- Any failure (no engine, a timeout, no text found, a bad card template) falls back to the ADR 55 shrink and never blocks the read; the fallback reason is a number-only row in `compress.ndjson`.
- New settings: `image-mode`, `image-ocr-engine`, `image-ocr-command`, `image-ocr-format`, `image-ocr-timeout-ms`, `image-variants`, `image-small-floor`, `image-gray`. The card text is a template (defaults for Claude and Devin) that you can override in `<store-root>/image-card.md` or `.ctxoptimize/image-card.md`; an unknown placeholder fails when you turn the mode on or run `image card`.
- New: `ctx-optimize image card <file> [--host claude|devin] [--json]` prints the card; `ctx-optimize config input-compress image ocr-check` runs the engine on a built-in sample and prints engine, time, text and any problem.
- The Claude default card is text-first: the code question is answered from the OCR text with no pixel read.
- `task ci` now cross-builds both binaries for every release target and windows/arm64 with CGO off.

## [0.18.2] — 2026-12-01

Maintenance release; nothing changes in the commands you type.
- The real-host test runners (`e2e/`) now refuse an empty, unset or real store, and fail the run if the real machine's ctx-optimize config, audit log, Claude settings or Devin config change while it runs. Found after other agents on the same machine switched the global compression setting during a test run.
- Internal: one further host adapter for input compression (post-tool replacement, install and detection). It passes everything through unless the host says it honours result replacement, so it cannot report savings that did not happen. No user-facing text for it yet.

## [0.18.1] — 2026-11-30

Highlights:
- `ctx-optimize config input-compress audit on|off`: the measurement rows behind `usage --compress` are **off by default**. Compression itself is unchanged.
- The whole store root is capped at **5 GB** (`config store-max-mb`); `store prune` shows and applies it, and `up` / `add` / `sync` enforce it by themselves.
- `status` no longer says "off by default" while compression is on.

### audit switch: measurement is opt-in (ADR 2026-11-30-audit-switch-store-cap)
- `ctx-optimize config input-compress audit on|off [--project|--global]` (stored as `compress_audit`). Off (the default): the hooks write no `compress.ndjson` rows (decision, disabled, image, recovery) and build no event; tool-result compression, image shrink and `read-lines` behave exactly as before. On: the 0.18.0 behaviour. `all on|off` never touches it.
- This is **not** the mutation log: `audit.ndjson` (the `log` verb, every config/store change) stays always on. Help names the two apart: "audit" (measurement rows) vs "mutation log".
- `usage --compress` (and its `--json`, field `audit`), `status` and the dashboard panel say "audit is OFF" with the command to turn it on instead of presenting old rows as current; rows recorded earlier stay readable.
- Measured in-process, one post-tool hook call on a 600-line result: 406 vs 426 allocations and 130.4 vs 132.7 KB with audit off vs on; the time difference (about 0.1 ms) is inside the noise on a loaded machine and is dwarfed by the 4 ms process start. The saving is a file append per hook call and a smaller `compress.ndjson`, not CPU you would notice.
- The one table of on/off words (`text`, `image`, `audit`) now feeds help, the bare listing, the wrong-word error and the accepted words.

### store size cap, default 5 GB (ADR 2026-11-30-audit-switch-store-cap)
- `config store-max-mb [N]` (whole store root, global only, default 5120, 0 = default) and `config store-auto-prune [on|off]` (default on). `input-compress max-store-mb` (saved outputs, 1024) stays and is a separate, smaller cap.
- `ctx-optimize store prune [--yes]`: dry run by default. Over the cap it deletes, stopping as soon as under: (1) saved outputs and shrunk images, oldest first; (2) stores of linked worktrees whose checkout is gone (what `store gc` lists); (3) stores of repos and live worktrees, least recently used first (freshest of the last query and the last gather). Never deleted: the store of the repo you run it in (nested modules, and the base repo from a worktree), `config.json`, `config.yaml`, `audit.ndjson`, `compress.ndjson`, `grammars/`, `toolchain/`, anything that is not a store, symlinks, anything touched in the last 10 minutes. Audited.
- Automatic: `up`, `add` and `sync` check once per invocation (never in a hook, never on a read verb), print one line per kind deleted, and write audit lines. Under the cap the check costs one 19 µs file read; the root is re-walked at most once an hour (150-210 ms for 1 GB, 24,000 files, 71 entries).
- Graphs and wikis are derived and `up` rebuilds them; reflections, usage history and `add --json` captures of a deleted store are not rebuilt (the output says so).

### fixes
- `status` printed "(off by default - ctx-optimize config input-compress on)" even when compression was on. It now shows the real state of text, image and audit and prints the hint only when text or image is off.
- `config` lists `store-max-mb` and `store-auto-prune`; `input-compress max-store-mb` says it is the saved-output cap and points at the whole-root one.

## [0.18.0] — 2026-11-29

- Input compression (text and image) for Claude Code and Devin CLI, **off by default**; turn it on with `ctx-optimize config input-compress on`.
- Worktree-aware stores (#39): every linked git worktree gets its own store.
- **Behaviour change:** git submodule files are no longer gathered into the parent graph.
- Worktrees reuse an existing store's modules by git proof instead of gathering them again (#40), and `ctx-optimize store gc` lists and removes the stores of vanished worktrees (#41).

### compression ships OFF; `config input-compress on` is the one step (ADR 2026-11-29-switches-default-off)
- Claude hooks are installed to (and detected, removed and audited at) `$CLAUDE_CONFIG_DIR/settings.json` when that variable is set, else `~/.claude/settings.json`. Tuning words echo as `input-compress max-lines = 60`, and every per-result word (`lines`, `bytes`, `line-bytes`, `max-lines`, `image-max-edge`, `smart-*`) takes `--project` (the repo's value beats the global one, read by the hooks); `keep-days` and `max-store-mb` stay machine-wide.
- Deploy dark: tool-result compression, image shrink and output delegation are **off until switched on** (absent used to mean on; no release had the switches). Nothing changes for a user by upgrading.
- `ctx-optimize config input-compress on` turns text and image compression on **and installs the hooks** for every host found (Claude Code, Devin), honouring `hooks` (NONE writes nothing and prints the manual command). `input-compress text|image on|off` for one half; `off` keeps the hooks as pass-through (reason `disabled`). `--project` this repo, `--global` (default) the machine; both together is an error. Reads never write.
- `config input-compress` lists both switches and every setting (value, default, range, source) and the usage; settings are reached as `config input-compress max-lines 100` (lines, bytes, line-bytes, max-lines, keep-days, max-store-mb, image-max-edge, smart-*). The dotted `compress.*` keys keep working. One table feeds help, listing and errors.
- `install --claude|--devin --compress` still installs only the hooks and now prints `run: ctx-optimize config input-compress on`; `status` shows `switches:` while off. The skill answers "turn on compression", "is it on?", "this repo only".

### worktree module reuse and store gc (#40, #41, ADR 2026-11-29-worktree-aware-store: B0, C1, C2)
- A linked worktree no longer gathers every module from scratch. For a module (or the root residual) with no record yet, the gather looks for a SOURCE store of the same repo (main's first, then any other worktree store of that repo whose checkout still exists, most recent first) and takes it when git proves the content is the same: `git diff <source HEAD> HEAD` over the module's paths is empty; the source was recorded clean (no uncommitted or untracked change, not a sparse checkout) and the worktree's paths are clean now; the boundary rules signature, the ignore rules (root and global `.gitignore`, `info/exclude`), the repo's `.ctxoptimize/` packs and the machine-wide packs, the gathered dirs and excludes, and the binary version are all equal. One `git status` and one `git diff` per run decide it for every module.
- Same HEAD: `graph/nodes.ndjson`, `graph/edges.ndjson` and the lookup index are hardlinked (copy on any link error). Different HEAD: they are copied and only the git-history lane re-runs for that module (co-change edges depend on history, not the tree), so the store equals a cold gather. `manifest.json` and `source.json` are written fresh, `sources.json` copied; usage, feedback, metrics, reflections, cards, audit files and wiki pages are never linked or copied. Each module prints `reused (linked|copied) from <store>`. `add --force` never seeds. The matrix oracle (byte-identical to a cold gather) holds for every case.
- Source records gain `clean`, `inputs_sig`, `scope_sig`, `tool`, `adapters_skipped` and `history_stale`. A store written before this release has none of them, so it is never taken as a source: the first gather after upgrading in main refreshes them (a module whose tree is unchanged is NOT re-gathered by this alone; run `add --force` or touch a file, or let the next real change do it).
- The root residual no longer forces every gather. It used to pass `force` (so it never short-circuited, always re-ran the git-history lane, wiki and index, and pruned retired producers); it now bypasses only the shrink guard, which is the reason it was forced (declaring a module moves most of the root's nodes). The module list is part of what its unchanged-check compares, so adding or removing a module re-gathers it. Visible effect: an unchanged root now prints "unchanged" like every module, and retired producers are pruned only by `add --force`.
- `ctx-optimize store gc` lists linked-worktree stores (`<name>--wt-<id>`) whose recorded checkout no longer exists and is not a live git worktree (registered with its `.git` present, or locked); a worktree moved with `git worktree move` stays. Dry run by default, prints the count and the size (and how much deleting really frees: a hardlink shared with a live store frees nothing); `--yes` deletes and writes an audit line per store. It scans the whole store root and never touches a main store.
- `up` prints one line when THIS repo has orphaned worktree stores (count, size, the gc command). It never deletes. In a linked worktree whose repo has a sibling store, `up` reuses it instead of running `remote.pull` (a pulled graph describes the team's checkout); a pull that does run first replaces any hardlinked store file by a private copy, so a `cp` or `rsync --inplace` script cannot write through into another checkout's store.
- Tests: the matrix's B0 and C1 groups run (the shared world now restores main after the A2 copy scenario); new tests for reuse from a sibling worktree, a rewrite on either side leaving the other byte-identical, queries leaving the source byte-unchanged, copied stores ending with a current index, the residual's shrink-guard reason and module-list change, gc on removed, moved and locked worktrees, and the store seed primitives.

### worktree-aware store identity (#39, ADR 2026-11-29-worktree-aware-store: A1, A1b, A1c, A2)
- A linked git worktree gets its own store key, `<name>--wt-<id>`, where `<name>` is what the main checkout resolves to (its pinned config `name`, else its directory basename) and `<id>` is git's own worktree id. The main checkout keeps its key, so existing stores, remote push/pull and committed pointer blocks keep working. Detection reads the `.git` file and the `commondir` file next to it: no git process. Submodules, plain clones and non-git directories are untouched. A multi-module repo changes only the root segment (`<name>--wt-<id>/<module>`). A bare repository with only worktrees is named by its pinned config name, else the bare directory name without `.git`.
- Before this, every worktree of a repo shared one store: `up` and `fresh` said "up to date" in a worktree 30 commits behind, and a gather there replaced main's graph. A worktree's gather, queries, `fresh`, `status`, `save-result` and `remote push|pull` (`CTX_STORE_KEY`) now all use its own key.
- One store resolution for every verb: `status`, `fresh`, `save-result` and the other `openStore` callers go through the same scope walk as `add`/`up`/`query` (a subdirectory reads the root's store). The config walk stops at the top of a linked worktree, so a worktree nested in its main checkout never inherits main's config. A read verb (`fresh`, `status`, `query`, `card`, `verify`, `export`, ...) no longer creates a store directory for a path it does not know.
- The gather walks (code, markdown, manifests, boundaries, `search`) and `treeSignature` skip any subdirectory that holds its own `.git` (a nested checkout, a linked worktree inside the repo, a git submodule). `init --scan` skips linked worktrees only. Behaviour change: a git submodule's files were gathered into the parent's graph before; they are not now (gather the submodule itself for its graph).
- Freshness considers the checkout it runs from: when a store has recorded sources and none belongs to the current checkout, `fresh`/`status`/`up` report stale ("gathered from X, not from this checkout") and `up` re-gathers, instead of "up to date". A source recorded from elsewhere still counts when it carries no git head, or was gathered at exactly this checkout's HEAD (a store pulled by `remote.pull` onto a clone). `up` answers a foreign store with a forced full gather (adapters included) and every gather forgets source records that belong to other trees, so a store an old shared key clobbered repairs itself on the next `up` in the main checkout.
- `init` in a linked worktree writes the repo's name, not the worktree directory's, into a new config. The committed pointer block and `instructions.md` say that a worktree has its own store.
- Tests: the worktree matrix now runs its A1/A2 scenarios (they shared one world per codebase to keep the time down), gained the golden multi-module and boundary repos, and `internal/gitwt` has its own detection tests.

### compress every big tool result (ADR 54)
- One catch-all `PostToolUse` hook (matcher `*`) on Claude Code and Devin replaces the Bash/exec-only entries; `install --claude|--devin --compress` migrates an old entry (the user's own hooks in the same group stay) and `uninstall` removes it. The trigger is size, not the tool.
- Claude `Read`, `Grep`, `Glob`, `WebFetch` are replaced in their own object shape, MCP results via `updatedMCPToolOutput` (a >25k-token result is sized from the saved file Claude's pointer names), Devin tools via `{success, output, error}`. An unknown shape passes through and is recorded as `unknown-shape`.
- JSON-aware preview for a one-line JSON document: outline to depth 3, array lengths, first 3 items per top-level array, and a pretty sidecar so `read-lines` reaches the middle of a 10 MB one-line JSON.
- A preview built from Devin's overflow file says "Saved by Devin, may be partial." (spike: 8.36 of 10.0 MB).
- New `compress.max_store_mb` (default 1024): oldest saved outputs go first; `status` shows their count, bytes and folder.
- The JSON outline fires for one whole JSON document on at most three lines; NDJSON, header-plus-JSON and pretty-printed JSON keep the line preview.
- Perf: a small pass-through result costs about 5 ms CPU for the whole hook call (4 ms of it process start); an in-process CPU test guards a 2 ms ceiling on the work itself.

### image copies in status, the cap and stats (2026-11-28-image-status)
- Shrunk image copies are listed by `status`, count against `compress.max_store_mb` (oldest first, nothing under a minute old) and each image read adds a numbers-only `image` row to `compress.ndjson` (dimensions, estimated tokens, reason), shown in `usage --compress` and the dashboard. No purge verb exists, so none was added.
- The Claude image hook matcher is now `Read|read`: Devin shrinks with only the Claude hooks installed. `install` upgrades an older entry.

### smaller images for the model (ADR 55)
- `ctx-optimize image shrink <file> [--edge N] [--json]` prints the path of a copy whose long edge is at most N (default `compress.image_max_edge`, 1024). A file already that small, a GIF/WebP, a corrupt or missing file is printed back unchanged. PNG stays PNG; JPEG is re-encoded at quality 85. The copy is content-addressed (`<store>/artifacts/images/<sha>-<edge>.png|jpg`), kept `compress.keep_days` (default 7).
- `hook pre-tool` (no longer a no-op) rewrites `updatedInput` of an image read (Claude `Read`, Devin read tools) to that copy, so the model is sent fewer image tokens (1920x1080: about 2,691 → 777). The user's file is never touched, nothing is auto-approved, every failure passes the original through. Installed by `install --claude|--devin --compress`; `uninstall` removes it.
- Pure standard library (no new dependency; `golang.org/x/image` is not in go.mod): an exact integer area-average resize, so the same input and edge give the same bytes on every platform. 4K PNG shrink: about 0.12 s including decode and encode.
- Limits, verified on both hosts: Claude `@file.png` and pasted images reach the model before any hook runs, so they are not shrunk (ask the agent to read the file instead).
- `e2e/images/run.sh` gained `product` cases that run the real binary and its real `install` output on Claude and Devin.

### error context and a 100-line preview budget (ADR 53)
- The preview is filled to a line budget (`ctx-optimize config compress.max_lines N`, default 100, audited) instead of the 40-diagnostic cap: start/middle/end 3, each error with 3 lines before and 4 after (extended over stack traces, max 20 per block), warnings with 1 line after (identical ones collapsed to `xN identical, lines A-B`), verdict lines, then the rarest remaining lines (IDF over normalized tokens). Over budget, whole error blocks go in first and last first, never split.
- Warning detection covers warn/warning(s), `[WARN]`, `level=warn`, `severity: warning`, `npm WARN`, `deprecated`, `*Warning` classes, logcat `W/`, rust `warning[E…]` and compiler `path:line: warning`.
- A result is replaced only when the preview is smaller than the input (no longer "smaller than the generic preview"); the ADR 51 shapes use the same rules. Short outputs of up to about 100 short lines now pass through whole.
- The per-line classifier is a hand-written word scanner instead of regexps: 900k unique log lines 5.7 s → 1.2 s CPU, 500k cycling lines 0.62 s → 0.055 s, 1M identical lines unchanged (8-10 ms).

### session stats: per-session compression numbers (ADR 2026-11-27-session-stats)
- Every Claude `Bash` and Devin `exec` compress/passthrough decision appends one numbers-only line to `<store>/compress.ndjson` (bytes shown/out, outcome, reason, artifact id, session id). `read-lines` records recoveries. No content is ever stored.
- Command names are recorded only from a fixed known-tools list; any other plain word is recorded as `other`; refused or unsafe commands (quotes, `/`, backslashes, redirection, control bytes, credentials) record nothing by name.
- `ctx-optimize usage --compress [--json] [--session ID]` prints the totals; `/api/usage` carries a `compress` block and the dashboard shows a panel. Estimated tokens are bytes/4, not a tokenizer count.

### `delegate verify` for Node and Python (ADR 47)
- criteria `language` (go|node|python, auto-detected from the baseline): `node --test` and stdlib `unittest` with parent-supplied reporters, same canary/replay/frozen/skip checks as Go.

### install top-up (ADR 46)
- A client installed after first run gets its skill on the next verb (skill dir only; hooks stay with `ctx-optimize install`). The first-run stamp now records `seen` skill dirs, so an uninstalled dir is never re-added. Same gates as first run (terminal, not CI, opt-out env); an explicit `skills` setting is respected.

### delegate report through compression (#24)
- `delegate run` keeps its JSON status intact and shrinks only a large worker `text` to the recoverable preview (`text_artifact` points at the original).

### `delegate verify` (#32, ADR 44)
- `ctx-optimize delegate verify|snapshot`: the parent's independent, model-free check of a delegated result (go test -json events, baseline-test replay over a copy, frozen files, stale-workspace guard); exit 0 only for `verified`.

### automatic install by client detection (#28, ADR 42)
- First run writes one skill copy per detected client (`~/.claude/skills` for Claude Code/Devin/Copilot, `~/.agents/skills` only for Codex-class clients) and registers a fixed-text SessionStart hook in `~/.claude/settings.json` when it parses; no client detected means nothing written.
- `hook post-compaction` / `hook pointer`: Devin re-injection after `/compact` (flag file, one-shot).

### `delegate`: bounded worker loop on your own model (#31, ADR 43)
- `ctx-optimize delegate status|run|cancel` (companion binary): an agent loop on the model you configure (`worker` section), tools confined to one workspace, shell off by default, hard turn/token/time budgets, resumable sessions, transcripts 0600 with retention. Never automatic; no default model.

### Earlier changes (lifecycle hooks, `compress`, optional models)

- **Opt-in lifecycle hooks (issue #26, ADR 40).** `ctx-optimize install --claude --compress`
  adds a `PostToolUse` hook (Bash only) that runs the same `compress` code on a large successful
  result and replaces what the model sees; `--session-check` adds a `SessionStart` check that
  speaks only when a repo needs `ctx-optimize up`. Default `install` is unchanged; merge,
  idempotent, removed by `uninstall`. Verified on Claude Code 2.1.332; Devin 2026.8.18 ignores
  result replacement, so nothing is installed there and `install` says why. A failing command is
  delivered by the host in full (not replaceable). `hook pre-tool` is a reserved no-op. The global
  always-on rule gains two lines about `read-lines`. See docs/hooks.md.

- **`compress` + `read-lines` — recoverable, deterministic compression of large tool
  output (issue #24, ADR 39).** No model. A result over 25 lines (or 8 KB) is saved
  byte for byte under `<store>/artifacts/` (0600, pruned after 7 days) and replaced by the
  first/middle/last three lines plus every error/warning/exception/verdict line, each with its
  original line number and `...` between omitted regions, the artifact path and the exact
  `read-lines` command to get any range back. ctx-optimize's own commands, small outputs and
  anything that fails to save pass through unchanged. Tune with `config compress.lines`.

- **Optional ToolNexus decision and completion models: the foundation (issue #25, ADR 41).**
  One global `~/ctxoptimize/config.yaml` (sample `config.example.yaml`) with independently
  optional `decision` and `completion` sections (`base_url`, `model`, `style`, credential
  reference, `timeout_seconds`, `retries`, `max_tokens`). Credentials are an env-var NAME or a
  trusted executable run as plain argv (no shell); the value never reaches output, errors or the
  audit log. New verbs: `model status` (local, names only) and `model test decision|completion`
  (one explicit call). Reuses ToolNexus `golang` v0.30.0 (`CreateClassifier`+`Ask`,
  `CreateClient`+`Run`); no JevX/ASKX. ToolNexus links only into `ctx-optimize-adapters` (+1.3 MB);
  the main binary gains 18 KB and no init cost. With no config, nothing changes and nothing dials.
  No automatic call, fallback provider, repo-level config or compression use. See `docs/model.md`.

## [0.17.0] — 2026-11-25

- **`code`: ships four JS modules agents import instead of composing raw ops.**
  clicodemode v0.6.2 -> v0.8.0 (modules). `ctx:edit` (`planEdit`, `planEdits`:
  signature, callers, impacted files, tests to run, co-changed files; many symbols
  merged, a misspelled one reported under `missing`), `ctx:find` (`findCards`),
  `ctx:impact` (`blastRadius`), `ctx:orient` (`orient`, `connect`), plus an internal
  `ctx:safe`. Embedded with `go:embed`, checked by `engine.CheckModules()` in the
  tests, one run test per module against a real gathered store. Operations stay
  primitives; modules can only call them, so no new privilege. The bundled skill,
  routing, the committed usage card, README and docs now say "import a module first"
  (`code modules`, `code describe ctx:edit`). ADR 37.

## [0.16.1] — 2026-11-23

- **`code`: clicodemode v0.6.1 -> v0.6.2 (security).** Upstream fixed a symlink
  inside the module root that let an `import` in a Code Mode program read files
  outside it, and added uncatchable resource limits (strings 64 MiB, arrays 10M
  elements, optional op budget). Programs reach ctx-optimize only through its six
  read-only operations, but an agent-written program can still `import`, so take
  the patch. No ctx-optimize behavior changes; the Code Mode tests and `task ci`
  pass on the new version.

## [0.16.0] — 2026-11-23

- **`ctx-optimize code` — one program instead of seven processes.** Embeds
  [clicodemode](https://github.com/muthuishere/clicodemode) v0.6.1 (MIT, pure
  Go, deterministic JS-subset interpreter, no network) over the six read-only
  verbs: `ctx.query`, `ctx.card`, `ctx.change_plan`, `ctx.affected`, `ctx.path`,
  `ctx.hubs`. Nothing that writes the store is exposed. Each call resolves to the
  verb's parsed JSON, so an agent filters inside the program and only the
  answer comes back. Measured on this repo (query -> card on the top 5 ->
  change-plan; best of 5; Mac under load average 5.5): **seven processes 63 ms
  and 22,538 bytes back; one `code run` 29 ms and 825 bytes back — 2.2x faster,
  27x less output (about 5,600 -> 200 tokens).** Cost: +1.45 MB binary
  (51.26 -> 52.72 MB unstripped) and one new dependency (`gopkg.in/yaml.v3`).
  Skill gains `references/code-mode.md` (when to chain, return only what you
  will cite, `code check` first) and a drift test keeps it on all three agent
  surfaces. Guard rails a program needs and the CLI front door usually gives:
  a mistyped flag throws, and a name not found exactly throws naming the nearest
  match (`--fuzzy` opts in). `check` validates syntax, operation names (with
  did-you-mean), hyphenated names and literal argument types without running
  anything; exit codes 0 ok / 1 failed / 2 nothing ran. Read-only: a program
  cannot gather, sync or write the store (tested). clicodemode issue #6, found
  while building this, is fixed upstream in v0.6.1. ADR 2026-11-22-code-mode.

## [0.15.5] — 2026-10-01

- **The bundled skill description is 858 -> 198 characters, and it routes
  BETTER.** v0.15.4 cut it from 4,443 to 858 on the grounds that hosts
  truncate at 1,535 anyway. This release takes it to 198 — roughly 50
  resident tokens, against a 695-character median across the 64 skills on
  the author's machine. Measured the same way (real sessions, 25 queries x 3
  runs, a hit counted only when the session actually runs a ctx-optimize
  command): recall is 1.000 at every size tested, all 13 lanes green, and
  **first-call rate — the store verb being the first tool reached for —
  rises from 0.776 at 858 characters to 0.941 at 198**. Five lanes (sources,
  onboarding, dashboard, customization, boundaries) hold at 100% with no
  vocabulary of their own at all: the `.ctxoptimize` marker plus one clear
  framing does the routing, not the enumeration. The ~30 KB body is
  unchanged, so every lane keeps its full instructions once invoked. ADR 37.

## [0.15.4] — 2026-09-21

- **The bundled skill description is 4,443 -> 858 characters.** It was the
  largest of the 64 skills installed on the author's machine (median 695 B)
  and it was being silently cut: measured off the wire with a capture proxy,
  Claude Code truncates a skill description at 1,535 characters plus an
  ellipsis, so roughly two thirds of ours had never reached a model.
  Anthropic's own `skill-creator` states a 1,024-character hard limit and
  rejects angle brackets — we failed both. The body (~30 KB, loaded only on
  invoke) is unchanged, so nothing the skill can do has changed.
  Verified by 5 runs x 25 queries per arm against a real store: recall
  85/85 on both the old and the new description, all 13 lanes green. Hosts
  that do NOT truncate (toolnexus and other opencode-style runtimes send the
  description verbatim) save the full ~3,600 characters every turn. ADR 35.

## [0.15.3] — 2026-09-14

- **Docs-only release so the npm page stops quoting retracted numbers.** The
  README bundled into 0.15.2 still led with "kernel in 118 seconds, 2.5x
  faster than the next tool" (recorded while gather still built the markdown
  wiki; v0.15 does it in 61 s, competitors not re-run) and query timings that
  had been retracted (ripgrep 1.59 s vs 3.70 s; CodeGraph 880 ms vs 4.0 s).
  They are replaced with sourced side-by-side numbers. No code changes.

## [0.15.2] — 2026-09-14

- **`affected` answers from the index.** The verb an agent runs right before
  editing used to load the whole graph first — 3.3-3.6 s on the linux store,
  slower than ripgrep. It now reads only what the blast radius touches, the
  same contract `card` already had: linux `blk_mq_submit_bio` 3.54 s → 13 ms,
  `submit_bio --ndjson` 3.73 s → 65 ms, `kfree` 4.20 s → 95 ms. Output is
  byte-identical to the full load (stdout, stderr and exit code, 20 cases).
  Giant walks break even rather than regress: a per-level budget, checked
  before a level is paid for, hands anything like `kfree
  --include-ambiguous` (71,519 rows) to the full load.
- **Fixed: the index could answer for the wrong symbol on small stores.** When
  a binary-search probe landed inside one long index line that dominated a
  small index file — a hub with thousands of callers — the lookup returned the
  whole file as one line, giving the hub's edges to a neighbouring key and
  none to the hub. `card`, `query`, `explain` and `affected` could all answer
  wrongly. Kernel-scale stores could not reach it. Also: index probes now start
  at 512 bytes and double instead of reading 16 KB each.
- Benchmark harnesses alternate / rotate arm order per question, so an arm
  warming the prompt cache for the next can no longer bias token results.
- Measured and not shipped: parallel index lookups (slower on macOS — concurrent
  reads of one file serialize in the kernel) and `compact run` (field research:
  ~3% input-token ceiling; RTK measured more expensive). See ADRs 32 and 34.

## [0.15.1] — 2026-09-13

- **The literal sweep agents were told not to use.** `ctx-optimize search` —
  a regex sweep over the extractor's own file set, no `rg`/`grep` needed on
  any OS — was documented as a fallback "where grep is absent", and the
  prompt injected into every agent turn said "grep directly". So on Windows
  agents wrote PowerShell scripts to search, next to a built-in that does it.
  The per-turn hook text (all three variants), the skill, the routing rules
  and the usage card now route literals to `search` first, with its own row
  in the intent table. It is not faster than ripgrep (kernel: 3.18 s vs
  2.06 s) and says so; the rule is to use what is already here unless the
  alternative is dramatically faster — a second tool costs a file set that no
  longer matches the store.
- **Onboarding researches the repo before it builds.** The skill's setup row
  led with "fastest: `ctx-optimize up`", so agents bootstrapped a default
  config on monorepos where the default is wrong. It now requires detecting
  the build system, parsing it, cross-checking `scan`, and grouping src+tests
  into multi-path modules before `init` + `add .`; `up` alone is scoped to a
  verified single-build-root repo or a clone with a committed config. The
  onboarding loop was reordered so that research is step 1 — previously the
  build-system section sat below a numbered loop that finished without it —
  and gained a final check that a test→source edge actually resolved.
- ADRs 32 (from finding to changing) and 33 (market recon) drafted.
- Perf gate note: the corpus tier's wall-clock gate failed on a machine at
  load 84-91. An A/B against the commit that recorded the baseline, same
  machine and window, shows no regression (linux-block CPU 1.51 s → 1.49 s,
  newtonsoft 5.67 s → 5.38 s); the baseline commit itself now misses its own
  314 ms. Baseline left unchanged.

## [0.15.0] — 2026-08-17

- **The repo is the unit: a module grain, and the arrow that joins two
  manifests.** Selecting a repo now draws its MODULES as cards, and an arrow
  between two of them is one module declaring a package a sibling publishes —
  both ends EXTRACTED from a manifest, no inference. Manifests record what a
  module IS for the first time (`publishes` edges from npm `name`, go `module`,
  Cargo `[package] name`, pyproject/poetry `name`), which was the missing half
  of every cross-module join. A spike over 30 multi-module repos decided the
  mechanism: package dependency **2,168** links, HTTP **0** — the opposite of
  where the design started. Clicking a module opens its own store; the repo's
  residual root store is a card like any other (on one repo it held 90% of the
  code); a module scene carries a crumb back up.
- **Three browser storages, not one.** `storage.local` named a coverage we do
  not have — its single rule matches `localStorage`/`sessionStorage` and no
  file or bucket rule exists — so it becomes `storage.browser.local`,
  `.session` and `.cookie`. They differ in LIFETIME and in who else can see
  them: a cookie goes to the server on every request, sessionStorage dies with
  the tab. The split found a real site the old rule could not see —
  `Cookies.set('lang', …)`. **A store gathered before this reports the old
  transport until `add . --force`;** a plain `add` cannot see a rule change,
  which is what the new DATED state exists to say.
- **DATED — a store can sit exactly at git HEAD and still answer in a
  vocabulary the binary dropped.** Stores now record the boundary rule
  vocabulary they ran with, and `status` says when it has moved. A third kind
  of out-of-date, named separately for the same reason `partial` is: stale
  means the code moved on, partial means the gather broke, dated means the
  words changed underneath a store the code never touched.
- **`query` stopped building a whole-graph adjacency map to attach 12
  neighbours.** It read all 5.5M of linux's edges and did 11M map appends on
  every call — 2.37s of a 3.93s verb — while `card` has answered the same
  question through `edges-by-source.idx` in under 20ms. Measured on linux:
  **4.11s → 2.73s**, same top hit, judged floors unmoved. The indexed lane is
  used only when nothing narrowed the graph, because a filtered query must see
  neighbours from the NARROWED graph.
- **Doc links are drawn.** `references` edges have been extracted all along and
  no picture ever drew one, so an ADR half the repo points at looked like an
  orphan. They now lift and draw in their own ink. A headingless markdown file
  is not dead weight either: it contributes a document node findable by
  filename AND an edge per link.
- **The viewer says what it means.** A line is labelled with its TRANSPORT
  rather than a verb (`BOTH CALL 12` between a ui and an api read as "the ui
  calls the api"; it was twelve third parties they both call). Colour carries
  the mode, line style carries the strength of the claim, and the key is one
  row per mode with the shape explained once. A transport plate with no arrow
  names the directories that open it. A level with subsystems but no edges
  between them draws its cards instead of a paragraph explaining that there are
  two. **House is removed and Flow is the default**; the arrangement you drag
  is remembered per scene.
- **The dashboard says which build is serving it.** A stale copy of the binary
  on PATH served for hours while every screen looked correct.

### Corrected

- **The competitor table's CodeGraph column was measured on an easier
  question.** The harness passed only the first word to CodeGraph while every
  other tool got the whole phrase. Re-measured against the same pinned index:
  median 0.79s → **0.86s**, ratio 4.7× → **4.2×**. Its answers are unchanged —
  still `struct request` / `struct tcp`, 0 of 5. Ours was re-taken at the same
  time on a loaded machine, so that column is pessimistic if anything.


- **A filter that cannot possibly match now says so, instead of returning a
  plausible empty answer.** Third instance of the same defect class (after the
  silently-ignored unknown flag and the silently-dropped repeated `--where`, both
  fixed in `1c2e9bf`): `ctx-optimize nodes --kind route` printed `(0 nodes)` and
  exited 0. There is no `route` kind — a served route is a `port` node with
  `direction=provides` — and our own shipped authoring guide taught that exact
  command, so an agent following our instructions concluded the repo serves
  nothing. `--kind` is deliberately an OPEN vocabulary (adapters mint their own),
  so rejecting an unknown value would be wrong; **disclosure** is the fix. When a
  result is empty AND a filter value appears NOWHERE in the store, the verb names
  it and lists what does exist — `(0 nodes)  — no node in this store has kind
  "route"; kinds present: file, function, method, port, section, …`. A REAL value
  narrowed to nothing by the rest of the predicate is a legitimate empty answer
  and is **not** decorated, which is what keeps the note worth reading. Covers
  `--kind`, `--file-type`, `--relation`, `--confidence`, `--producer`, `--scope`
  and `--where k=v` (key and value) across `nodes`, `edges`, `deps`, `query`,
  `affected`, `hubs`, `report`, `export`. **Exit code stays 0** — an empty result
  is a legitimate answer and scripts depend on it. Suggestion lists are sorted,
  capped at 20 with `(+N more)`, and suppressed rather than guessed for a
  high-cardinality key. In `--json`/`--ndjson` mode stdout is left byte-identical
  (a bare array stays a bare array) and the disclosure is written to **stderr** as
  one JSON line, `{"filter_disclosure":{"misses":[…]}}`. Costs nothing on the fast
  path: the enumeration runs only on an empty result, over the graph the verb had
  already loaded — measured on the 2.85M-node linux store, `card` 26ms → 26ms and
  `nodes --kind file` (58,671 hits) unchanged within noise.

- **`scope` on a port stops lying: it says `internal`, or it says nothing.**
  ADR 1 documented `scope` as "internal | external — decided by JOIN, never by
  guess". Measured on two real stores, the join had **never once matched**:
  56 external / 0 internal here, 163 external / 0 internal across reqsume's
  seven modules. The cause is structural — every shipped `consumes` rule on
  `network.http` yields a **host** (`api.openai.com`) and every shipped
  `provides` rule yields a **route path** (`/orders`), so string equality
  between them is unsatisfiable and the join was a no-op that read as a
  computation. Three repairs were measured before choosing (numbers in
  `openspec/changes/2026-08-15-scope-join-broken/`); none could produce
  `internal` without guessing, so the constant is removed rather than
  reproduced. The producer now writes `scope: internal` **only when the join
  actually fires** and writes nothing on a miss, because "not provided here" is
  undecidable, not false. Consequences you will see:
  - re-gathering drops the `scope` key from every consumed port on the default
    rule set — the field's absence is the honest reading, "not proven internal";
  - `boundaries` no longer prints an `N external` count per transport (it was
    always N-of-N); `N internal` still prints when there is one;
  - `--external` now means "everything not proven internal", which is what it
    was always understood to mean;
  - the `external` value is still accepted at the `add --json` door, so an
    adapter that genuinely knows a port is third-party can still say so.
  A repo whose rules put both sides in the same namespace — a same-origin
  `fetch("/orders")` matcher, say — gets a real `internal`, and that is now the
  gated case: the golden boundary fixture contains a module that provides
  `/orders` and another that consumes it, asserts `internal`, asserts that a
  MISS emits no key, and asserts that no port anywhere carries any other value.
  The old fixture pinned `scope` per port and passed while asserting the bug,
  because its expectations were recorded from the broken output — the same
  failure shape as the perf gate that recorded its own measurement.

- **`serve` gets a second viewer, and a switcher to reach it: Flow — the
  architecture, DERIVED.** The dashboard's only picture was the force-directed
  graph, which on a real store is a hairball. The new **Flow** viewer draws the
  same store as a readable scene — numbered cards, labelled curves, a hub, and
  the outer world — and every mark on it is computed from the graph, never
  authored. `GET /api/scene` (read-only: no token, no audit, and it never
  creates a store dir) returns the derivation from `internal/scene`:
  - a **card is a DIRECTORY** (the package boundary the author chose), ranked by
    cross-directory edge weight;
  - an **arrow is N real `imports`/`calls` edges** lifted to those directories
    and summed, drawn with its relation and its count — `AMBIGUOUS` edges are
    excluded, so an arrow is a fact;
  - a card's **column is its longest-path depth in the lifted dependency DAG**,
    with Sugiyama barycentre row ordering, so position carries the direction
    dependencies actually point. This is the explicit answer to the
    `2026-08-13-serve-world` view that was killed by its own criterion —
    "position carried no information, it was the sort order… a map with no
    routes is a list in a costume";
  - the **hub is the most depended-upon directory** (in-degree weighted by
    in-share), so the floor of the dependency stack falls out of the graph:
    `internal/store` here, `src/database` on a real service;
  - the **outer world is the boundary lane's ports**, grouped by transport into
    dashed plates placed under the subsystems that open them — port NAMES only,
    sensitive ones flagged, never a value;
  - the scene prints what it is hiding: top N of M directories, N of M lifted
    relations drawn, and which test trees were excluded.
  The **view switcher** is a registry (`dashboard-ui/src/viewers.ts`): a third
  viewer is one entry, and the shell never names one. Canvas 2D, system fonts,
  zero external requests, and `prefers-reduced-motion` stops every travelling
  dot (verified headless: identical frames 1.4 s apart).

- **The lookup index no longer dies on a gather that changed nothing.** Its
  fail-safe header is keyed on the graph's CONTENT hash instead of the file's
  size+mtime, so a rewrite that produced identical bytes keeps the index alive —
  and any gather now also repairs an index that is missing or stale, which
  previously only `add --force` did. Measured on the linux kernel: `card
  bio_split` stays at **6 ms** across an incremental gather where it used to
  fall back to **1,629 ms**, silently, forever after. `status` now reports the
  index as current / stale / absent, because a 270x fallback that says nothing
  is how this shipped (ADR 2026-08-15-index-dies-on-a-noop-gather).

- **Fixed: a boundary rule's `metadata` could invert CONSUMES/PROVIDES.** A
  rule's `metadata` (and `flag.set`) was applied to the emitted port node AFTER
  the engine filled the reserved fields, so `"metadata": {"direction":
  "provides"}` on a `"direction": "consumes"` rule loaded clean and shipped its
  port under **PROVIDES** — the headline split of the `boundaries` verb, and the
  scope join's input, reporting the opposite of the truth. Engine-owned port
  keys (`direction`, `transport`, `identifier`, `scope`, `resolved`, `raw`,
  `producer`) are now **rejected at rule load**, naming the key and the rule id,
  beside the other malformed shapes the loader already refuses. The open
  vocabulary is untouched: namespaced metadata (`otel.*`/`pack.*`/`org.*`) and
  the author-owned `sensitive` — which the three shipped env rules set through
  `flag.set` — still reach the node (ADR
  2026-08-15-authoring-loop-unenforced, D1).

- **Fixed: `--help` performed the verb.** `--help` is accepted by every verb
  (it is in the common-flag allowlist) and was then ignored by every handler, so
  `ctx-optimize install --help` **installed** — skills for four agents, hooks,
  and the global rule written into the user's home — and `uninstall --help`
  removed them again; `update`, `add`, `sync`, `up`, `init` and `wiki` all did
  their work too. Same class as the unknown flag that was silently dropped: a
  flag that reads as a QUESTION was answered with an ACTION, and `--help` is
  precisely the flag someone types when they are not sure they want the effect.
  `--help`/`--h`/`-h` are now handled centrally before dispatch, for every verb,
  and print that verb's own block sliced out of the same `help` text (so the two
  cannot drift) plus its accepted flags — writing nothing, anywhere (ADR
  2026-08-15-skills-on-by-default, D2).

- **The skill installs itself on FIRST RUN, and says exactly what it wrote.**
  `npm install -g @muthuishere/ctx-optimize` used to leave a CLI the user's
  agent never calls, because `install --skills` was a second command nobody
  runs — the graph got built, was correct, and was invisible. The first time any
  verb runs with no skill present, the binary installs the skill
  (`~/.claude/skills/ctx-optimize`, `~/.agents/skills/ctx-optimize`) and the
  prompt hooks, prints **one line naming every path it wrote** plus the undo
  (`ctx-optimize uninstall`), and records it, so the second run is silent.
  Deliberately NOT an npm postinstall (D0): that is the supply-chain shape teams
  block, `npm ci --ignore-scripts` skips it for exactly the users most likely to
  care, and it would cover only one channel — running the binary is the act of
  consent, and every channel shares it. It is **suppressed entirely** in CI (any
  of `CI`, `GITHUB_ACTIONS`, `GITLAB_CI`, … set), when stdout is not a terminal,
  or with `CTX_OPTIMIZE_NO_AUTO_INSTALL=1`. "Not a terminal" is the kernel's
  terminal ioctl, not the file mode: `/dev/null` IS a character device, so a
  mode test called it a terminal and `ctx-optimize add . >/dev/null 2>&1` in a
  cron job or a Dockerfile RUN line wrote 40 files into `$HOME` — measured, and
  now pinned by a `/dev/null` case beside the regular-file and pipe ones.
  `uninstall` removes the skill, the hooks and the global rule but deliberately
  KEEPS the first-run record `~/.config/ctx-optimize/auto-install.json`, and now
  says so: without it the next command would reinstall what you just removed.
  It runs **after** the `--help` check, so
  asking a question never installs anything; it **never touches a repo** (the
  committed `CLAUDE.md`/`AGENTS.md` pointer block stays with `init`); and it
  **never writes the global always-on rule** into `~/.claude/CLAUDE.md` /
  `~/.codex/AGENTS.md` — that larger claim on the user's machine stays with the
  explicit `install` verb, and first run only says the verb exists. The notice
  goes to stderr, so a first `query --json` still puts nothing but JSON on
  stdout (ADR 2026-08-15-skills-on-by-default, D1).

- **Fixed: an unmeasured boundary rule claimed the highest confidence.** A rule
  with no `verified` block loaded without complaint, and an omitted `tier`
  defaulted to **EXTRACTED** — the tier that asserts parsed certainty was what a
  rule got for providing no evidence at all, while every other confidence
  decision in this product fails toward doubt. An unmeasured rule now defaults
  to **AMBIGUOUS**; a rule that ships its measurement but omits the tier still
  defaults to EXTRACTED, and a declared tier always wins. All 16 shipped rules
  declare both, so nothing moved — proven by diffing every emitted port edge on
  this repo before and after (125 edges: 35 AMBIGUOUS + 90 INFERRED, identical),
  and pinned by a test that fails if a future shipped rule omits either (ADR
  2026-08-15-authoring-loop-unenforced, D1, option b).

## [0.14.0] — 2026-08-15

The release the boundary lane was for. A repo's **external surface** — what it
calls, what it exposes, which config values are credentials — is now a first
class answer, and the machinery underneath got roughly **twice as fast** while
becoming **byte-for-byte reproducible** for the first time.

### Added

- **`boundaries` — one command for "what does this system talk to?"** Not a node
  dump: a C4-style system-context summary. CONSUMES and PROVIDES are split
  (different questions, previously interleaved), grouped by transport with
  counts, credentials flagged by **NAME** (never a value), and every line
  citable at `file:line` with a `(+N sites)` roll-up.

  ```
  boundaries: 6 modules, 339 ports

  CONSUMES (what this system calls out to)
    config.env    84 · 84 external · 22 SENSITIVE
        CONFIG_ENCRYPTION_KEY  INFERRED  SECRET  src/storage/secrets.go:L45
    network.http  46 · 46 external
        api.openai.com         INFERRED  src/ai/providers/openai.go:L14 (+2 sites)
            modules: apps/api, apps/ui
  UNRESOLVED  10 ports carry a dynamic identifier — the SITE is certain,
              the value is not
  ```

  Monorepo federation is the payoff: a host reached from two modules folds into
  **one** entry carrying both, rather than being counted twice. `--json` passes
  `otel.*` metadata through under its **OpenTelemetry semantic-convention**
  names (`otel.server.address`, `otel.http.route`), so a static boundary joins a
  runtime trace on the same key — no invented vocabulary. Output is budgeted
  like `query` and **always states how many entries were withheld**; silent
  truncation reads as "that is everything". `boundaries verify` is unchanged as
  its subcommand.

- **The boundary lane itself** — `port` nodes with
  `direction`/`transport`/`identifier`/`scope`/`sensitive`, produced by
  declarative rules (data, never code) merged repo > machine > embedded by rule
  ID, every edge citing its rule and `file:line`. Ships env, process, HTTP-URL,
  web-storage and websocket rules for Go/JS/Python plus server-route rules for
  express, fastapi/flask, net-http/gin/echo/chi, Spring and ASP.NET.

- **`services`** — a 30-vendor registry for SDK-mediated egress, where the
  *dependency is the boundary*: `firebase`, `stripe`, `openai` and friends
  produce a port from a manifest declaration even when no host literal exists
  anywhere in the source. `services add <file|url>` installs one validated
  registry file (the only command that touches the network).

- **`drift`** — reports where `provides`, `consumes` and *declared* disagree:
  dead contracts, env read but never declared. Findings require
  EXTRACTED-by-EXTRACTED evidence; anything weaker is demoted to an observation
  and **listed, never accused**. `--strict` is the CI gate.

- **`search`** — a cross-OS literal sweep over the extractor's own file set
  (same gitignore, same skip-dirs, same size cap), so a vendored tree the
  extractor never reads can no longer pollute a ground-truth count. `grep` does
  not exist on Windows, and Windows is a release target: the binary carries its
  own sweep.

- **Import specifiers resolve.** Relative and tsconfig-alias imports now rewrite
  to the real file node, and Go module imports (including local-path `replace`
  directives) gain `resolves_to` edges. On the Kubernetes corpus, traversable
  imports went **1.8% → 60.5%** of 73,386 edges.

### Changed

- **Gathers are roughly 2× faster than 0.13.0.** Linux **124s → 55s**,
  Kubernetes **14.6s → 7.3s**, java-spring **6.1s → 2.9s**. Most of it was not
  where anyone assumed: `store.Replace` ran **once per producer**, each a full
  read-sort-write of the entire graph; and the store's own cost turned out to be
  **sorting, not parsing** (1,375ms of 2,624ms on Kubernetes) — we were
  re-sorting a file we had written sorted ourselves. A one-file re-gather went
  from 98% of a cold build to **86%**.

- **Boundary rules moved from regex to the AST**, riding the code extractor's
  existing walk. The lane's own cost went from 5.29s to noise on Kubernetes and
  **12.43s → 0.06s** on the TypeScript compiler — which had been spending 12.4
  seconds of regex to produce 42 ports. Accuracy improved with it: a dynamic
  site like `exec.Command(binVar)` is now **visible as AMBIGUOUS** instead of
  invisible, so a repo that spawns processes stops reporting that it spawns
  none. Rules for unparsed languages (e.g. Kotlin without its grammar pack) are
  **declared** as raw-scan rather than silently producing nothing.

- **Memory on monorepos: 12.4GB → 3.42GB** on a 7-module repo, and `GOMAXPROCS`
  is now a **working memory cap** (0.73GB at `GOMAXPROCS=2`). Worker pools keyed
  on `runtime.NumCPU()`, which ignores cgroup quotas — a container limited to 2
  CPUs on a 64-core host spawned 63 wasm instances and OOMed despite its quota.
  Pools now key on `GOMAXPROCS` (container-aware since Go 1.25) and draw from a
  **process-wide** budget, so the bill no longer multiplies by module count.
  Full throttle on a laptop is unchanged.

  **Where the cap stops working, measured:** it bounds wasm instances, not the
  graph. On a 7-module monorepo it is a 5.3× lever (0.69GB at `GOMAXPROCS=2`
  vs 3.69GB at 18) and on kubernetes 2.4× — but on the **full linux kernel**
  (2.85M nodes / 5.54M edges) it is 14.36GB vs 14.65GB, i.e. **no cap at all**,
  because at that size the resident cost IS the graph. Treat ~14GB as a floor
  for kernel-scale trees: a 16GB machine is marginal and an 8GB machine cannot
  gather it. Peak RSS also varies run to run at that scale (14.65 → 16.76GB on
  identical input).

- **Markdown is parsed with a real CommonMark AST** (goldmark) instead of
  per-line regexes. See *Fixed* for what that corrected.

- **`card` cites line numbers on ambiguous candidates**, and a declaration now
  outranks a mention: `card Flask` returned a README heading while the class sat
  in `src/flask/app.py`. It still **refuses to guess** — adding locations is not
  picking a winner.

- **`query` ranks an exact match first.** Naming a node did not find it: the
  match was not merely un-boosted but actively **penalised**, because a
  dotted-label downrank written for child declarations fires on every hostname.

### Fixed

- **Two identical gathers now produce byte-identical stores.** They did not
  before: 360 node locations drifted on linux/block and 223 on Newtonsoft,
  because same-name declarations collapse to one id and the sort was unstable.
  Fixing only the sort would have frozen a **wrong** answer — `card bfq_queue`
  on the kernel cited a struct *member* instead of the type — so the comparator
  now prefers the **widest span**: a declaration spans many lines, a reference
  spans one. Citations got *better*, not merely stable (linux: 60 wider, **0
  narrower**).

- **`query` was never deterministic.** Map-iteration order decided which token's
  IDF counted, so the same query on the same store returned different results
  across runs (20 runs → two distinct outputs). Now one.

- **618 phantom `section` nodes removed** — headings *inside code fences* were
  being extracted as real, citable graph nodes. 9.4% of one repo's sections were
  fabricated from shell examples, and a `query` could return one with a real
  `file:line` that lands the reader inside a code sample.

- **Concurrent gathers no longer corrupt each other's store** — writers shared a
  fixed temp filename, so two `add` runs could eat each other's swap.

- **Markdown links resolve against the walk, not the disk**, so a link into a
  tree no producer reads (`.github/`, `dist/`) no longer mints an edge to a node
  that can never exist.

- **Invalid UTF-8 could reach the store** — doc and signature truncation sliced
  at byte offsets, cutting multi-byte runes in half. Exposed, not caused, by the
  store rewrite: the redundant passes had been healing it via JSON round-trip.

- **A `wasm` rebuild no longer drifts.** `scripts/wasm/build.sh` cloned grammars
  from their *default branch* and then overwrote `grammars.lock` with whatever
  it got, so the lock recorded history instead of pinning it.

- **A repeated `--where` silently kept only the last value.** `--where
  transport=network.http --where sensitive=true` threw the transport condition
  away and returned **1 node where the correct answer is 0** — a *plausible*
  wrong answer, which is worse than an error, and that spaced form is what our
  own skill router documents. `where` is now repeatable and comma-joined, which
  is the AND the filter already parses.

- **A URL's userinfo was reported as its host.** `https://user:pw@host/x`
  produced a port identified as `user`. The password was never captured — but a
  fabricated hostname is a lie, and the confidence tiers exist to prevent
  exactly that.

- **Terminal control bytes reached stdout unescaped**, so a hostile source file
  could rewrite our own output: a label containing `\r` renders as whatever
  follows it. Control bytes are now escaped as visible Go literals — disclosed,
  not silently dropped.

### Behaviour changes to expect

The **store format is compatible in both directions** (verified: 0.13.0 reads
0.14.0 stores and vice versa), no verb or flag was removed, and every flag
documented in 0.13.0 is still accepted. One change can fail a script that
worked before:

- **An unknown flag is now an error (exit 2) instead of being ignored.** It was
  silently dropped repo-wide at exit 0, so `boundaries --sensitve` printed the
  full unfiltered list — the failure always errs toward showing MORE than was
  asked for, worst on the flag whose job is to narrow output to credentials. A
  script passing a flag that never existed now fails loudly, with a
  did-you-mean. That is the intended trade.

Re-gathering an existing repo will also move some numbers, all deliberately:

- **Node counts drop slightly** where markdown fixture/example headings were
  being counted as real sections.
- **Some citations move to wider, more correct ranges** — a symbol that pointed
  at a 2-line prototype may now point at its 72-line body.
- **New `port` nodes appear**, which is the boundary lane.
- **`scope` on consumed ports is always `external` in this release.** The
  internal/external join compares hostnames against route paths and can never
  match; it is documented in `openspec/changes/2026-08-15-scope-join-broken/`
  rather than quietly left to look like a computation. *(Fixed in Unreleased:
  the field is now written only when the join fires, and there is no `external`
  value.)*

### Added — testing

- **The golden net gained gates that can actually fail.** The gather perf gate
  could not: it recorded its own measurement *before* checking against it, and
  shared a switch with the scoreboard, so the tight comparison never ran and the
  baseline silently drifted **up** twice under commits captioned "ratchets
  down". It now has its own switch and refuses to raise a baseline without an
  explicit override.
- **Byte-identity determinism is asserted on both tiers**, hermetic and corpus.
- **A hermetic boundary fixture** pins 11 ports and 12 edges by class, and every
  assertion was **proven red** by deliberately breaking what it guards —
  including by narrowing a *rule*, which proves it catches producer regressions
  and not merely rendering ones.
- **A multi-pass session benchmark** (`benchmarks/session/`) that models what an
  agent actually pays: build once, query, edit, re-index, query again. It
  includes a **staleness probe** missing from every benchmark surveyed — after a
  rename, the old name must vanish *and* the new one appear, so a tool that
  "re-indexes instantly" by doing nothing scores as wrong rather than fastest.
- **A Loc-Bench harness** (`benchmarks/locbench/`) — an external yardstick we do
  not control. We enter only its **retrieval** tier, because answering its
  issues end-to-end requires reasoning this binary refuses to do.

## [0.13.0] — 2026-08-05

### Added

- **A lookup index for the graph — `card` on the Linux kernel went 1.8s → under
  20ms** (ADR `openspec/changes/2026-08-05-query-at-scale/`). Every verb used to
  materialize the whole graph to answer about one symbol: reading all 2.1GB of a
  kernel store costs 0.12s, `json.Unmarshal` of it costs 3.19s, so ~97% of a
  lookup was deserialization paid *before the question was known*.

  `<store>/graph/index/` now holds plain sorted text — `labels.idx`, `ids.idx`,
  `edges-by-source.idx`, `edges-by-target.idx`. A lookup binary-searches with
  8KB `ReadAt` windows and parses only the matching records. **0.43GB, 20% of
  the graph** (CodeGraph's index is 54% of their DB), built in ~6s, ~5% added to
  a kernel gather and ~5% on small corpora.

  **The index is an optimization that fails safe.** Its header records the
  source file's size and modtime; on any mismatch — absent, stale, truncated,
  partial — the caller falls back to the full scan. It can make an answer fast;
  it cannot make one wrong. It is machine-local (byte offsets into this
  machine's graph), excluded from the manifest and never transported.

  Wired into `card` only, and only for exact-id/exact-label resolution. Fuzzy
  and ambiguous names still cost a full scan **deliberately** — they rank
  against every node, and refusing to guess is the point. `change-plan`,
  `affected`, `path` are follow-ups, each needing its own equivalence proof.

  Gated by a differential test that resolves the same symbols through both paths
  and compares whole result sets: **2002/2002 identical on the kernel store.**
  It caught four real defects during development — JSON escapes in index keys
  (11,798 kernel labels, 0.414%), a case-sensitivity divergence between index
  and fallback, a self-edge double-count, and a partial index reporting itself
  current.

### Changed

- **Benchmarks re-run and corrected; several published numbers were wrong.**
  The 2026-07-24 harness was a scratch script that was never committed, so its
  numbers could not be reproduced from the repo. It now lives at
  `benchmarks/bench_multi.py` with `benchmarks/suite/` (pinned, shallow clones).

  Corrections, all of which had flattered us or a competitor:
  - CodeGraph's kernel query published as **536ms** → **880ms**. The harness
    passed CodeGraph only the first word while every other tool answered the
    full phrase.
  - CodeGraph's flask query published as **416ms** → **102ms** (it resolves its
    store from cwd; the harness invoked it from the wrong directory). The whole
    2026-07-24 head-to-head was retired rather than patched, since the same bug
    touched every CodeGraph cell.
  - Linux gather **164.17s** → **118.18s**; query **3.91s** → **3.70s** median.
  - CodeGraph and GitNexus kernel rows filled in: 289.86s, and **GitNexus did
    not finish in 45 minutes** (137 CPU-minutes, 36GB heap, no index) — recorded
    as a non-finish, never as a win.

- **Positioning rewritten to lead with the losses.** The "fastest code graph"
  claim is **retracted**: CodeGraph answers kernel queries in 0.79s to our
  3.70s, and ripgrep in 1.59s. What replaced it is measured — on five kernel
  questions our top hit was useful **4 of 5** against CodeGraph's and graphify's
  **0 of 5**; on a graded 12-question run (gorilla/mux, 3 runs, n=36/arm)
  ctx-optimize scored **67%** against grep's 35% and graphify's 40%, and **79%
  vs 29%** on "what calls this / what breaks if I change this".

  **grep wins "where is X" (47% vs 42%)** and that is now stated on the site.

- **Site restructured to one marketing page + docs + GitHub**, nav cut from nine
  items to two. Every token-savings claim removed site-wide (`docs/CRITIQUE.md`
  S16 measured it dead: Claude Code −0.2%, Codex +3.0%).

### Added — proof

- `proof/agent/RESULTS-QUALITY.md`, `grade.mjs`, `run-quality.sh`,
  `questions-graded-mux.json` — the graded answer-quality harness. Scoring is
  deterministic against hand-verified facts; the grader never sees the arm. It
  also fixed a confound: all arms previously shared one clone, so the shell arm
  could read `.ctxoptimize/` and `graphify-out/`.

  It surfaced two live ctx-optimize defects, both disclosed rather than hidden:
  ambiguous method names collapse the call graph (`affected "Run"` returns only
  the containing file), and `query` ranking loses locate questions to grep.

## [0.12.0] — 2026-08-05

### Added

- **`fresh` exit code 3 = PARTIAL — a store missing a producer no longer reports
  fresh** (#13). Lane containment RECORDED which lanes failed but nothing READ
  the record, so `fresh` exited **0** for a store whose code lane had failed —
  defeating the one job it exists for, gating an agent or hook before it trusts
  an answer. A head-matching partial store reported `fresh` outright.

  `partial` is a distinct state, not a reuse of `stale`, because the two need
  different responses: stale means "old but complete", partial means "a producer
  is missing from this graph". It outranks every other state in the aggregate, so
  a sibling's staleness cannot mask it. `status`, the verdict line and
  `fresh --json` all name **which** lanes failed — "incomplete" alone leaves the
  reader unable to judge whether their question is affected. A hook gating on
  `!= 0` keeps working unchanged.

  Two holes found while wiring it:
  - **`up` on a partial store took the adapter-skipping fast path.** If an
    adapter was what failed, skipping it made the re-gather "succeed" with the
    adapter's data still missing — *clearing* the marker. `up` now retries a
    partial store in full, adapters included.
  - **A gather that skips a lane cleared that lane's prior failure.**
    `sync --no-adapters` reported complete after never retrying the adapter that
    broke. Untried lane failures are now carried forward, marked
    `(not retried: adapters skipped)`.

- **`"wiki"` key in `.ctxoptimize/config.json`** (#9). Onboarding chromium wrote
  **434,597 wiki pages / 1.7 GB** into a single directory — and `wiki.Generate`'s
  stale-page cleanup re-reads that directory at the end of **every** later
  gather (8 seconds just to list it), so the cost is paid forever for pages
  nobody opens.

  ```json
  { "name": "my-repo", "wiki": false }
  ```

  `false` skips generation during `add`/`up`; **`ctx-optimize wiki` still builds
  a COMPLETE wiki on demand**, so "off" never means "unavailable" — it just moves
  off the hot path. `init` scaffolds the key explicitly (a knob nobody can see is
  a knob nobody uses), and **absent means enabled**, so no existing repo silently
  loses its wiki.

  A page cap was prototyped and **rejected**: any cap is a number nobody can
  justify — 2,000 no better than 200 or 20,000 — and it yields a wiki that is
  both incomplete *and* still large. Whether a per-file wiki is wanted is the
  repo's call, not ours.

- **Declared resolutions: `.ctxoptimize/resolutions.json`** (ADR
  `openspec/changes/2026-07-26-declared-resolutions/`). The store abstains on
  call sites it cannot justify, which is correct and leaves the same question to
  be re-derived by every agent forever. Now a repo can write the answer down and
  commit it. First cut is one key, deliberately the one that **cannot make the
  graph wrong**:

  ```json
  { "external_methods": ["Error", "String", "Close"] }
  ```

  Bare method names whose receivers are never types you own. The store holds
  only YOUR declarations, so it can never tell `err.Error()` from a call to your
  own `Error` — it abstains and shows a shortlist. Listing the name retires that
  shortlist.

  The safety claim is structural, not a promise: the declaration is consulted
  **only on the abstention path**, so it can never delete a resolved edge
  (`MyErr.Error()`, which names its own receiver, still resolves) and there is no
  code path from a declaration to an emitted edge at all. It applies only to
  receiver-qualified calls — an unqualified `Error()` is a plain function call
  and may well be yours.

  Malformed is a **hard error, never a warning**: bad JSON, unknown key,
  qualified name, parens, empty entry. A silently ignored declaration is the
  worst outcome because the author believes it is in force; the unknown-key
  error names the keys that ARE supported, so a `receiver_types` line fails
  loudly today instead of doing nothing. A declared name matching no call site
  is reported on every gather — a file nobody prunes decays into
  confident-looking claims about code that moved on.

  Measured on this repo, same commit, one declared line: AMBIGUOUS
  `unresolved-receiver` **239 → 141** (98 maybes retired), INFERRED unchanged at
  2,455, `name-collision` untouched. `init`/`up` scaffold an inert
  `resolutions.json.sample`.

  **Not shipped:** `receiver_types` / `scoped` — the keys that *resolve* rather
  than retire. The binary cannot type-check a type claim, so a wrong line there
  becomes a confidently wrong edge; that trade gets its own ADR.

- **`--include-ambiguous` — a door out of the abstention** (ADR
  `openspec/changes/2026-07-26-include-ambiguous/`). Abstaining made the
  traversal verbs answer with facts only, which means a method's blast radius
  is a **FLOOR** — and there was no command to ask for the rest. Now
  `card`, `explain`, `affected`, `path`, `hubs` and `change-plan` all take
  `--include-ambiguous`.

  Off by default; no existing answer moves. When on, **every widened result is
  marked**: `affected` prefixes the row with `?` plus a footer count (the marker
  rides on the row because rows get copied one at a time), `card` and `explain`
  put the shortlist under its own `MAYBE …(AMBIGUOUS — verify before acting)`
  heading, `path` labels the hop. Two properties are pinned by tests: the
  default filter is what you get for FREE (verbs call `forTraversal`, so it
  cannot be lost by forgetting), and the fact fields — `called_by`, `incoming`
  — stay facts-only whatever flags are passed, so a consumer that never heard of
  the flag reads exactly what it read before.

  `report` is deliberately excluded: its structure is facts-only by design and
  it already has a dedicated section for what could not be resolved.

  On this repo: `affected Batch.Validate --depth 1` → 10 nodes,
  `--include-ambiguous` → 32, of which 22 marked `?`.

- **`store delete` — remove ONE store, from the CLI, safely** (ADR
  `openspec/changes/2026-07-26-store-delete/`). There was no CLI way to delete a
  store: `uninstall` explicitly leaves them, so the practical answer was
  `rm -rf ~/ctxoptimize/<name>` — aimed by hand at a root holding **every**
  repo's store plus `audit.ndjson`, unconfirmed and unaudited.

  `ctx-optimize store delete` resolves the key from cwd exactly as `add`/`status`
  do (no positional argument, so it cannot be aimed at an arbitrary directory),
  is **dry-run by default** (prints what goes, what survives, and that
  `.ctxoptimize/` is untouched), performs on `--yes`, and is audited.

  It **asks** `[y/N]` at a terminal after printing the blast radius. Off a
  terminal (pipe, CI, `< /dev/null`) nothing is asked and nothing is deleted —
  a missing answer must never read as consent, so `--yes` is the only
  non-interactive path.

  **Fixed a live bug while building it:** a store dir is not a leaf — a
  multi-module repo nests its module stores INSIDE the root store
  (`~/ctxoptimize/reqsume/` contains `reqsume/e2e/`). The dashboard's
  `os.RemoveAll` therefore **destroyed stores it never reported**. Deletion now
  goes through one guarded primitive that reports exactly what it touched.

  **It is always the whole repo**, whichever directory you run it from: the root
  store plus every module store, at any depth. Measured on chromium, the first
  version reported `deleted store "chromium"` and left **33 chromium module
  stores** on disk — a lie by omission. There is no per-module delete: module
  stores are the same repo's derived data and re-gathering takes seconds, so the
  flag was surface with no use case. What stays impossible is reaching a store
  the caller never named; a sibling repo is never in scope.

  Two bugs closed on the way there. The per-module path resolved its key with
  `ModuleKey`, producing `svcB` where the store actually lives at `dtest/svcB`,
  so `store delete` inside a module always missed — gone with the module path
  itself. And the nested-store scan stopped at the first store it found, so a
  repo declaring both `svcB` and `svcB/inner` reported **2 stores where there
  were 3**: the delete was right, but a confirmation prompt that under-states
  its blast radius is the one direction that must never happen.

  Also closed: `SanitizeKeyPath` drops a `..` segment, so the key `repo/..` was
  rewritten to `repo` — no traversal escape, but a delete of a store the caller
  never named. A destructive verb now requires the key to survive cleaning
  unchanged. Found by a test, not by reading.

  **Not shipped:** the delete-and-rebuild "resync". Whether a rebuild is a
  convenience or a correctness fix depends on whether a retired *adapter* leaves
  nodes in the store forever, which is unmeasured. That check comes first.

### Changed

- **BREAKING: the wiki is off by default — `add` no longer builds one.** On
  linux v6.9 (84,300 files) the wiki was **1,317.8s of a 1,475.4s cold gather —
  89.3%** — for a byte-identical graph, and no verb reads it: every query
  answers from `graph/`. Cold gather drops **1,475s → 132s** (re-measured after
  the change: 2,849,719 nodes, matching the pre-change count to the unit), which
  turns the graphify head-to-head (531.97s on the same tree) from a 2.8× loss
  into a **4.0× win**.

  Issue #9 made the wiki configurable and left the default alone. That was half
  a fix: linux and chromium have no `.ctxoptimize/config.json` at all, so a
  config-only lever never reached the repos paying the most. The cost is
  non-linear, which is why it went unnoticed — on every published benchmark
  corpus (≤754 files) the wiki is free.

  **"Off" never means "unavailable."** `ctx-optimize wiki` still builds a
  complete wiki on demand, and the new **`--wiki`** flag forces one for a single
  gather (it beats a committed `"wiki": false`). `"wiki": true` in
  `.ctxoptimize/config.json` is unchanged and still opts a repo in — repos
  scaffolded by `init`/`up` since #9 carry that key explicitly, so **they see no
  change at all**. `init` now scaffolds `"wiki": false`, reversing the
  2026-07-26 request to scaffold it on, which predates the measurement.

  What loses its auto-wiki: repos whose config predates the key, and repos with
  no `.ctxoptimize/` at all. For them the wiki stops refreshing and goes
  **stale** — which is strictly worse than no wiki, because it reads as current
  and cites lines that have moved. So staleness is now stated, not discovered:

  - **`status` says so** when a wiki on disk is older than the graph, and names
    both remedies. Silent otherwise — including for the empty `wiki/` directory
    that `store.New` pre-creates in every store.
  - **`ctx-optimize wiki --delete`** removes it. The graph is untouched and the
    verb rebuilds it. This exists so nobody reaches for `store delete`, which
    drops the whole graph (2.85M nodes on linux) plus a re-gather to reclaim an
    artifact they were not using. A stale wiki is not free either: the manifest
    walk does not skip `wiki/`, so every gather re-hashes it — ≈1.1s at linux's
    60k pages / 250MB.

  ADR `openspec/changes/2026-07-27-wiki-off-by-default/`; measurements in its
  `spikes.md`. Judged floors unmoved (linux-block 16.5, newtonsoft 13.0), as
  they must be — the wiki was never on the query path.

- **`scan` now honours `.gitignore`, and stopped hard-coding `out`** (#10). The
  code producer already respected `.gitignore` with git's own semantics; `scan`
  did not — so the two disagreed about what is even in the repo. Chromium's
  **`out/Default`** was proposed as a module while extraction correctly skipped it
  as gitignored build output (`chromium/.gitignore:252: /out*/`).

  `out` was briefly added to the built-in prune list, which patched the symptom
  with a name generic enough to break any repo that legitimately keeps source in
  `out/`. Removed. `.gitignore` handles it, correctly, for every repo rather than
  just Google-shaped ones — chromium still resolves to **21 modules**, now by
  principle instead of by coincidence.

  Precedence is now explicit, and the repo decides at every level: `.gitignore` →
  `scan.exclude`/`scan.markers` → **`scan.include`, which beats every automatic
  exclusion including `.gitignore`** (the escape hatch that makes honouring it
  safe) → the hand-editable `modules` list in `config.json` → and only then a
  short built-in list for trees that are **vendored yet checked in**, where
  `.gitignore` cannot help (`vendor`, `node_modules`, `third_party`, …).

  Also finished: a **marker file** must be tracked too, not just its directory. A
  repo that generates and gitignores its `package.json` / `Cargo.toml` is not
  declaring a project there — calling that directory a module was the same
  disagreement, one level down.

  Vendored code is still **indexed** — that is deliberate, so you can query into
  a dependency. What the prune decides is only whether a subtree gets its own
  store and its own line in the module list.

- **A `.txt` is plain text: `#` is a comment, not a heading** (#14, ADR
  `openspec/changes/2026-07-26-hash-is-a-comment-not-a-heading/`). The doc
  producer claimed both `.md` and `.txt`, so a shell-comment licence header —
  every line starting with `#` — became a wall of `section` nodes whose labels
  were mid-sentence prose.

  Measured across **30,289 real `.txt` files in 22 repositories**: 6,902 section
  nodes, **95.1% of them comment lines or prose fragments**. Linux's 1,695 `.txt`
  files yielded **zero** genuine headings. And they were not harmless — they
  ranked **first**, taking **26–30% of top-10 query slots** wherever they existed;
  one repo's 35 `.txt` files produced **16.1% of its entire store**.

  A `.txt` now yields exactly one node: the file, as a `document`. `.md` is
  unchanged. `internal/navigator` — a **second** code path applying the same
  `#`-is-a-heading rule to `README.txt` — was fixed with it, so the two
  subsystems cannot disagree about the same file.

  A threshold rule ("is `#` a comment character in *this* file?" — ≥4 consecutive
  `#` lines or >20% density) was designed, measured against all 30,289 files, and
  **rejected**: it needed two invented numbers, and a number nobody can justify is
  exactly what this project refuses elsewhere. 95% junk means the extraction is
  not worth having, not that it needs tuning.

  **Cost, stated rather than hidden:** a `.txt` that genuinely is markdown
  (`llms.txt`, LLM prompts kept as `.txt`, a manuscript) becomes reachable by
  filename instead of by content. Rename it `.md`, or grep it. A smaller,
  predictable loss beats a heuristic that misfires in ways nobody can enumerate.

  The per-file `document` node is kept **unconditionally**:
  `internal/extract/manifests` anchors `declares` edges on the file path and emits
  no node of its own, so it is the only node backing every python dependency edge
  — and `PartitionValidate` does not quarantine absent endpoints, so dropping it
  would dangle silently.

  Golden diff: `pydeps.txt` loses 4 section nodes + 4 edges (60→56 nodes), all
  pip-compile comment lines. `crlf_test.go`'s assertion that
  `# LICENCE / TRWYDDED` is "a real CRLF heading" is **inverted**, with the
  reversal explained in the test; the CR-stripping and empty-heading cases move to
  a `.md` fixture. Corpus counts and judged tiers unmoved (16.5 / 13.0).

- **The core promise is now written down**: *we do not invent structure that isn't
  there — if it cannot be parsed honestly, it is not indexed, and you are told to
  grep.* Every abstention in the tool is that one rule wearing different clothes:
  ambiguous callees, unresolved receivers, fuzzy ties, `[redacted]` values,
  partial gathers, and now `#` in a `.txt`. Stated in `docs/cli.md` with its
  measurement, and on the agent surface in `SKILL.md` — where routing a
  `.txt`-content question to grep is described as **the correct behaviour, not a
  fallback to apologise for**. Pinned by `TestCorePromiseIsOnTheAgentSurface`,
  including the requirement that the doc carry the measurement: an unmeasured
  promise is a slogan.

### Fixed

- **A single long task no longer looks hung** (#12). Progress ticks fired only on
  task COMPLETION, so on chromium the output went `[47/48]` and then silent for
  minutes while the 3.6M-node residual gathered. Two additions, both stderr-only
  (so `--json` and piped output are untouched) and both plain lines (so CI logs
  stay readable):

  - a line when a task **starts** (`→ third_party/androidx`) — you can see what is
    running instead of inferring it from what has not appeared yet;
  - a **heartbeat** naming the in-flight tasks and how long each has been going
    (`… still running (47/48 done): . (2m14s)`), so silence never means "no idea
    whether this is alive".

  The heartbeat stays silent until a task outlives its interval, so a normal repo
  prints exactly what it printed before — pinned by a test in both directions.

- **A failed npm publish no longer burns the tag** (#15). `run:` executes under
  `bash -e`, so the first platform package that failed aborted the loop: four
  good packages never attempted, wrapper step skipped. A re-run then hit
  `already_exists` on whatever *had* published and aborted again — which is how
  v0.10.2 was lost (a Sigstore 409 killed the run, the re-run failed on
  `already_exists`, v0.10.3 shipped instead).

  Now every platform is attempted, failures are collected and reported together,
  and a version that is already on the registry counts as success — so a re-run
  completes instead of aborting. That is what makes a tag retryable.

- **A big `add` was 4× slower than it needed to be: the dust-merge loop in
  community detection was O(n² log n)** (ADR
  `openspec/changes/2026-07-26-quadratic-dust-merge/`). Reported as "the progress
  bar sometimes takes too long"; the display was the symptom.

  The dust-merge phase needs one thing per iteration — the smallest non-isolated
  community — and it got it by **rebuilding and re-sorting the entire community
  list every iteration**. On a 12,000-file repo that is ~12,000 iterations of a
  12,000-entry sort (~1.7B comparisons): **12.8 seconds, 90% of the wiki's total
  time, to return ZERO communities**, since every component was disconnected dust
  that gets dropped. Replaced with a min-heap over `(size, id)` with lazy
  invalidation — same candidate, same tie-breaking, so clustering output is
  byte-identical (verified: 10 subsystems, same members, same order).

  Also: wiki file pages now render and write across `NumCPU` workers, worth 15%
  of a large gather. Output verified page-by-page — 0 of 12,021 pages differ.

  | | before | after |
  |---|---:|---:|
  | `add` on a 12k-file repo | 16.46s | **3.89s** (4.2×) |
  | `Communities` on 12k dust components | ~12.8s | **16ms** |

  The corpus tier is unchanged (linux 0.4s, Newtonsoft 1.0s) — this fixes graphs
  in the bad shape and does nothing for graphs that never were. `TestCommunities50kUnderASecond`
  passed at 29ms throughout: its graph is connected, so the dust loop barely ran.
  `TestCommunitiesDustMergeIsNotQuadratic` adds the missing shape.

  **Not fixed:** progress is still reported only on task completion, so a single
  long task still prints nothing while it runs.

- **One break no longer stops the whole** (ADR
  `openspec/changes/2026-07-26-failure-containment/`). Asked of the chromium run;
  the answer was that failure was contained at one level, not at two, and at a
  fourth level nothing was ever cleaned up at all.

  - **A producer lane no longer aborts the others.** `gatherInto` had seven early
    returns, and the worst shape was the adapter lane: it returned *after*
    code/docs/manifests were extracted but *before* the commit loop, so one
    broken adapter script **discarded a whole successful gather**. Every lane now
    runs, everything that worked is committed, and the failures are reported
    together and returned as one error. Same containment at commit time — one
    producer tripping the shrink guard no longer stops the rest from landing.
  - **A partial gather is recorded as partial.** Containment alone would be a
    downgrade, so `freshness.Source` gained `partial` (which lanes failed) and a
    partial gather **clears the tree signature**, so the next run cannot
    short-circuit as "unchanged" and freeze the gap in place.
  - **The navigator survives a failed module.** `if len(failed) > 0 { return }`
    fired before `writeNavigator`, so one broken module out of 48 denied
    root-level federation over the 47 that worked. The navigator is built from
    the full task plan, not from the successes, so writing it was always safe —
    the return was just in the wrong place.
  - **A retired producer's nodes are no longer immortal.** `Replace` is
    producer-scoped, so a producer that stops running is never replaced.
    Measured: an adapter emitting `custom://ghost`, then deleted, kept its node
    through `--force` and every later gather. Now reported on every gather, and
    pruned on a run with no skips and no failures. Reported rather than
    auto-pruned because absence means either "retired" or "did not run this time"
    (`--no-adapters`, unchanged HEAD, a failed lane), and deleting a lane's data
    because it did not run would be far worse than a stale node.

### Added

- **`add --rebuild`** — drop the store(s) this add will write, then gather into
  nothing: the guaranteed resync, for when you would rather not reason about
  producer scoping. Uses the same task plan as the gather, so it cannot drop a
  key the gather won't rewrite; nested module stores are kept (each is rebuilt by
  its own task); audited as `store.rebuild`.

### Fixed

- **Onboarding chromium: three defects, found by running it** (ADR
  `openspec/changes/2026-07-26-chromium-onboarding-defects/`). A full chromium
  checkout gathered without falling over (366,277 nodes in the root residual),
  and the output carried three real problems.

  - **`scan` reported 241 "modules"; 217 (90%) were vendored.** All under
    `third_party/`, plus `out/Default` — GN build output — and nested cases like
    `net/third_party/quiche/src/depstool`. `pruneDirs` already refused
    `vendor`/`dist`/`build`/`target` on exactly this reasoning and just did not
    know the names Google-style repos use. **241 → 21 modules on chromium.**
    Scan-only: the code producer still walks those trees, so nothing stops being
    indexed — a vendored subtree simply no longer gets its own store.
  - **CRLF files leaked a carriage return into every extracted value**, and a
    bare `# ` line in one became a heading titled `"\r"` — an empty slug and an
    empty label, which the schema correctly refused
    (`quarantined 18 invalid item(s) … label is required`, from
    `third_party/hunspell_dictionaries/README_*.txt`, shell-comment licence
    headers). Lines are now split with the CR stripped, and a heading with no
    text is skipped rather than emitted. Verified on the real file: 0 empty
    labels, no quarantine.
  - **Dangling symlinks were reported per-file at the same volume as real parse
    failures** (`third_party/nearby` vendors broken links). Now counted and
    summarized once — reporting each one trains the reader to ignore the channel
    that carries real skips.

  Investigated and **not** a defect: progress appearing to stop at `[47/48]`.
  Every task ticks from a `defer`; `[48/48]` is the root residual, the slowest
  task, which finishes after those messages. Recorded so nobody re-investigates.

  Recorded and deliberately **not** fixed: `.txt` files are parsed as markdown,
  so a `#`-prefixed prose line in a licence file becomes a `section` node. Valid
  but useless. Fixing it means dropping `.txt` or guessing "this isn't
  markdown" — own ADR.

- **A unique method name is no longer treated as evidence about the receiver**
  (ADR `openspec/changes/2026-07-25-method-call-resolution/`, the 0.11.0 known
  issue, now closed). `calleeName` returned the last name node and threw the
  receiver away, so `err.Error()` and `Error()` were indistinguishable — and
  when exactly one declaration in the repo bore the label `Error`, every
  `err.Error()` resolved to it **confidently**. Not ambiguity: one candidate, so
  the AMBIGUOUS shortlist never fired, and these edges DID flow into `affected`,
  `change-plan`, `hubs` and clustering.

  The receiver is now captured and a **method** candidate is attributed only on
  an actual tie: the receiver names the type (`Batch.Validate()`), the call is
  `self`/`this`/unqualified from inside the owner, or the owner type is written
  in the SAME declaration as the call (`e := &Engine{}; e.Charge()` — this is
  the tie that keeps "which tests cover X" answerable). Anything else is
  **abstained on**, not dropped: it becomes an AMBIGUOUS shortlist, filtered out
  of every traversal, reachable with `edges --confidence AMBIGUOUS`.

  Measured on this repo: **225 attributions reclassified from INFERRED to
  AMBIGUOUS, none lost** (2,626 → 2,401 INFERRED). `AmbiguousError.Error` went
  from 89 confident callers to 89 declared abstentions. **Judged tiers
  unchanged — linux-block 16.5/20, newtonsoft 13.0/20, byte-identical before
  and after** (re-run against stashed changes to be sure); hermetic + corpus
  golden green; gather time unmoved.

- **The card no longer explains an abstention with the wrong reason.** There are
  now two, they are settled by different greps, and the reason is stamped on the
  edge (`metadata.ambiguous_reason`: `name-collision` | `unresolved-receiver`).
  Saying "the name is defined more than once" about a name defined exactly once
  would be a false explanation, which is worse than none. `card` prints the
  matching line and grep; SKILL.md and `references/activation-routing.xml` carry
  the split plus the consequence an agent must not miss — **a blast radius for a
  method is a FLOOR, not the full set** — pinned by the doc-drift guard.

## [0.11.0] — 2026-07-25

### Added

- **`report` — one artifact for "explain this repo"** (ADR
  `openspec/changes/2026-07-25-report-verb/`). Store facts, subsystems, the seams
  BETWEEN subsystems, and a section no comparable tool prints: **what the graph
  could NOT resolve**, per symbol, with the grep that settles it. Structure is
  computed from facts only — AMBIGUOUS edges influence the gaps section and
  nothing else. Deterministic, including under reversed edge input order.
  Deliberately NOT graphify's "surprising connections": their scoring weights
  confidence `{AMBIGUOUS: 3, INFERRED: 2, EXTRACTED: 1}`, so the least reliable
  edge ranks as the most interesting and the headline finding is the one least
  likely to be true.
  Four rounds of measured de-noising, each from real output: import stubs
  excluded (every bridge was `X imports module://strings`), `contains` excluded
  (nesting is not dependency), an **allowlist** of dependency relations so a
  relation added later cannot silently pollute it, and one row per **subsystem
  pair** so a single over-attracting node cannot fill the table. Hubs needed it
  too — the first report ranked `strings` (142), `os` (111) and `fmt` (83) as this
  repo's top hubs; filtered inside `Report` so the standalone `hubs` verb keeps
  its shipped behaviour.

- **Ambiguous callees are shortlisted instead of silently dropped** (ADR
  `openspec/changes/2026-07-25-abstain-out-loud/`). A call site whose callee name
  is defined more than once used to be DISCARDED SILENTLY: nothing wrong entered
  the graph, but the graph looked COMPLETE, and an agent reading `called by` had
  no way to learn other call sites existed. Saying nothing is not saying no.
  Now the candidates are emitted as `AMBIGUOUS` — a **shortlist to grep**, never a
  claim — and **every traversal verb filters them out by default**
  (`analyze.WithoutAmbiguous`, applied INSIDE `Affected`/`Hubs`/`ShortestPath`/
  `Explain`/`Card`/`Communities`, not at call sites, so a verb added later cannot
  forget it). `card` reports the count it could not attribute plus the two commands
  that settle it; `called_by` itself stays exact. Reachable on purpose via
  `edges --relation calls --confidence AMBIGUOUS --to <id>`.
  Three outcomes are now distinguished where `pick` conflated two: >1 candidate
  shortlists; **0 candidates (stdlib/deps) still emits nothing**, because external
  is not ambiguity and must never inflate it; above the cap (4) nothing is
  shortlisted at all, since a name with 40 definitions is better served by grep
  than by 40 maybes.
  Measured across caps 0→100: INFERRED (2,561) and EXTRACTED (2,956) **identical at
  every value** — purely additive, no node created, no confident edge downgraded.

### Fixed

- **Community detection was clustering on maybes.** `Communities()` consumed every
  edge given to it — harmless until the shortlisting above landed, at which point
  the wiki's architecture summary started being decided by guesses. Measured on
  this repo (8,495 edges, 1,092 AMBIGUOUS): communities whose hub list repeats a
  single label went **7 → 0** (the `Run, Run, Run` artifact — a "subsystem" that is
  really one over-used name) and the top six subsystems were reshuffled outright.
  Exactly the god-node-by-name-collision failure `docs/VISION.md:284` measured,
  arriving through clustering rather than through `hubs`. Caught before release.
- **The 2026-07-14 community-detection ADR is flipped to IMPLEMENTED** — the wiki
  Subsystems section and the navigator `about` line had shipped as specified; a
  broken grep had led me to report it as unwired.

### Changed

- **`docs/VISION.md` refined on ambiguous edges.** "Emit … AMBIGUOUS and let the
  agent weigh them (graphify-parity behaviour)" was too loose: nothing stopped a
  maybe entering a blast radius, and an agent cannot weigh what it cannot see is a
  guess. AMBIGUOUS is now defined as a shortlist to grep, filtered from every
  traversal verb by default.
- **A doc-drift guard** (`internal/skills/docdrift_test.go`) pins the behaviour
  claims that would mislead an agent if they went stale — the ambiguous contract
  across code + docs + both agent surfaces, and the 0.9.2 redaction guidance. This
  repo states behaviour across 13 hand-maintained surfaces plus 6 site pages and
  40 ADRs, and had already shipped two stale claims in one day. It earned its keep
  immediately by catching a `code.go` comment that the same change had falsified.

### Known issue (not fixed)

- **Bare-name method resolution is imprecise** (ADR
  `openspec/changes/2026-07-25-method-call-resolution/`). `calleeName` returns the
  last name node and discards the receiver, so `err.Error()` and `Error()` are
  indistinguishable — and when exactly one declaration in the repo has the bare
  label `Error`, every `err.Error()` resolves to it **confidently**. This is not
  ambiguity: there is one candidate, so the AMBIGUOUS shortlist never fires. A
  unique name is being treated as evidence that a method call targets it, when the
  receiver's type is what decides. Root cause is a blind spot — the graph holds
  only OUR declarations, so a bare-name method match silently assumes the receiver
  is ours, which for `Error`/`String`/`Close` is usually false.
  Measured here: **331 of 2,596 INFERRED call edges (12%) target a method** and are
  only reachable by bare-name match, 215 of them cross-package. That is the suspect
  population, not the error count — `Batch.Validate` (31) is mostly right,
  `AmbiguousError.Error` (85) is almost all wrong. These are INFERRED, so unlike
  AMBIGUOUS edges they DO flow into `affected`, `change-plan`, `hubs` and
  clustering. Surfaced by the new `report` verb. Not fixed in 0.11.0: the
  candidate fix trades recall for precision and that had to be measured on the
  judged tiers first. **Fixed in [Unreleased]** — the measurement came back
  score-neutral.

## [0.10.4] — 2026-07-25

### Fixed

- **Question grammar no longer scores as signal** (ADR
  `openspec/changes/2026-07-25-doc-demote-ranking/`, follow-up section). After the
  doc demote, 3 of 10 code-intent questions were still wrong at rank 1. Diagnosing
  each instead of tuning further found only ONE was a ranker defect: "prune stale
  nodes on add" answered `install.go::OnPath` — it won on the word **"on"**,
  because IDF is computed over identifier tokens where `on` has df=49 of 3,963 →
  **idf 4.37, higher than `name` at 4.41**. English question grammar was acting as
  a rare, high-signal discriminator. (The other two misses were defensible answers
  and arguable expectations, so they are left as-is rather than reclassified.)
  A small stopword set is now dropped from the QUERY, never from node tokens, and
  kept narrow on purpose: `get`, `set`, `new`, `run`, `add`, `list`, `call`,
  `name`, `path`, `file` are explicitly NOT stopwords — they are real identifier
  prefixes and dropping them would break `query "get user"`
  (`TestStopwordsKeepIdentifierWords`). An all-stopword question still searches
  literally instead of returning nothing.
  **Measured on the independent corpus: newtonsoft judged 12.5 → 13.0**, floor
  ratcheted; N16 "Where do JSON converters get chosen FOR A type?" went 0.5 → 1.0.
  linux-block held at 16.5. Own-repo recall@1 did NOT move (7/10): the residual
  miss now returns `anyStale` (topically relevant) instead of `OnPath`
  (grammatically lucky) — the answer improved, the score did not, and both are
  reported.
  Remaining ceiling is **recall, not ranking**: `store.Replace` cannot win "prune
  stale nodes" by any reranking, because only `Label + Source` are tokenized and
  "prune" lives in its doc comment. Indexing doc/signature text is the next lever
  and was not attempted.

## [0.10.3] — 2026-07-25

Same contents as the v0.10.2 tag, republished. `npm publish` failed on v0.10.2
with a Sigstore `TLOG_CREATE_ENTRY_ERROR` (409, "an equivalent entry already
exists in the transparency log"), so **no npm package was ever published at
0.10.2** — the loop runs under `bash -e` and aborted on the first platform, which
at least kept npm consistent at 0.10.1. Re-running was not the fix: goreleaser
had already succeeded, so it hit `422 already_exists` re-uploading its own
assets, and the tlog conflict is keyed to the artifact+version, so an identical
tarball can keep colliding. A new version gets a new tarball and a fresh entry.
The v0.10.2 GitHub Release and its binaries are valid and stay published.

### Fixed

- **Prose no longer outranks code when the question is about code** (ADR
  `openspec/changes/2026-07-25-doc-demote-ranking/`). Dogfooded on this repo's
  own store with 10 real "where is X implemented" questions: the right symbol was
  the top hit **5/10**, and a `.md` node held #1 **4/10** — "prune stale nodes on
  add" and "budget query hits ranking" both answered `README.md`, and "match
  declaration by head symbol" returned the ADR three times while never returning
  `headDecl`. Cause measured, not guessed: doc nodes are **40% of the graph**
  (1,315 `section` + 278 `document` of 3,963) because `openspec/` is large, and
  prose repeats a question's words far more often than code does, so IDF-weighted
  overlap prefers the essay to the implementation. Any repo with real design docs
  has this shape.
  `intentAdjust` now scales `section`/`document` by 0.5 unless the question is
  about prose — the same mechanism that already demotes `module://` (0.25×) and
  test sources (0.5×), with the same escape hatch: `docIntent` (doc/docs/readme/
  changelog/adr/spec/proposal/design/guide/wiki/rationale/decision/openspec)
  turns it off entirely. A demote, not a filter: a doc still wins when it is
  genuinely the best answer, and `verify`/`explain`/wiki are untouched.
  After: recall@1 **5/10 → 7/10**, prose holding #1 **4/10 → 0/10**, recall@3
  8/10 → 9/10. 0.5 is the mildest value reaching every maximum — swept
  1.0/0.75/0.6/0.5/0.35/0.25 and kept runnable as
  `TestDocDemoteChosenByMeasurement`. Judged scoreboards unchanged (linux-block
  16.5/20, newtonsoft 12.5/20) and every golden snapshot passes, `queryTop`
  rankings included. Honest limits: recall@**3** barely moves — the failure was
  almost entirely at rank 1 — 3 of 10 still miss there, and the question set is
  10 questions on one repo written by the same person as the fix.

- **The skill was silent on redaction and stale on the pack format.** Audited the
  bundled skill against the whole CLI surface; every verb was covered, but since
  0.9.2 a credential-shaped line comes back `[redacted]` from `card` and
  `query --include-content` and the skill never said so — an agent hitting that
  would reasonably "fix" it by opening the file with Read, re-creating the exact
  leak the redaction closed. Now stated on the hydration row and on both the
  `query` and `card` notes, including that it applies WITHOUT the flag and that
  routing around it with a file read is not allowed. Separately,
  `references/extending.md` claimed `packConfig` "has only `name/exts/decls/
  names/calls/imports`, `langs.go:224-231`" — both halves went stale in 0.10.0
  (`decl_rules` exists; the struct moved to `langs.go:256`). Corrected, and the
  homoiconic case is now documented where a pack author hits it: the
  `list_lit → function` trap, the rule shape, `name_unwrap`, why `skip_inside` is
  structural, and that everything misses rather than guesses.

## [0.10.1] — 2026-07-25

### Added

- **`cljgo` is addable by name** — `ctx-optimize languages add cljgo`. cljgo is a
  Clojure dialect that ships `defroute`/`defroutes` and
  `defcommand`/`defcommands` as part of the LANGUAGE, not as a framework a
  project opts into, so it earns a registry entry rather than living in each
  project's pack. The entry carries clojure.core's 14 definers plus those 4, and
  is verified to cover core with identical kinds — a dialect must never
  reclassify `defn`.
  It claims **only `.cljgo`/`.cljg`**. `tree-sitter-cljgo`'s own pack also
  declares `.clj`/`.cljc`, which is right for a project written in cljgo and
  wrong for a shared registry: pack extensions beat the embedded set and the
  winner between two packs is order-dependent, so claiming `.clj` here would
  silently take every plain Clojure file from the `clojure` entry. Pinned by
  `TestDialectDoesNotClaimParentExts`.
  Measured: `languages add cljgo` into an empty grammars dir yields a loadable
  pack (2 rules, 20 heads) that gathers a cljgo tree carrying NO repo-local pack
  into 20 function, 22 variable and 7 module nodes — 0 named after a defining
  macro, 0 call sites.

### Fixed

- **Registry `DeclRules` seeds are now checked for validity.** They are
  hand-written JSON string constants spliced into a generated draft, so a stray
  comma shipped a grammar that builds and then cannot load — precisely the
  "pack ready / rejected one command later" failure G4 exists to prevent.
  `TestKnownDeclRulesAreValidJSON` parses every seed in the table.

## [0.10.0] — 2026-07-25

### Added

- **`decl_rules` — declarations matched by head symbol** (ADR
  `openspec/changes/2026-07-25-homoiconic-decl-rules/`). The pack format mapped
  *node type → kind*, which assumes a declaration HAS a node type of its own.
  Every Lisp breaks that: `(defn fetch-user [] …)` is an ordinary `list_lit`
  whose head symbol carries the meaning and whose second element is the name. A
  Clojure pack was therefore impossible by construction — mapping
  `list_lit → function` emitted nodes all named `defn` while the real names never
  appeared, and an empty-`decls` pack was hard-rejected at load. `decl_rules`
  matches ON the head (`head_type` + `head_match`) and reads the name from the
  next element (`name_type`, `name_unwrap` for `(in-ns 'app.core)`), with
  `skip_inside` structurally excluding forms inside a quote or syntax-quote —
  code a macro is CONSTRUCTING, not defining. A pack may use `decls`,
  `decl_rules`, or both. Zero cost to every existing language: the branch is
  guarded on `len(lang.DeclRules) > 0`, which is empty for all twelve embedded
  grammars.
  Literal-only, so every failure lands on the under-claim side: `s/def` aliases,
  a project's own `defsomething`, and metadata in the name slot all MISS rather
  than guess. Measured on a 658-file Clojure corpus: 1,372 definer-headed forms,
  1,362 resolved to a literal name, 5 excluded as syntax-quoted, **0 wrong facts**.
  `clojure` joins `KnownGrammars` (stock `clojure.core` definers only, over
  `.clj/.cljc/.cljs/.cljr/.edn/.bb`) so `languages add clojure` yields a
  *loadable* pack; the wasm is built on demand, not committed. Dialect and
  framework definers (Compojure, re-frame, cljgo) belong to the project and load
  from its repo-local `.ctxoptimize/grammars/`, which `LoadPacks` reads first.
  Only Clojure has been measured — Fennel, Janet, Elisp and Racket are the same
  shape and are deliberately NOT advertised until a corpus has been run.

### Fixed

- **`grammar build` no longer reports success for a pack that cannot load** (G4).
  It printed *"pack ready … next `ctx-optimize add` picks it up"* for an
  empty-`decls` pack that `add` rejects one command later. It now fails at build
  time and names the homoiconic case.
- **Pack extensions are no longer guessed from the grammar's name.**
  `tree-sitter-clojure` seeded `.clojure` — an extension nobody uses, silently
  matching nothing while looking configured.

## [0.9.2] — 2026-07-25

### Added

- **Docker + Compose recognizers** (ADR
  `openspec/changes/2026-07-25-docker-compose-recognizer/`). `Dockerfile`
  previously produced ONE `config` node and `compose.yaml` a bag of 17 flat
  `config_key` nodes — three of them labelled `image`, with the actual image
  refs (`ghcr.io/acme/api:1.2.3`, `postgres:16`) nowhere, and `depends_on`
  present as a key but never as an edge. Now: a `service` node per compose
  service, a `stage` node per Dockerfile build stage, `uses_image` edges to the
  shared `image:<ref>` node, `depends_on` edges between services (list AND map
  forms) and between stages (`COPY --from`), and a compose→Dockerfile edge when
  `build:` resolves to a file that exists. Reuses the k8s lane's exact image
  convention, so a repo with both k8s manifests and compose files converges on
  ONE node per image with edges from both lanes (pinned by golden assertion).
  Literal-only: `${VAR}` is never resolved, `extends`/`include`/profiles are
  never merged, and `environment:`/`env_file` are not read at all — neither
  keys nor values — so the credential surface is excluded by construction.

- **Python and Rust dependency extraction** (ADR
  `openspec/changes/2026-07-25-structured-formats/`, S7). `deps` used to print
  `(0 dependencies)` on a repo declaring 61 of them — a verb lying by omission
  about the second-largest ecosystem, while emitting 199 `config_key` nodes
  from the very `pyproject.toml` that held the answer. Now recognized: PEP 621
  `[project]` + `optional-dependencies`, poetry (incl. groups), PEP 735
  `[dependency-groups]`, `[build-system] requires`, `[tool.uv]`,
  `requirements*.txt`, and Cargo `[dependencies]`/`[dev-]`/`[build-]` including
  inline tables, `[dependencies.<name>]` sub-tables, `[workspace.…]` and
  `[target."cfg(…)".…]`. Namespaces `pypi` and `crates`, with PEP 503 name
  normalization so `flit_core`/`typing_extensions` don't split into duplicate
  nodes. New `internal/extract/tomlwalk` — a stdlib TOML **table** walker in the
  `yamlwalk` tradition (no TOML library; the validated prototype scored
  1,639/1,639 declarations across 103 real manifests, 100% precision and recall
  against `tomllib`).
- **pip-compile / uv lock output is skipped, not indexed.** 61% of pypi
  declarations in a real sample come from `requirements*.txt` and 12 of 40 of
  those are resolver output; emitting transitive pins as *declared* dependencies
  would be the same dishonesty in reverse. Detected by generated-by header (in
  the leading comment block only) or by the fully-`==`-pinned + `--hash=` shape.
  Matching table-anchored parsing, never a version-string scan — a naive scan
  invents ~12 phantom deps from flask's own `[tool.tox…] commands` array.

### Fixed

- **SECURITY: a secret's VALUE could reach agent context through a citation.**
  The store never held secret values — but `card` and `query --include-content`
  re-read the cited line off disk at answer time, so a `config_key` node
  anchored at `spring.datasource.password=…` printed the credential straight
  into the model's context. Reproduced on the shipped binary across
  `.properties`, `.ini`, `.toml` and compose YAML, and it needed **no**
  `--include-content` — plain `card` was enough. This violated the hard rule
  that a secret's value must never enter an agent's context window.
  Hydration now redacts at both choke points (`bodyHead`, `hydrateHits`):
  a line whose KEY names a credential (`password`/`secret`/`token`/`api_key`/
  `private_key`/`connection_string`/…) has its value withheld, and an embedded
  URL credential is masked to `scheme://user:***@host` — the same shape
  `internal/sources` already reports. The key and its exact line stay visible,
  so the citation is still useful; only the value is withheld. Over-redaction
  is the deliberate failure mode (a leaked value cannot be pulled back out of a
  model's context; an over-redacted one costs one file read). `verify`'s drift
  comparison still sees the real bytes.
- **Golden tests were not hermetic w.r.t. grammar packs.** They isolated the
  store but discovered packs from the machine-global `~/ctxoptimize/grammars`,
  so a developer's installed packs took part in every "hermetic" fixture
  gather — and one malformed pack failed three unrelated golden tests with an
  error about a language nobody was testing. The package now points
  `CTX_OPTIMIZE_GRAMMARS` at an empty temp dir for its whole run.

- **The Newtonsoft judged floor was a number nobody ever measured.** `min_score`
  16.5 was introduced in 7588bd8 by applying linux-block's figure to the second
  corpus, so the judged tier had never once been green and `golden.yml` was RED
  on every run from 2026-07-20. Corrected to the measured 12.5 — verified
  identical on a binary built from 0de40e3, i.e. no change regressed it — with a
  `_floor_note` recording that the 7.5-point gap (N17/N19/N20, usage-shaped "how
  do I serialize / create a serializer / run the tests") is the quality target,
  to be closed by fixing retrieval and never by editing the floor.

- **Config keys no longer depend on invisible whitespace** (S1). The
  nested-key guard in the config lane compared against a trailing-trimmed copy
  of the line, so an indented key was skipped only when it happened to carry
  trailing whitespace — the same file produced 9 nodes trimmed and 4 with
  trailing spaces. Keys are now indexed consistently at every depth, and the
  doc comment that misdescribed this (and hid it) is rewritten.
- **Config keys are no longer harvested from inside YAML block scalars** (S2).
  A `key: |` / `key: >` body is opaque data, not config structure. On real k8s
  manifests this removed 9 junk nodes parsed from an embedded
  `postgresql.conf`; on Newtonsoft.Json's `azure-pipelines.yml` it removed 11
  PowerShell lines (`$basePath`, `$keyPath`, `[System.IO.File]`, …). A `- key: |`
  list item now measures its indent including the `- ` marker (the `yamlwalk`
  rule) — without that, the item's sibling keys (`env`, `displayName`,
  `condition`) looked like block content; the corpus tier caught it.
- **Manifest-pack nodes carry a `Location`** (S3). Pack-emitted nodes had no
  file:line, so they could not be cited or passed to `verify` — the store's core
  contract. Real line numbers for yaml and xml; json falls back to the
  file-level `L1` (`encoding/json` discards positions) rather than inventing one.
- **Manifest-pack node ids are namespace-scoped** (S4). The id was
  `<file>::task:<name>` while the label was `<ns>:<name>`, so two rules yielding
  the same name for one file collided on id and one was silently dropped.
  Now `<file>::task:<ns>:<name>`. **This changes existing pack node ids** (no
  packs ship bundled, so only user packs are affected).
- **The documented manifest-pack example now works** (S5). `"target/@name"`
  matched nothing on a real Ant `build.xml` because selectors are root-anchored
  and exact-depth; it is `"project/target/@name"`. The package doc now states
  the selector's actual limits instead of implying a descendant match.
- **`grammar build` honors `CTX_OPTIMIZE_GRAMMARS`** (S6). The pack loader
  honored it and the builder did not, so a built pack could land where nothing
  would ever load it. Resolution now lives once in `store.GrammarsDir()`, shared
  by loader and builder — which also removes an inverted dependency in which the
  extractor imported the toolchain builder. A third site (`languages remove`)
  had the same bug.

### Changed

- **Docs tell the truth about sources and the extension doors** (ADR
  `openspec/changes/2026-07-25-structured-formats/`, S8 — coverage is the
  user's lane via adapters/packs, ours is that what we emit is honest). The
  skill + the committed usage card now document the **query** side of a
  captured source (the kind vocabulary `database`/`schema`/`table`/`view`/
  `column`/`collection`/`key_prefix`/`cluster`/`topic`/`consumer_group`/
  `server`/`stream`/`bucket`/`prefix`/`api`/`path`/`operation`/
  `securityScheme`, relations `contains`/`references`/`uses`, worked
  `nodes`/`edges`/`card` examples) and state plainly that **source subgraphs
  are ISLANDS**: a connector only ever sees a URL, so there is no
  code↔table/topic/config_key/endpoint edge and "which code writes this
  table" is not answerable. Spec routes and code routes are disclosed as
  separate, unjoined `route` nodes with identical labels (measured 0% join
  rate), as is the spec-format split (openapi connector: JSON only; the
  in-repo route lane: YAML only). `deps` ecosystem coverage is named
  (npm · go · maven · gradle · nuget · pypi · crates), with Ruby/PHP called
  out as an adapter case and pip-compile locks as deliberately skipped.
- **New skill reference `references/extending.md` — the traps in the doors we
  point users at.** A grammar pack whose declaration names duplicate existing
  ones silently deletes working `calls` edges (measured on real Apache beam:
  126 correct edges destroyed, 1.10% of 11,501, plus 1 invented wrong edge;
  66.6% repo-wide name-collision rate) — count `calls` edges before and after
  adding a pack; qualified labels do not fix it. Manifest-pack selectors are
  root-anchored and exact-depth, `*` matches exactly one level with no
  descendant operator, two attributes of one element cannot be paired, and
  `emit` is only `dependency|task` — anything else belongs in an adapter
  script.

## [0.9.1] — 2026-07-24

### Fixed

- **Definitions beat import stubs and tests** (ADR
  `openspec/changes/2026-07-24-answer-quality/`, F1/F2 — the measured `card`
  0.66 judge score). `card url_for` on flask returned the `module://url_for`
  import stub (no signature, no body, no file:line) because exact-label ties
  broke by smallest ID; `query "where is url_for defined"` ranked tests and
  stubs above the definition. Now: real declarations outrank `module://` stubs
  at every resolve tier, and query downranks stubs (×0.25) and test-file nodes
  (×0.5) unless the question itself asks about imports/tests. `card url_for` →
  `src/flask/helpers.py L200-L251`. No perf change (~10ms queries).
- Instructions marker no longer stamps `vv0.8.0-…` on dev builds.

### Changed

- Agent skills + committed usage card teach the 0.9.0 surface:
  `--include-content`, `sync --adapters/--all/--no-wiki`, autosync config,
  `node`/`impact` aliases.
- Golden net pins the 0-change resync short-circuit (message + ceiling) — the
  incremental-sync win may only move down.

## [0.9.0] — 2026-07-24

### Added

- **Fast incremental re-sync** (ADR `openspec/changes/2026-07-24-lazy-autosync/`,
  levers 1+2). A 0-change re-sync short-circuits on a stat-only tree signature
  BEFORE engine init (~0.73s → **~0.03s**); the 32 MB wasm engine compiles once
  into a disk-backed wazero cache (cold gather ~0.91s → **~0.57s**); git-history
  and wiki regen skip when provably unchanged. Byte-identical to a `--force`
  rebuild — pinned by six scenario tests (edit/add/delete/folder/ignored/module).
- **Lazy autosync on query + `sync` = the resync verb** (ADR
  `openspec/changes/2026-07-24-lazy-autosync/design.md`, lever 3). A read verb on
  a stale store can now bring itself current — config-gated, **code-only**, off by
  default:
  - `.ctxoptimize/config.json` `"autosync"`: `"off"` (default) | `"lazy"` |
    `"block"`; accepts a bool too (`true`→lazy, `false`→off). Global default in
    `~/ctxoptimize/config.json`; env override `CTX_OPTIMIZE_AUTOSYNC`.
  - **lazy** — a stale read spawns a detached child `sync` and answers NOW from
    the current store (0 ms added latency); the next read sees the refresh. One
    sync in flight, guarded by a PID lockfile in the store (no stampede). Detach
    is per-GOOS (`Setsid` on Unix, `DETACHED_PROCESS|NEW_PROCESS_GROUP` on
    Windows).
  - **block** — a stale read resyncs inline first, then answers (always fresh).
  - Staleness is lever 1's tree-signature, so it catches **uncommitted** edits
    (git-HEAD freshness would miss them). Scope is LOCKED to code: auto-sync never
    runs adapter scripts and never dials a native source.
- **`sync` is now the first-class resync verb**: code + local producers by
  default (no dial), incremental via levers 1+2. `sync --adapters` also re-runs
  adapter scripts; `sync --all` also refreshes native sources (dials).
- **Resync skips the wiki** (ADR `openspec/changes/2026-07-24-wiki-scale/`).
  Query/card/affected read the graph, never the wiki, so autosync (lazy child +
  block inline) refreshes the graph only; `--no-wiki` on `add`/`sync` is the
  explicit escape hatch. At Linux scale wiki regen was ~98% of a 24.7-min gather
  — a resync no longer pays it. Explicit `add`/`sync` still build the full wiki.
- **`--include-content` on `query`/`card`**: opt-in on-demand source hydration —
  the cited `file:line` range is read from disk at answer time and returned
  inline (`content_error` when unreadable, never a silent empty body). Nothing
  is stored; the pointer-only store stays 3–10× smaller than body-storing rivals.
- **Partition-and-quarantine gather**: one invalid node no longer discards the
  whole index — bad items are quarantined and reported, the rest commit. Proven
  on full Linux: 0 B before → 2.85M nodes / 4.6M edges, 9 items quarantined.
- **Field-standard aliases**: `node` (= `card`), `impact` (= `affected`).

## [0.8.0] — 2026-07-24

### Added

- **Native, portable, jq-free filter surface** (ADR
  `openspec/changes/2026-07-24-portable-export-consumption/`). No read verb
  ever needs `jq`/`python` again — one shared in-process predicate engine
  (`internal/graphfilter`), federated across all modules at a repo root.
  - **`nodes` / `edges` / `deps` verbs** — filter by kind, file-type,
    relation, confidence, id-prefix, label, from/to, producer, scope, and
    `--where k=v`/`k~v`; `--select` projects fields; table by default,
    `--json`/`--ndjson` for machines. `deps --importers` returns
    dependency → scope → importing-files in ONE command (retires the
    multi-line `export | jq` join). Measured ~4× faster than `export | jq`
    with 47–64× less memory on a 220k-edge store, and the only path that runs
    on stock Windows/Alpine.
  - **`export`** gains the same filter flags + `--ndjson`; bare `export` is
    byte-identical (non-breaking).
  - **`query`** pre-rank narrowing (`--kind`/`--where`/… ranks WITHIN the
    filter); **`affected --kind`** post-filters the blast set (e.g. tests);
    **`hubs --kind`** ranks within a kind. All gain `--ndjson`.
- **Top-level `scope` on dependency nodes** (issue #5 F1) — the field
  consumers reach for first is populated (`metadata.scopes` kept for
  back-compat).
- **Undeclared-dependency drift signal** (issue #5 F2) — a scoped npm import
  (`@scope/pkg`) with no declared dependency is flagged as a queryable
  `undeclared_dependency` node + file edges (`ctx-optimize nodes --kind
  undeclared_dependency`) — the "imported but never declared" signal for
  architecture-drift analysis.

## [0.7.0] — 2026-07-24

### Added

- **Code → dependency links + normalized scope** (ADR
  `openspec/changes/2026-07-23-code-dependency-edges/`, issue #5). A new
  `deplink` producer bridges the code lane's `module://<import>` targets to
  the manifest lane's `dep:<ns>/<name>` nodes with `resolves_to` edges, so
  the graph answers "which files use package X" and `affected dep:npm/react`
  crosses the dependency boundary to every importing file. Resolution is
  exact for npm (subpath-stripped) and go (longest-prefix, the repo's own
  go.mod module skipped), unambiguous-prefix-only for maven/nuget —
  ambiguous candidates dropped, never guessed; all links `INFERRED` +
  `synthesized_by`. Dependency scope is now filterable without a hardcoded
  framework ignore-list: each `declares` edge carries a normalized
  `scope_class` (`runtime|dev|peer|optional|test|build|indirect`) beside the
  raw section name, and each `dep:` node carries a `scopes` aggregate.
  Measured: +0.4–1.7% edges, ≤1.4 ms on a 220k-edge monorepo store
  (`spikes.md`).
- **Native sources — an env var holding a URL is the whole contract** (ADR
  `openspec/changes/2026-07-17-bundled-adapter-templates/`). Databases,
  buckets, queues, and external APIs enter the store with one declaration:
  the env var's value is a URL, the URL scheme picks the connector.
  **9 connectors**, all pure Go, wire-protocol-native (no pg_dump/atlas/tbls
  on any machine): postgres, mysql, mongodb, redis, kafka, nats, s3
  (stdlib SigV4 — minio-go banned for its 15ms init), mssql, openapi
  (http(s) or a spec file path).
  - **Verbs**: `add <ENV_NAME>` (resolve → dial → capture → merge → record
    in config `sources` on success only); `capture <ENV_NAME>` (one
    connector, Batch JSON on stdout, no store write — the composition/debug
    primitive, also the callback for adapter scripts doing tunnels/vaults);
    `adapters list` (recorded sources + schemes); `adapters help <scheme>`
    (setup card generated from the connector's own parameter table — never
    drifts from code). `up` re-captures recorded sources after the gather
    under a **24h TTL** (`--sources=always|never`), reports per-source
    outcomes — captured | skipped | failed (failed keeps prior nodes) —
    with staleness ages, and reconciles undeclared source producers
    (`--prune-sources`). Unset var = a clean one-line skip so teammates
    without credentials still `up`; `--strict` turns those into CI
    failures. A repo with no sources adds zero cost to the gather path.
  - **Secret hygiene by construction**: argv takes env-var NAMES only
    (`^[A-Z_][A-Z0-9_]*$`); a literal password in a committed entry is a
    hard error at load; values resolve process env → `.ctxoptimize/.env` →
    root `.env` (validated dotenv subset; origins reported name-only; a
    git-TRACKED `.env` warns loudly) in memory at dial time; stored ids go
    through a fail-closed textual sanitizer (never `net/url.Parse`, which
    echoes full URLs and chokes on real AWS secrets); every output —
    errors, summaries, panics — passes a value-scrub choke; a hermetic
    grep gate plants a fake password and greps the entire store tree plus
    all output (wrong-password and panicking-connector cases included).
    `.ctxoptimize/.gitignore` (scaffolded) covers `.env*` by construction.
  - **The logical-shape rule**: every connector captures what a developer
    reasons about, never physical/instance data — system schemas/dbs/topics
    skipped, a partitioned table is ONE node with `partitions: N`
    (chunks/children never enumerated), redis is a bounded prefix-pattern
    SCAN summary, s3 lists prefixes only (depth-capped), mongo fields from
    a capped sample; any truncating cap is reported in the summary line.
  - **Measured (postgres, 5-run medians, connect included, localhost)**:
    a 100-table / 3-schema / 1,307-column corpus captures in **31 ms** —
    vs pg_dump `--schema-only` 101 ms, atlas 248 ms, tbls 1,356 ms — and on
    the trap corpus (1 table with 100 partitions + 500 fake Timescale
    chunks = 706 raw tables) it emits **101 logical tables** with
    `partitions: 100` as a fact, where the others emit 606–716. Filtering
    is free (naive unfiltered: 33.8 ms).
  - **Companion binary**: drivers live in **`ctx-optimize-adapters`**
    (19.7 MB), shipped beside the main binary in every archive and npm
    package. The main binary keeps **zero driver imports** — 43.2 MB
    unchanged, query p50 within noise (compiling the drivers in breached
    the ≤+10% query gate at +13%) — and execs the sibling (names-only argv;
    the child re-resolves the same env ladder) only when a source dials.
    Companion missing → loud error naming the binary + install hint.
- **`.ctxoptimize/instructions.md` — the committed usage card** (same ADR,
  Scaffold additions). `init`/`up` scaffold and refresh a self-contained
  card — intent table, verify discipline, store-vs-grep ladder, sources
  flow, remote push/pull, `up` — inside a version-stamped managed block:
  refresh is **upgrade-only** (an older binary never rewrites a newer
  file's block) and never touches text outside the markers. Teammates'
  agents inherit full usage with zero installation; the CLAUDE.md/AGENTS.md
  pointer blocks shrink to the one-liner verb discipline plus a reference
  to the card.
- **Skill surfaces**: `references/sources.md` (the sources flow, env-var
  routes, skip semantics, companion note), the adapter-callback pattern in
  `references/adapters.md`, and `source-add`/`source-capture`/
  `adapters-catalog` routes in `activation-routing.xml`.

## [0.4.2] — 2026-07-17

### Added

- **`verify` — deterministic citation checking** (ADR
  `openspec/changes/2026-07-16-verify-verb/`; maintainer: "the model gets
  too hallucinated, need some way to get defensive"). Before a human acts
  on a claim: `ctx-optimize verify "<node-id | exact-label |
  file:L10-L20>" ...` — node exists (EXACT only, verify never fuzzes),
  file exists, line range in bounds, and drift vs the gather-time git HEAD
  the store already records. Verdicts `ok | drifted | missing-node |
  missing-file | out-of-range`; exit 0 only when ALL claims hold, so hooks
  and CI can enforce grounding. Untracked/non-git files report drift
  `unknown`, never a false clean.
- **Ambiguity-aware resolution — safe by default** (graphify audit: its
  `explain` silently answers about the nearest prefix match; that bug
  class is now refused). Fuzzy ties on card/explain/affected/path/
  change-plan return ranked "pick one" candidates instead of guessing;
  `--fuzzy` opts into the top candidate and the answer STAYS labeled.
  Every resolution reports `resolved_via: exact-id | exact-label |
  last-segment | fuzzy` (JSON + text banner). Fuzzy hits also need ≥half
  the asked tokens — a junk name can no longer resolve off one stray
  common token (caught by the new probe suite).
- **Grounding probe suite** (`internal/golden/grounding_test.go`) — the
  anti-hallucination tier: six adversarial probes where the RIGHT answer
  is a refusal, a labeled fuzzy match, or a failed verification. Runs in
  every `go test` / `task golden`.
- **Two-sided ladder in the skill** — replaces the absolutist gate: a
  tool-choice table (symbols/structure → store; literals/config
  values/comments → grep directly, say so), READ the cited range when
  behavior matters (explicitly not a violation), two misses = switch
  tools, verify before a human acts, abstain over padding. Hook context
  carries the one-line version.

  **Measured (2026-07-17, gates held):** ambiguity-refusal rate on both
  judged 20-question scoreboards: 0 (floors 16.5/20 unchanged); bench
  unchanged (subprocess query p50 19.2ms, 1597 tok/call — within the
  ≤+10%/≤+20% gates; gather within ≤+5%); `verify` ≈ card-class latency
  (store-load dominated, ~50ms cold for 3 claims on a 2.1k-node store).

## [0.4.1] — 2026-07-16

### Changed

- README: pkg.go.dev badge (#3). Docs-only release.

## [0.4.0] — 2026-07-16

**Breaking.** The remote is now YOUR script (ADR
`openspec/changes/2026-07-16-scripted-remote-transports/`): the binary
ships no transport of its own — `remote push` / `remote pull` run the
commands you declare in the committed config. The built-in `file://` +
`s3://` transports and `remote init` are gone.

### Added

- **`up` — THE command** (ADR `openspec/changes/2026-07-16-up-verb/`,
  amended: "the fundamental people should love"). One idempotent verb goes
  from ANY state to a store that answers: **no config → bootstraps it**
  (monorepos via scan `--yes`, curatable after) and gathers; empty store +
  declared `remote.pull` → run it (falls back to a local gather, loudly);
  empty store, no remote → gather; store stale vs git HEAD → fast
  re-gather (adapter scripts skipped); fresh → no-op. The whole
  getting-started story is `npm i -g @muthuishere/ctx-optimize &&
  ctx-optimize up`. `init` stays for authors wanting control and on a
  pull-declaring clone redirects to `up` instead of pulling itself. Every
  onboarding surface (pointer blocks, global rule, skill routes, docs)
  teaches `up`. CI gate: `ctx-optimize up && ctx-optimize fresh`.

### Changed

- **`remote push` / `remote pull` execute declared commands.**
  `.ctxoptimize/config.json` carries the transport:
  `{"remote": {"push": "node .ctxoptimize/push.js", "pull": "…"}}` — any
  shell line (js, py, sh, inline). The binary resolves scope, runs the
  command (cwd = repo root), and hands it `CTX_STORE_DIR`,
  `CTX_STORE_KEY`, `CTX_SCOPE_PREFIX` (module scope), `CTX_DIRECTION`.
  Non-zero exit fails the verb. Same trust model as adapters. `init`'s
  auto-pull-on-clone now runs the declared pull command.
- **`init` scaffolds an inert git-lane transport** —
  `.ctxoptimize/push.js.sample` + `pull.js.sample` (zero-dep node: a git
  repo hosts every store) and a rewritten `remote.example.md` (git / s3 /
  custom lanes). Arming = rename two files + add the config block.
- **The skill authors transports**: on "set up sharing" the agent arms the
  samples or writes the script, declares the commands, and commits — no
  chat-recipe retyping.

### Removed

- `internal/remote` (file:// + s3:// SigV4, tree sync, manifest-diff
  transfer), `remote init` (incl. `--local` and the store-local
  config.json it wrote), and the `${VAR}` credential resolver — secrets
  stay env-var NAMES that the shell expands at run time.

### Migration (v0.3 → v0.4)

| You had | Do this |
|---|---|
| `remote init file://…` (git-hosted folder) | arm the scaffolded `push.js.sample`/`pull.js.sample`, set `STORE_REPO_URL`, declare the config block |
| `remote init s3://…` | save the s3 lane script from `remote.example.md` (aws CLI), declare it for push + pull |
| `remote init --local` | move the commands into the committed config (per-machine remotes are gone) |
| legacy config (`"remote": "s3://…"` or `{type,url,credentials}`) | loads fine but is inert; push/pull print this migration pointer |

## [0.3.11] — 2026-07-16

### Changed

- **Skill: push/pull teaches both hosting lanes end-to-end.**
  `references/push-pull.md` now carries complete, executable setup recipes
  instead of an abstract `remote init <url>`: **Lane A** — a private GitHub
  repo as the store host (`gh repo create/clone` → `remote init file://…` →
  push + git publish → teammate clone + pull; store artifacts are sorted
  ndjson, so git diffs them cleanly); **Lane B** — an S3-compatible bucket
  (AWS/R2/MinIO/Hetzner) including the `${VAR}` credentials object for
  non-AWS endpoints. Both mirror the `.ctxoptimize/remote.example.md` that
  `init` scaffolds, and the skill tells agents to follow that file when
  present. The `remote-init` route and SKILL.md share row trigger on "set
  up sharing over github / a bucket".

## [0.3.10] — 2026-07-16

### Added

- **`update` now updates the binary too.** One command, whole tool: the
  binary lane runs first — npm-managed installs delegate to
  `npm install -g @muthuishere/ctx-optimize@latest` (wrapper +
  optionalDependencies stay in sync); goreleaser standalone binaries
  download the platform asset from GitHub Releases, verify sha256 against
  the release's `checksums.txt`, and swap atomically (any failure leaves
  the current binary untouched); dev builds and unrecognized installs are
  left alone with a note. Then skills + hooks + global rule refresh from
  the binary that is NOW current (via subprocess when it just changed, so
  the new bundle lands). `update --check` reports without touching
  anything. This is user-invoked network ONLY — same doctrine as `grammar
  build`'s zig download; the binary never checks for updates in the
  background. `CTX_OPTIMIZE_UPDATE_API` / `CTX_OPTIMIZE_UPDATE_DL`
  override the endpoints for tests and mirrors.

## [0.3.9] — 2026-07-16

### Added

- **`update` — refresh every installed surface after a binary upgrade.**
  `ctx-optimize update` re-runs the install lanes (skills + hooks + global
  rule, same platform/flag selection as `install`) and prints the npm
  one-liner for updating the binary itself — the CLI never phones a
  registry (deterministic contract: no network except your remote).

- **Skill installs are now an EXACT replace.** The bundle is staged in a
  temp sibling and swapped in, so files an older version shipped but the
  current one dropped are removed instead of lingering as stale orphans an
  agent might read. Local edits to installed skill files are restored to
  bundled truth.

### Changed

- **`uninstall` no longer requires `--skills`** (still accepted): plain
  `ctx-optimize uninstall` removes everything `install` wrote — skill dirs,
  hook entries (surgically: shared files like `~/.claude/settings.json`
  only lose our `UserPromptSubmit` entry), and the global rule. Stores and
  committed repo pointer blocks stay, and the report says so.

## [0.3.8] — 2026-07-16

### Added

- **`sync` — the fast lane.** `ctx-optimize sync` re-gathers the repo you're
  in (code, docs, manifests, git; prunes deleted, re-emits changed, refreshes
  wiki + navigator) but **skips adapter scripts**, which can be arbitrarily
  slow (DB dumps, doc converters). Skipping is safe: replace is
  producer-scoped, so adapter nodes stay put — `sync` prints how many were
  skipped. Takes no path by design (`add <path>` for another repo);
  `add . --no-adapters` is the same thing spelled long.

- **`adapters <list|run [name]>` — the slow lane, on demand.** Re-run every
  adapter script or just one by name when the external system changed (schema
  migrated, topics moved) — running one adapter never disturbs the code
  graph. Skill surfaces (SKILL.md routing, sync.md, adapters.md,
  activation-routing.xml) all route the two lanes.

- **`init` scaffolds `remote.example.md`** next to config.json — the
  push/pull setup as commented recipes (git-repo host and S3/R2 bucket),
  since JSON can't carry comments. `${NAME}` is baked in at scaffold time;
  every other `${VAR}` survives verbatim for env-time resolution. Scaffold
  templates now live as real files under `internal/project/templates/`
  (go:embed), not backtick-escaped Go strings.

- **`init --instructions CLAUDE|AGENTS|ALL|NONE`** picks which agent
  instruction files get the pointer block (persists to config; re-running
  `init` is idempotent — identical pointer content is never rewritten).

- **Agent pointers route BY INTENT.** Every surface (global block, per-repo
  pointer, SKILL.md frontmatter + hot-path table) now teaches the intent
  router — find→`query` · inspect→`card` · edit→`change-plan` ·
  impact→`affected` — instead of a flat verb list.

- **`change-plan` — the first composed one-call verb (A2 + A1 + tests-for).**
  `ctx-optimize change-plan "X"` answers "I'm about to change X" in ONE
  bounded call: signature, callers, blast radius, **which tests to run**
  (the derived tests-for view — affected filtered to test declarations, no
  persisted edge), historical co-changes, and a confidence footer separating
  extracted from inferred edges and co-change evidence. Output is capped per
  section with overflow summarized (`--json` for everything).

  **Measured on this repo: 229 tokens in 1 call vs 2,270 tokens across the
  query+card+affected chain it replaces — ~90% fewer answer tokens.** (One example: the size of one command's output, not a session saving; see [docs/savings.md](docs/savings.md).) Against
  the bench's session finding (100 calls ≈ 150–190k tokens), routing
  change-intent questions here is the first real cut. Skill routing updated
  (SKILL.md hot-path row + activation-routing route); alias: `plan`.

- **Dev-env lane, first slice: task-runner facts.** Taskfile.yml (+ env
  variants), Makefile, and justfile targets become `task` nodes — same shape
  as npm scripts (`<file>::task:<name>`, label `task:`/`make:`/`just:`,
  command + desc metadata, line-anchored) — so "how do I build/test/run this
  repo" is answerable from the graph. Literal-or-silent: variables, pattern
  rules, `.PHONY`, assignments, and settings emit nothing. Landmarked in the
  golden fixture; all floors/scores/bench gates held (judge 16.5/16.5 — L19
  stays a gap: linux `block/Makefile` genuinely has no rule targets, only
  `obj-y` config keys, which L16 already answers). Known follow-up: the
  config lane also indexes these files as `config_key` nodes — overlapping
  facts to dedupe when the lane grows.

- **Golden acceptance suite** (`internal/golden/`) — the never-break net.
  Hermetic fixture repos (a multi-module config repo with a multi-path
  `src/`+`tests/` .NET module; a plain csproj/sln repo) are pinned as exact
  snapshots + query-ranking goldens in every `go test ./...`. Pinned real
  corpora run env-gated locally and via `.github/workflows/golden.yml`
  (shallow clones at fixed refs).

  **Baseline scores AND performance (measured locally 2026-07-16 before
  commit; both are enforced — extraction floors at the exact measured
  numbers, performance ceilings at ~10× measured wall so slow CI passes but
  an order-of-magnitude regression fails. Neither the score nor the speed may
  regress without a deliberate, reviewed spec change):**

  | Corpus | Nodes (floor) | Edges (floor) | Gather measured / ceiling | Probe query measured / ceiling |
  |---|---|---|---|---|
  | linux v6.9 `block/` | 8,163 | 12,007 | 0.6–1.1s / 12s | 8ms / 1500ms |
  | Newtonsoft.Json 13.0.3 (multi-path src+tests) | 10,131 | 19,194 | 1.3–2.6s / 25s | 33ms / 1500ms |
  | fixture: multimod config repo | exact snapshot (76 lines) | — | ~0.4s / 10s | ranking goldened |
  | fixture: csproj/sln repo | exact snapshot (23 lines) | — | ~0.4s / 10s | ranking goldened |

  Landmarks enforced alongside: `ll_back_merge_fn` / `blk_rq_merge_ok` /
  `elv_rqhash_add` + calls-into floors (linux); `JsonConvert` /
  `JsonSerializer` classes + **344** cross-split test→source calls floor
  (Newtonsoft); cross-split call edge, npm dep+task, go.mod dep, k8s image
  (fixtures). Query latency reference on this repo's live metrics: query avg
  7.0ms (n=92), card 0.6ms (n=91).

- **Judged Q&A scoreboard** — 20 agent-shaped questions per corpus, each
  routed through the same verb the skill teaches (query/card/affected/path)
  and marked deterministically (1 / 0.5 / 0). Gap-marked questions are
  deliberate zero-scorers documenting known weaknesses — the target list for
  the next feature. The floor is enforced: the score may only move UP, in a
  reviewed diff.

  **Marks (measured 2026-07-16, floors set at these values):**

  | Corpus | Score | Enforced floor | Known gaps (the next-feature target list) |
  |---|---|---|---|
  | linux-block | **16.5 / 20** | 16.5 | L17 gatekeeper ranks below top-5 lexically (0.5 — `trace` should fix); L18 `blk_rq_merge_ok` loses to wrappers (ranking); L19 Makefile *targets* not task nodes (dev-env lane); L20 tests-for has no in-tree tests to find |
  | Newtonsoft.Json | **16.5 / 20** | 16.5 | N17/N19 test files outrank source methods (ranking test-noise defect); N18 `PopulateObject` demoted (0.5); N20 no dotnet task facts (dev-env lane) |

  Notable passes: N14 "which tests exercise SerializeObject" — the derived
  tests-for view working end-to-end via `affected`; N15 NuGet deps of the
  test project; L16 the iocost build-config key (Makefile config lane already
  answers it).

- **Bench harness (`task bench-extract`, ADR step 0)** — cold gather p50/p95
  (10 runs), 5-file incremental refresh, query/card latency, peak RSS, store
  size, AND the agent-session cost model: subprocess spawn+answer per call
  and the 100-call session bill. Same-machine regression gates vs committed
  `proof/bench/baseline-*.json` (gather ≤+5%, query ≤+10% with a 5ms noise
  floor, RSS ≤+10%, output tokens ≤+20%).

  **Agent-cost baseline (2026-07-16): latency is NOT the cost — output
  volume is.** Subprocess query ≈ 19–29ms/call (100-call session ≈ 2–3s
  wall), but each query answer is ~1,500–1,900 tokens, so a 100-query
  session feeds the agent **~150–190k tokens** of answer text. This is the
  measured basis for choosing the next requirement: cut tokens-per-answer
  (terse mode / tighter default budget) and calls-per-session (composed
  verbs) — not shave milliseconds.

## [0.3.7] — 2026-07-16

### Fixed

- **Viewer crashed on mount for every store** ([#2]). The Viewer tab threw
  `Cannot access 'de' before initialization` and fell back to the error
  boundary; all other tabs worked. Root cause was a temporal dead zone in
  `ForceGraph`: the mount effect called `resize()` synchronously, which ran
  `requestDraw()` → `wake()` → `requestAnimationFrame(loop)` while `loop` was
  still an uninitialized `const` declared ~160 lines below (minified to `de`).
  Not store-specific and not a circular import. `loop` is now a hoisted
  function declaration.
- **Local builds always reported `0.0.0-dev (none, unknown)`.** Only goreleaser
  injected the version ldflags, so `task build` produced an unstamped binary and
  `task local-install` *copied* it — the copy then went stale silently. `build`
  now stamps `Version`/`Commit`/`Date` from git, and `local-install` symlinks
  onto `PATH` so it always tracks the last build.
- **Release notes leaked `docs:`/`chore:` noise.** goreleaser's changelog filters
  used bare `^docs:` regexes, which never matched this repo's scoped commits
  (`docs(skills):`). Filters now allow an optional scope, drop merge commits, and
  group Features/Fixes.

### Added

- **Dashboard UI tests + a CI job for them.** The UI ships as a committed
  `go:embed` dist, so `task ci` and `go install` stay node-free — which also
  meant no Go test could ever see a crash inside the bundle (exactly how the
  Viewer bug shipped). `ForceGraph.test.tsx` now mounts the component under
  jsdom and runs its effects, and CI gained a `dashboard` job (tsc + vitest).
- This CHANGELOG.

## [0.3.6] — 2026-07-15

### Added

- **The skill exposes the full CLI surface.** `references/activation-routing.xml`
  routes every verb as a `<route>` with its trigger, goal, and exact command —
  answer, build, customize, share, export, learn, and manage — plus the gate
  rules and disambiguation.
- **A global "knowledge graph before grep" rule.** `install` now writes a
  marker-fenced block into `~/.claude/CLAUDE.md` and `~/.codex/AGENTS.md`: use
  the store where a `.ctxoptimize/` exists, and offer to create one where it
  doesn't. `uninstall` strips it. Self-gates on `command -v ctx-optimize`, so
  it's inert if the binary isn't installed.
- **Per-build-system module-parsing assets.** Deriving `modules[]` from a build
  system is the agent's job, so it gets one asset each:
  `modules/dotnet-sln.md`, `gradle.md`, `maven.md`, `js-workspaces.md`,
  `naming-fallback.md`, plus `config-json.md` for the config contract itself.

### Fixed

- **Minified/generated bundles no longer pollute the graph.** Committed dist
  output and `*.min.js` sit under the size cap and aren't gitignored, so they
  were indexed — one minified line parses into thousands of junk symbols that
  dominated `hubs` and `query`. Files whose longest line exceeds 50KB are now
  skipped by shape (language-agnostic). Re-gathering this repo pruned 437 junk
  nodes.

## [0.3.5] — 2026-07-15

### Added

- **Modules across folders (multi-path modules).** A module is a name plus a
  *set* of paths: `{"name":"Billing","paths":["src/Billing","tests/Billing.Tests"]}`.
  Scattered source and tests gather into one store in a single pass, so
  test→source calls resolve across the split instead of breaking at the folder
  boundary.
- **One-step clones.** `init` detects a committed config with a `remote` and no
  local store, and pulls the prebuilt graph instead of rebuilding from source.

### Fixed

- **One bad node can no longer blank the whole viewer.** A malformed node is
  dropped or cleaned on its own and every healthy node still renders, with an
  error boundary as a last resort. Covered by unit tests.

### Changed

- The agent-instruction pointer block is XML-gated: it checks
  `command -v ctx-optimize` first, so a committed `CLAUDE.md`/`AGENTS.md` is
  inert on a machine without the binary.

## [0.3.4] — 2026-07-14

### Added

- Viewer node detail opens source — VS Code / file / GitHub blob links.

### Fixed

- Viewer force-graph settles and stops, plus a node cap — no more tab crash on
  large graphs.

## [0.3.3] — 2026-07-14

### Added

- Viewer producer filter (adapters / files / docs filterable alongside kinds).
- Global context/cost-saved stat on the Overview screen.

## [0.3.2] — 2026-07-14

### Added

- Dashboard: project-scoped settings, add packs from the UI, repos cache +
  reload, Overview landing screen; the viewer first-classes route/dependency/k8s
  kinds.
- The skill teaches the full v0.3 surface: `onboarding.md` + `dashboard.md`
  references, hardened `customize.md`, triggers for setup/onboard/serve/manage.

## [0.3.1] — 2026-07-14

### Added

- First-class customization helper: `references/customize.md` teaches agents to
  add framework routes, k8s, build-tool deps, and new languages via drop-in
  packs (`routes` / `manifests` / `languages add`).

### Changed

- Dashboard UI redesigned to match the site aesthetic — green accent, system
  fonts, responsive, across all screens.

## [0.3.0] and earlier

The v0.3 line established the current shape: tree-sitter code extraction
compiled to WASI (12 embedded languages + drop-in grammar packs), markdown docs,
framework routes, build-tool dependencies, Kubernetes topology, git co-change,
the local dashboard (`serve`), sync-only remotes (`file://` + `s3://`), the
agent skill, and the npm distribution. See the git history for detail.

[#2]: https://github.com/muthuishere/ctx-optimize/issues/2
[0.3.7]: https://github.com/muthuishere/ctx-optimize/releases/tag/v0.3.7
[0.3.6]: https://github.com/muthuishere/ctx-optimize/releases/tag/v0.3.6
[0.3.5]: https://github.com/muthuishere/ctx-optimize/releases/tag/v0.3.5
[0.3.4]: https://github.com/muthuishere/ctx-optimize/releases/tag/v0.3.4
[0.3.3]: https://github.com/muthuishere/ctx-optimize/releases/tag/v0.3.3
[0.3.2]: https://github.com/muthuishere/ctx-optimize/releases/tag/v0.3.2
[0.3.1]: https://github.com/muthuishere/ctx-optimize/releases/tag/v0.3.1
