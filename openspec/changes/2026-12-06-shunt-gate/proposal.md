# ADR 2026-12-06 shunt gate — optional PreToolUse gates that route a large Read or file-dump to the cheaper worker

Status: IMPLEMENTED on branch feat/ctx-shunt; real-host benchmark and failure-path e2e run in ctx-optimize-test on 2026-12-06 (see Evidence; results are task-dependent). Built on branch feat/ctx-shunt (ADR written first, then measured, then built; the 2026-12-06 task brief stands in for the owner sign-off). Ships dark. Local commits only: no push, no PR, no release.
Builds on: 2026-12-05-host-native-subagent-routing (the cheaper-worker roles), 2026-11-30-audit-switch-store-cap (the audit switch), ADR 55/56 (the PreToolUse image hook this sits beside).
Reference: Spotify's `shunt` plugin, spotify/portal-ai-plugins @ plugins/shunt (read 2026-12-06).

## What Spotify's shunt does (read from the source, not the README)
Three layers: two PreToolUse hooks (hard gate), two scripts that call a worker, two skills that tell the model when to call the scripts.

| | `check-file-size` (matcher `Read`) | `check-bash-read` (matcher `Bash`) |
|---|---|---|
| Threshold | `SHUNT_MIN_LINES`, default **350** lines (`wc -l`); a non-numeric value falls back to 350 | same variable and default |
| Gates | a `Read` with **neither `offset` nor `limit`** on an existing file over the threshold | a command line that starts with `cat`, `head`, `tail`, `less` or `more` and whose first non-flag argument is an existing file over the threshold |
| Passes | `offset` or `limit` set; file at or under the threshold; missing file or empty path (Read reports the error) | any command containing `|` or `>` (a pipe or a redirect, anywhere in the string); no path found; missing file; file under threshold; every other command (`grep`, `git`, ...) |
| Does instead | **blocks**: `{"decision":"block","reason":"File is N lines (threshold: T). Use the /bulk-reader skill to delegate this read ... If you need exact content for editing, re-read with an offset/limit"}` | **blocks** with the same pointer to `/bulk-reader` |
| The worker | not the hook: the skill runs `bulk-read --question Q --paths F...`, which wraps each file in `<file path=...>` tags and makes ONE `aika:invoke-chat` call to a mode named `bulk-reader` (Spotify's Portal/AiKA model, temperature 0.2, "structured bullets only"). The corpus goes to the worker; Claude sees only the answer. | same |
| Summarises? | The hook never summarises. The worker does, on request. | same |
| Not gated | code writing is a second skill (`code-writer`) with no hook. | |

Reported benchmark (their 162K-line Java monorepo): 4,014-line file 33,684 -> 5,737 tokens (82 %), 7,408-line source+test pair 75,990 -> 4,148 (94 %), 1,281-line cross-service 16,221 -> 821 (94 %); mean 90 %.

Defects visible in the source (we do not copy them):
1. `head -5 big.go` and `tail -20 big.log` are **blocked** (flags are stripped, only the line count of the file is tested). Those are targeted reads.
2. A pipe or a redirect anywhere (even `cat big.go && rm x > /dev/null`) disables the check, and `cat big.go` after `cd dir &&` is not recognised (the command must START with `cat`).
3. Line count only: a minified 4 MB one-line file is "0 lines" and passes.
4. The gate cannot tell the lead from the worker: a hook fires inside the subagent too (Claude Code documents `agent_id` / `agent_type` on the hook input for this), so a worker that is a Claude subagent would be blocked from reading the file it was sent to read.
5. If the worker is not set up (no portal-cli, no mode), the hook still blocks. There is no fallback to the original call.
6. `{"decision":"block"}` is the deprecated PreToolUse shape; the current one is `hookSpecificOutput.permissionDecision`.

## Problem
A lead frontier model (Opus/Sonnet) reads a 2,000-line file whole to answer one question. Every byte is billed at the lead's price, every turn after it, until compaction. ADR 2026-12-05 already gives the lead cheaper tiered subagents (`ctx-scout`, haiku, read-only) and a measured -67.9 % cost across three scenarios, but nothing stops the lead from reading directly: routing is advisory (a fixed pointer in SessionStart). Spotify shows a hard gate raises uptake because the model is told, at the moment of the expensive call, what to do instead.

## Decision
### 1. Two optional PreToolUse gates, one command: `ctx-optimize hook shunt`
Installed only when the user sets `config input-compress shunt-mode route` (Claude Code: one `PreToolUse` entry, matcher `Read|Bash`, command `ctx-optimize hook shunt`, in `$CLAUDE_CONFIG_DIR/settings.json`). Off by default; the installed entry is a pass-through while the mode is `off`. `uninstall` already removes every `ctx-optimize hook *` entry.

**Read gate.** A `Read` is gated only when ALL hold: no `offset`, no `limit`, no `pages`; the path is a regular file; its size is over `shunt-bytes` OR its line count is over `shunt-lines`; the extension is not an image, `.pdf` or `.ipynb` (those have their own handling and the image hook owns them); the file is not under the ctx-optimize store (artifacts, image cards: a deliberate recovery read); the file is not one we denied earlier in this session (see 4).

**Bash gate.** A command is gated only when it is ONE simple command (no `| & ; < > \` $ ( )`, no newline, no `&&`) of the form `cat|less|more|head|tail|bat|nl [flags] FILE...` and at least one FILE is a regular file over the threshold, AND the form is a dump: `cat`/`less`/`more`/`bat`/`nl` always; `head`/`tail` only with an explicit count over `shunt-lines` (`head -n 4000 f`); a bare `head f` / `tail f` (10 lines), `head -n 20 f`, `tail -f`, `sed -n 10,40p f` and `grep PATTERN f` are targeted and pass. One plainly quoted path as the last word (`cat "big file.log"`, `cat 'a b.log'`) is accepted: the quoted text is lifted out, must not start with `-` and (double quotes) must hold no `$`, backtick, backslash or `!`, and the rest of the line must still pass the metacharacter check; any other use of quotes passes. A command with a pipe or redirect is **never** gated, which is Spotify's rule kept (it is a deliberate filter), but because the gate only fires on a single simple command the escape hatches in defect 2 are closed by being conservative: anything we cannot parse passes.

Thresholds: `shunt-lines` default **350** (Spotify's value, kept so the comparison is like for like), `shunt-bytes` default **65536** (about 16k tokens; this is what catches minified one-liners).

### 2. What it does instead: deny with a route to the existing cheaper worker, never call a model
The gate itself makes NO model call and dials nothing (the main binary's doctrine). It answers `hookSpecificOutput.permissionDecision: "deny"` with a reason that names the file, its size, the threshold and the route:

> ctx-optimize shunt: PATH is 4,014 lines (limit 350). Delegate this read: start the `ctx-scout` subagent (Agent tool, subagent_type ctx-scout) with the file path and your specific question; it returns a short file:line brief. For exact content (editing) read a range: Read with offset and limit are never gated. Reading the same file whole again in this session is allowed.

The worker is the **existing** read-only haiku role `ctx-scout` from `delegate claude on` (internal/delegatehost). Nothing is redesigned: no new role, no new model setting, no new worker loop. The external `delegate run` loop (a user-configured model, an agent loop with write tools) is NOT used: it is a heavy, write-capable worker for implementation, and calling it from a hook would be an automatic model dial.

### 3. Safe fallback: allow the original call whenever the route is not real
The gate allows (prints nothing, the host runs the original call) when: the mode is not `route`; the config is unreadable or any value is malformed; the host is not Claude Code (Devin also reads Claude hooks but its tool is `read`, the matcher is case-sensitive, and the binary also checks the host: **Devin behaviour is unchanged**); `agent_id` is present on the input (the call is the worker's own, defect 4); no `ctx-scout` agent file exists under `$CLAUDE_CONFIG_DIR/agents` or the repo's `.claude/agents` (nothing to route to: defect 5); the file cannot be statted; or anything throws. `config input-compress shunt-mode route` prints a warning when no `ctx-scout` exists, naming `ctx-optimize delegate claude on`.

### 4. Deny once, then allow
The first whole read of a file in a session is denied; a second whole read of the same file in the same session is allowed. The state is a set of path hashes per session under `<store>/shunt/` (never a path, never content), pruned with the artifact retention. Check and remember are ONE step under a per-session O_EXCL lock file (portable, no flock): parallel tool calls on the same file cannot both be the first read (24 parallel real hook processes: exactly one deny, three rounds), a multi-file dump remembers every file it names (deny if any is unseen), and a lock that cannot be taken in about a second lets the original call run (a stale lock over 5 s is taken over). This is the safety net for every unforeseen loop (a worker host we did not anticipate, a model that genuinely needs the whole file): the cost of a wrong deny is one extra turn, never a stuck session.

### 5. Config keys (compress.* style, `config input-compress <word> [value] [--project|--global]`)
| word | key | default | |
|---|---|---|---|
| `shunt-mode` | `compress.shunt_mode` | `off` | `off|route`; setting `route` installs the Claude hook, `off` leaves it as pass-through |
| `shunt-lines` | `compress.shunt_lines` | 350 | lines; 0 = default |
| `shunt-bytes` | `compress.shunt_bytes` | 65536 | bytes; 0 = default |

All three may be set per repo (`--project`). `input-compress on|off` does not touch them: the gate is a separate, explicit opt-in, and `all` never switches it on.

### 6. Audit: reuse compress.ndjson, behind the existing audit switch
Each decision (denied or passed with a reason) appends one numbers-only row: `kind: "shunt"`, host, session, tool (`Read` | `Bash`), lines, bytes_in (file size), tokens_before (bytes/4 estimate of what the lead was spared), reason (`denied`, `allowed-repeat`, `no-worker`, `subagent`, `targeted`, `small`, `not-file`, ...). No path, no command. Nothing is recorded while audit is off. `usage --compress` prints one `shunt:` line (denied N, about T tokens of reads redirected, passes by reason). It is NOT counted into "saved": the lead's saving is only real if the worker's brief is cheaper than the read, which is what the benchmark measures.

## Rejected
- **Calling a model from the hook** (summarise the file inside the gate and return the summary as the reason): an automatic model dial from a hook breaks the "no model call unless the user typed the verb" doctrine, adds seconds of latency to every gated read, and cannot ask the lead's question (the hook does not know it). The subagent gets the question.
- **`updatedInput` rewriting a big Read into a ranged Read** (add `limit`): silently returns a truncated file the model believes is whole.
- **Using `delegate run`** as the worker: see 2.
- **Gating Grep/Glob/WebFetch/MCP results**: already handled by size at PostToolUse (ADR 54); a PreToolUse gate cannot know the size.
- **A code-writer gate** (Spotify's second skill, unenforced there too): out of scope.
- **On by default**: everything ships dark (ADR 2026-11-29-switches-default-off).

## Limits (stated)
- Only Claude Code is wired. Devin's tool names and deny shape were not verified in this session (and Devin has no `ctx-scout`); it passes through. Karya, Codex, Copilot: not wired.
- The saving exists only when the lead then delegates and the brief is smaller than the file. A lead that ignores the reason pays one wasted turn plus the repeat read (deny once, then allow): the benchmark measures this, it is not assumed.
- Claude Code must be restarted to load a newly installed hook entry (settings are read at session start).
- `wc -l`-style line counting reads the file (bounded: counting stops past the threshold, and a file over `shunt-bytes` is decided from its size without reading it).

## Verification plan
Unit tests (hermetic: temp HOME/CLAUDE_CONFIG_DIR/store): every row of the gate table (targeted read passes, offset/limit pass, small passes, image/pdf pass, large denies, minified one-liner denies, store path passes, repeat passes, subagent passes, no ctx-scout passes, devin passes, mode off passes, malformed config passes, `head -5`/`tail -20`/`sed -n`/`grep` pass, `cat big` denies, `cat big | grep` passes, `cd d && cat big` passes), deny JSON shape, audit row only when audit is on and holds no path, installer idempotent and removed by uninstall, config keys validate and round-trip, image hook and PostToolUse compression byte-identical with shunt on and off. `task ci` green.
Benchmark: the same real task, with and without the gate, on Claude haiku in the ctx-optimize-test klark session (KLARK_SESSION exported explicitly), best of 3; primary tokens, worker tokens, total cost, latency. Real-host runs are allowed ONLY in that session.

## Evidence (2026-12-06)

### Built and checked offline (no host, no model, $0)
- Real binary built from the worktree, real installer (`delegate claude on --subagent-model haiku`, `config input-compress shunt-mode route`) under a throwaway HOME/XDG/CLAUDE_CONFIG_DIR via `e2e/shunt/run.sh` with `SETUP_ONLY=1`: the gate arm's settings.json holds `ctx-optimize hook shunt` (matcher `Read|Bash`), the off arm's does not, ctx-scout is installed in both; the guard confirmed the real ~/ctxoptimize config, audit log and Claude/Devin settings unchanged.
- That binary, hook payloads in the shape Claude Code documents, on a pristine copy of this repo: whole `Read` of `internal/app/app.go` (4,223 lines, 167,188 bytes, about 41,800 tokens by bytes/4) is denied, the deny reason is about 700 bytes (about 175 tokens); the second whole read, a ranged read, `head -5 hook.go` and a call carrying `agent_id` pass silently; `cat internal/app/hook.go` (573 lines) is denied. Twenty hook calls take 0.10-0.11 s wall (about 5 ms each, mostly process start) on both the pass-through and the repeat path.
- `usage --compress` over those calls: `shunt: 24 large read(s) seen, 2 denied ... allowed-repeat 21, denied 2, subagent 1`, nothing added to the saved totals.
- Unit tests: `internal/app/shunt_test.go` (every row of both gate tables, deny-once per session across the two gates, every safe fallback, off-by-default and malformed config, thresholds and project override, audit rows numbers-only and absent with audit off, no store created, usage and JSON output, config keys and installer idempotence, coexistence with the image hook and removal by `uninstall`, the ctx-scout role pin, image/OCR/PostToolUse behaviour unchanged with the gate on).

### Real-host evidence (klark session ctx-optimize-test, Claude Code 2.1.337, model haiku, 2026-12-06)
Scripts: `e2e/shunt/run.sh` (benchmark, `TASK=lookup|enumerate|bigenum`, best of 3 per arm), `e2e/shunt/failures.sh` (failure paths). Result files are committed under `e2e/results/shunt-*`. Prices are assumptions (haiku list prices, cache write 1.25x, read 0.1x). Harness launches `env -u CLAUDE_CODE_EXPERIMENTAL_CODE_MODE claude --model haiku --tools Bash,Read,Write,Edit,Glob,Grep,Agent --setting-sources project` so the owner's REPL/code-mode config and CLAUDE_CODE_SUBAGENT_MODEL do not leak in. Every rep verified its answer; 3/3 verified in every arm.

| task | gate fired | primary tokens, gate vs off (best) | cost | wall | worker runs |
|---|---|---|---|---|---|
| run 1, owner's REPL/code-mode config (invalid setup: denials hit inner Bash, lead never saw the route) | 3,3,1 | +25.2% | +12.4% | +22.2% | 0 |
| `lookup` (grep-able question) | never (0/3) | -25.4% | -19.9% | -40.0% | 0 |
| `enumerate` (22 KB file, whole-file read) | 1 per rep | +29.6% | +21.2% | +33.3% | 0 |
| `bigenum` (167 KB app.go) | 1 per rep | -53.4% | -78.7% | -52.9% | 0 |

Read these honestly:
- **The lead never started ctx-scout in any benchmark rep (worker tokens 0).** After the deny the lead went to targeted Read/Grep itself. So the measured effect is the gate acting as a "do not dump the whole file" nudge, not worker routing. The worker route works (see f-subagent below) but the model chose not to use it in these tasks.
- On the 167 KB file the gate won clearly in 2 of 3 reps (cost 0.032 and 0.034 vs 0.150 to 0.170 for the three off reps); rep 2 of the gate arm denied once, then read the file anyway (cost 0.146, about equal to off). Best-of-3 is -78.7%, the median is -77.8%; do not read this as a guaranteed saving.
- On a 22 KB file the gate cost MORE (+21%): a denial costs a round trip and the model then reads in pieces. Default thresholds (350 lines or 64 KB) fired here because the file has 575 lines. Advice in docs: raise `shunt-lines` if your files are mid-sized.
- `lookup` differences (-20%) are noise: the gate fired 0 times, the arms ran identical hooks. Run-to-run noise is about +-25% on these small tasks (uptime load 3 to 20 during the runs).
- Both roles are haiku here, so the worker is not cheaper per token; the possible win is keeping a big file out of the primary's repeated context. A primary on a bigger model would change the arithmetic and was not measured.

#### Failure paths (`e2e/results/shunt-failures-2026-12-06-43050.md`)
| cell | task completed (answer verified) | denials | shunt rows | observed |
|---|---|---|---|---|
| f-noworker (no ctx-scout.md anywhere) | yes | 0 | 1, reason no-worker | big Read passed through untouched |
| f-nobinary (hook entry present, binary missing from PATH) | yes | 0 | none (hook never ran) | plain Read succeeded; Claude Code showed no blocking error |
| f-badconfig (malformed project config) | yes | 0 | none | gate off, Read passed |
| f-toolerror (missing file, then a big file) | yes | 1 | 1, reason denied | "File does not exist" is not a gate row; the big read was denied once and the task finished with ranged reads |
| f-subagent (ctx-scout does the big read) | yes | 0 | 1, reason subagent | worker ran 3 messages (87,638 cache-write tokens + 13,538 cache-read, 860 out tokens), whole-file read allowed |

#### The agent_id check (reviewer item 4): answered
Claude Code 2.1.337 **does** send `agent_id` and `agent_type` (`ctx-scout`) on PreToolUse for a subagent's own tool calls (seen for Read and Glob), and does not send them for the lead (every lead call: `agent_id=no`). The probe is `e2e/shunt/probe.py`; the subagent pass-through in the gate is therefore live-verified, not just documented.

#### Guard findings (not attributable to this work)
`e2e/lib/guard.sh` reported FAIL in three of the benchmark runs: the real `~/.claude/settings.json` hash changed and the real `audit.ndjson` gained two `actor:dashboard input-compress.update` lines. Every command of the benchmark ran with pinned HOME/XDG/CLAUDE_CONFIG_DIR and per-arm stores under the work dir; a dashboard and other Claude sessions were live on this machine. Reported to the coordinator, not fixed here.

#### What the numbers do not prove
They do not prove a saving for the typical session. They show: (a) the gate fires and fails safe on every path tested, (b) subagent reads pass, (c) on one very large file it removed 53% of primary tokens in the best case, (d) on a mid-size file it can cost 20%. That is the reason it ships off by default.

#### Regression of the existing hook e2e (same session, gate NOT installed, so it shows the existing paths are unchanged)
- `e2e/compress/run.sh`: **16 PASS, 0 FAIL** (Claude: MCP, Grep, huge artifact, read-lines, big_json sidecar; claude-tools: Grep, Glob, Read compressed live; Devin: same five). Result: `e2e/results/compress-2026-12-06-61128.md`.
- `e2e/images/run.sh` product cells: claude/tool, devin/tool, devin/@path all reach 1024x576 and restore the original; claude/@path stays 1920x1080 with no PreToolUse event, identical to the committed ADR 55 evidence (`2026-11-27-image-compression/product-e2e.md` line 8): the @path attachment never goes through a tool, so no PreToolUse hook can shrink it. Result: `e2e/results/images-2026-12-06-40386.md`.
- Both runners were already red at the base commit for a reason unrelated to the gate: compression ships dark since v0.18.0, `install --compress` says "installed but OFF", and neither runner opted its throwaway store in (first run: compress 2 PASS / 12 FAIL, "compressed=0"; images stayed 1920x1080 with 0 product copies). Fix, in the runners only (no assertion weakened): each cell's store runs `config input-compress on` (compress runner also `config input-compress audit on`, since the checks read `compress.ndjson`; images runner opts in the product cells). Guard line after every run: real config, audit log and Claude/Devin settings unchanged.
