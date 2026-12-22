# Lifecycle hooks (opt-in, off until switched on)

Turn compression on with **one command**: `ctx-optimize config input-compress on` (`--project` for one repo). It sets the
switches and installs the hooks below for every host found (Claude Code, Devin CLI, GitHub Copilot CLI, and OpenCode through [one plugin](#opencode-adr-2026-12-06-opencode-host)); `off` leaves them installed as
pass-through. Everything ships off: after a release nothing changes for a user until they run it.

`ctx-optimize install` keeps doing exactly what it did. The same hooks can be installed by hand (the manual path; it does not
flip the switch and prints `run: ctx-optimize config input-compress on`):

```
ctx-optimize install --claude --compress        # PostToolUse (matcher *): compress any large tool result
ctx-optimize install --devin --compress         # PostToolUse (matcher *) on Devin: exec (successful and failing commands) and every other tool
ctx-optimize install --copilot --compress       # postToolUse + preToolUse hook file for GitHub Copilot CLI (see below)
ctx-optimize install --claude --session-check   # SessionStart: one line, only if this repo needs `up`
ctx-optimize uninstall                          # removes these and everything else we installed
```

Claude hooks merge into `~/.claude/settings.json`, the Devin hook into `~/.config/devin/config.json` (matcher `*` on both hosts, ADR 54; your other settings and hooks are untouched, a file we cannot parse is
left alone) and are idempotent. An older install scoped to `Bash` / `exec` is **migrated** to the single `*` entry on the next
`install` (our hook leaves the old group, any hook of yours in that group stays). The hooks call `ctx-optimize hook post-tool` / `hook session-start`; the logic is the
same deterministic code as `ctx-optimize compress` ([cli.md](cli.md#compress-and-read-lines--shrink-a-large-output-keep-every-byte-recoverable)).
No model is involved.

## What was verified, and the limits

Tested against real hosts on 2026-11-26. Re-verify on a new major version of either.

| | Claude Code 2.1.332 | Devin 3000.15.14 |
|---|---|---|
| Replace a Bash/exec result | **Yes, successful commands**, via `hookSpecificOutput.updatedToolOutput` in the tool's own response shape | **Yes**, same field, in Devin's `{success, output, error}` shape (Devin 2026.8.18 ignored it) |
| Failing command (non-zero exit) | Delivered in full: the host fires `PostToolUseFailure`, whose output cannot be replaced | **Compressed**: Devin still fires `PostToolUse` with `success: true` and `error: null`, and the only sign of failure is the trailing `Exit code: N` in `output`; that code is kept as `exit status: N`. A `success: false` or non-null `error` result (the tool call itself failed) passes through |
| Large output | full text read from Claude's `persistedOutputPath` | full text read from Devin's `overflow_path` (only a regular, non-empty file under `$TMPDIR/devin-overflows-*`, owned by you, ≤ 64 MB, UTF-8) |
| What `install --compress` does | installs the hook | installs the hook (`--devin`) |
| Other tools | **Compressed by size** (ADR 54): `Read`, `Grep`, `Glob`, `WebFetch` replaced in the tool's own object shape (a plain string is ignored for Grep, so the shape is mirrored; Glob/Grep file lists are replaced as the whole array); MCP tools via `updatedMCPToolOutput` | **Compressed by size**: every tool's `{success, output, error}` via `updatedToolOutput` |
| Tools with no verified shape (WebSearch, Task, …) | pass through unchanged, recorded as `unknown-shape` | edit/write and the like are small and pass through |
| Image reads (ADR 55, see below) | PreToolUse `updatedInput` on `Read` | PreToolUse `updatedInput` on the read tools |

Measured on Devin 3000.15.14 ($0): `seq 1 20000` — Devin would have shown 43,160 bytes (a 26 KB view of a 108,894-byte
output); after compression 526 bytes, artifact holds all 20,000 lines. A failing 3,000-line loop (exit 1): 27,066 → 615 bytes,
`exit status: 1` kept. Re-run 2026-11-27 (fresh worktree build, hook stdin/stdout captured on disk): `seq 1 20000` 43,154 → 576 bytes
(full 108,894), artifact 20,000 lines, `read-lines` line 10000 ok; 3,000 lines with longer text, exit 1: 24,181 → 1,927 bytes (full 85,893),
artifact 3,000 lines, `read-lines` line 1500 ok. Byte counts after compression include the artifact path, so they vary with the store location.

**Claude's Grep, Glob and WebFetch are off by default.** Claude Code 2.1.332 does not offer the model Grep, Glob or WebFetch unless you ask
(its headless `init` tool list holds `Read` but not Grep, Glob or WebFetch; search goes through `Bash`). Neither `CLAUDE_CODE_USE_NATIVE_FILE_SEARCH` nor
`CLAUDE_CODE_REPL` changes that. `--tools Bash,Read,Grep,Glob,WebFetch` turns all three on, and `--allowedTools Grep,Glob` turns on Grep and Glob.
Live run on 2026-11-28 (haiku, real installed hook, `e2e/compress/run.sh` case `claude-tools`): Grep 201,785 → 1,279 bytes, Glob (1,200 names)
6,399 → 1,009, Read (1,500 lines) 67,305 → 1,036. The model reported each preview's `Original:` file name back, and that name exists only in the
compressed result. WebFetch reached the hook as `below-threshold` (Claude's 14-byte summary) and passed through.

**What the preview keeps (ADR 53).** Up to 100 lines (`ctx-optimize config input-compress max-lines N`, default 100; the set is audited), each verbatim with its
original line number: start 3, middle 3, end 3; every error with 3 lines before and 4 after, extended over a following stack trace (max 20 lines per
block); warnings (warn, deprecated, `[WARN]`, `level=warn`, `*Warning`, logcat `W/`, rust `warning[E…]`, `path:line: warning`) with 1 line after, identical
warnings collapsed to one line plus `xN identical, lines A-B`; verdict lines; then the rarest remaining lines (numbers, hex and timestamps
normalized). Over budget, whole error blocks go in first-and-last first, never split. A result is replaced only when the preview is smaller than it, so
a short output (about 100 lines or fewer of short lines) passes through whole.

So on Claude Code the saving applies to large *successful* Bash output; on Devin to every large exec output that finished
with an exit code (a result with `success: false`, an `error`, or no `Exit code: N` trailer passes through). The overflow
file is only read from the hook's own `$TMPDIR`; if Devin's temp directory differs, large output passes through uncompressed. A 5,000-line failing build log still reaches the
model whole; use `ctx-optimize compress` yourself (`cmd 2>&1 | ctx-optimize compress --exit-code $?`) when you want that
shrunk. We do not replace prompts you attach directly; the one thing intercepted before a tool runs is an image read (below).

## Compress every big tool result (ADR 54)

The trigger is the **size of the result, not the tool**: the same thresholds (`input-compress lines` 25, `input-compress bytes` 8 KB) and the same 100-line budget.
Size is measured on the FULL result:

- Claude `Bash`: `persistedOutputPath`. Claude `mcp__*` over about 25k tokens: Claude has already swapped the result for a 1.6 KB pointer string, so the
  hook reads the saved file the pointer names (only inside the session's `tool-results`, at most 64 MB, UTF-8) and sizes that.
- Devin, every tool: `overflow_path` when present (same vetting as before). **Devin's copy can be partial** (spike: 8.36 of 10.0 MB); the preview says
  "Saved by Devin, may be partial." because the hook cannot detect it. A Devin bug report is filed separately.
- Otherwise the payload itself.

**JSON-aware preview.** When the result is one valid JSON object or array on at most three lines (minified API output, an MCP payload), the preview is the key
outline to depth 3 with types, array lengths, and the first 3 items of each top-level array, then `Original` (exact bytes) and **`Pretty copy`**
(`<sha>.pretty.json`, 2-space indent, keys in original order, every value byte preserved) with its `read-lines` command. This is what makes the middle of a
10 MB one-line JSON reachable: neither host's own Read can (Claude returns empty past line 1, Devin says "beyond end of file (3 lines)"). Multi-line (already
pretty-printed), NDJSON, JSON with a header line, truncated or invalid JSON keep the line preview: the outline only fires for one whole document. No model, stdlib only, deterministic.

**Saved outputs** live in `<store>/artifacts` (default `~/ctxoptimize/artifacts`), never in a repo, content-addressed and written once, kept
`input-compress keep-days` (7), and capped in total by `input-compress max-store-mb` (default 1024; oldest first, an original and its pretty copy together, never a file touched in the last minute; one
result larger than the whole cap is not stored and passes through). `ctx-optimize status` shows the count, the bytes and the folder.

**Measurement rows are opt-in (v0.18.1).** Every hook decision, disabled pass-through, image read and `read-lines` recovery used to append a row to `<store>/compress.ndjson`. They are now written only with `ctx-optimize config input-compress audit on` (`--project` for one repo); with it off (the default) the hooks build no event and write nothing, and compression, saved outputs and image shrink behave exactly the same. `usage --compress`, `status` and the dashboard say "audit is OFF" and how to turn it on. In-process, a hook call allocates about 20 fewer objects (2 KB) with audit off; the real saving is the file append and the log growth. This is not `audit.ndjson`, the always-on mutation log (`ctx-optimize log`).

**Still not covered (verified limits):** Claude `Read` over about 25k tokens fails before the hook runs; `WebFetch` already returns a small summary;
Claude `WebSearch`/`Task` and Devin edit/write were not tested and pass through; Devin's re-send on resume or compaction was not verified (Claude stores
the replaced text, so a resume keeps the saving). A `Read`/`Grep` of one of our own artifacts is never compressed again.

**Devin runs both hook files, once each.** Devin reads Claude-format hooks (`~/.claude/settings.json`, a repo's `.claude/settings.json`) as well as its own
`config.json` (verified 2026-11-27: both fired, in parallel, each receiving the ORIGINAL result). The entries `install --devin --compress` writes carry `--host devin`
(`hook post-tool --host devin`, `hook pre-tool --host devin`; an older unflagged entry is migrated). A `post-tool` / `pre-tool` call without the flag that runs under Devin
(`DEVIN_PROJECT_DIR` set and no `transcript_path` in the payload) exits silently, with no stats row, when Devin's config holds the flagged entry for that event. So with both
installs done Devin makes one decision per call, and either install alone still works (ADR 2026-11-28-devin-double-hook). Edge: `devin --config <other>` is not covered.

**Speed.** A small result that passes through costs a fraction of a millisecond of in-process hook CPU (`TestSmallResultPassThroughCPUPin` guards a 2 ms ceiling on the in-process work, CPU time not wall time; measured about 0.15 ms. Process start is about 4 ms CPU
on this machine and outside that test; the whole real hook call measured about 5 ms CPU per small result); the rest of a hook call is process start. Big results take longer by design (below).

## Results a script reads are left alone (ADR 2026-12-22)

In Claude Code's code mode the model writes a script, and the script calls `Bash`, `Read` and the rest. Those results go to the
script, not to the model, so a preview in their place is taken for the data (`JSON.parse` fails, or worse, a file is written back
from it). For such a call the hooks do nothing: no preview, no shunt denial, and the row says `script-internal`.

- **The signal** is the call's `tool_use_id`: `repl_...` inside a script (a subagent's script too), `toolu_...` for a call the model
  made itself, `REPL` and `Poll` included. It is **undocumented**, captured on Claude Code 2.1.355; `e2e/scriptinternal/run.sh`
  fails if a real host stops sending it. A missing or unknown id behaves as before.
- **Images are still shrunk.** An image read inside a script is attached to what the model sees, and both the path rewrite and a
  replaced result reach it.
- **What this costs:** in a code-mode session almost every tool call is made by a script, so command and file text is no longer
  compressed there and the shunt gate does not deny. Images still save.
- OpenCode (its plugin never forwards Code Mode inner calls) and Devin (no script tool) count as read by the model.
- **AGY** has a script tool (`run_workflow`) and no origin field. Once a conversation's transcript shows a workflow that names
  `call_tool`, or runs one from a file, every later call counts as script-internal; otherwise it counts as read by the model.

**`usage --compress`** counts as saved only results the model read directly: gross, read back by `read-lines`, and net, which can
be negative. Rows where we cannot tell whether the model read them (an earlier version, or a host such as Copilot CLI that does not say)
are shown apart and never added. Reading a saved original back with `cat` or a file read is subtracted like `read-lines`, never
more than the model had been shown of that result. A `read-lines` row carries the session when the host exports it
(`CLAUDE_CODE_SESSION_ID`); without it that read is not subtracted from any session, and the figure says so.

Image rows are reported apart, as **image tokens, estimated, not checked against what the model was billed**, never added to
text saved; image rows with no mark are totalled separately, and no saving is claimed for Gemini models.

## GitHub Copilot CLI (ADR 2026-12-06-copilot-host)

`config input-compress on` (or `install --copilot --compress`) writes ONE user-level hook file, `$COPILOT_HOME/hooks/ctx-optimize-compress.json` (default `~/.copilot/hooks/`; Windows `%USERPROFILE%\.copilot\hooks`), only when `copilot` is on PATH. It holds:

- `postToolUse`, matcher `bash|powershell|view|grep|rg|glob|web_fetch` → `ctx-optimize hook post-tool --host copilot`. Large results are replaced through `modifiedResult` with the same preview, thresholds, artifacts and audit rows as every other host (rows carry `host: copilot`). Same switches: `input-compress`, `text`, `audit`; no new config keys.
- `preToolUse`, matcher `view` → `ctx-optimize hook pre-tool --host copilot`: an image over `image-max-edge` (default 1024) is read from a shrunk copy through `modifiedArgs`. No `permissionDecision` is sent, so Copilot's own permission flow still applies.

Both entries carry a `bash` and a `powershell` command. The pre-tool command is wrapped (`|| true` in bash; in PowerShell `$ErrorActionPreference = 'SilentlyContinue'; try { … } catch { } finally { exit 0 }`, so the exit is reached whatever the command does) because **Copilot's command `preToolUse` is fail-closed**: a crash, a missing binary or any non-zero exit would deny the tool call. With the wrapper a broken or missing ctx-optimize leaves the call running unchanged (proven: binary missing, bad config and a crashing worker all left the output and the image view intact). `postToolUse` is fail-open. We never register `postToolUseFailure`, so a failed tool always reaches the model whole. Verified on Copilot CLI 1.0.117; the payloads are camelCase (`toolName`, `toolArgs`, `toolResult.textResultForLlm`). `toolArgs` is typed unknown in Copilot's docs: an object (what 1.0.117 sends) or a string holding a JSON object are both parsed.

How it behaves:

- **Shell results:** Copilot reports a non-zero exit as a successful result; the real status is only in the trailer `<shellId: N completed with exit code C>`, which the hook reads and which the preview keeps (`exit status: C`). A result with no trailer is a background or still-running command and passes through (`not-final`).
- **Huge shell output (`bash` / `powershell` only):** Copilot swaps a very large output (seen at 340 KB; 13.9 KB was not spilled) for a ~1 KB stub that names a spill file under the system temp dir. The hook follows it only when the WHOLE result is that stub (starts with the notice, stub-sized, one `Saved to:`, the preview, the shell trailer) and the file is one Copilot could have written: named `<ms>-copilot-tool-output-<pid>-<uuid>.txt`, directly in the system temp dir (symlinks resolved), a regular file you own with exactly one hard link (a hard link into the temp dir under Copilot's name is refused; not read on Windows), never a FIFO or device, modified within the last hour and not in the future (a few minutes of clock skew allowed), at most 64 MB, UTF-8, and starting with the very preview the stub carries (the stub must claim Copilot's own preview size, at least 400 characters, and the preview must equal the file's first characters exactly; a short preview binds nothing and is refused); it is opened once without blocking (`O_NONBLOCK`, so a FIFO swapped in cannot hang the hook) and the handle is checked again, must be the vetted file (`os.SameFile`), so a swap between check and read is refused. Anything else passes the stub through (`spill-unreadable`). The same notice inside a web page, a log or a grep hit is just text: it never makes the hook read a file.
- **`view` of text:** Copilot refuses files above roughly 16-20 KB itself ("File too large to read at once", about 150 B), so only the window between our threshold and that cap can be compressed. Images are out of band: no `postToolUse` hook can see them, which is why the image lane is the `preToolUse` path rewrite.
- **Saved originals and image copies live in the system temp dir** (`<tmp>/ctx-optimize-copilot-<uid>/artifacts`, images under `artifacts/images`), not in the store. For results: the e2e showed that Copilot's shell is denied a path outside the working dir and the temp dir in `-p` (the preview's default `read-lines <store path>` came back "Permission denied"), so on Copilot the preview names `ctx-optimize read-lines <path> --store <temp root> --from N --to M`, which the model's shell may run (proven: line 1500 recovered by the model through the shell, no denial). **Retention:** each save prunes that root by `keep-days` (default 7) and `max-store-mb` like the store, and the OS clears its temp dir; but the store-wide cap (`config store-max-mb`) and `ctx-optimize store prune` do NOT see it. To reclaim it by hand, delete `<system temp dir>/ctx-optimize-copilot-<uid>` (macOS: `$TMPDIR`, Linux: `/tmp`); nothing else lives there. For images: Copilot limits file access to the working directory and the system temp dir, and a rewritten path anywhere else is denied in `-p` and prompts interactively. The directory is created `0700` and refused if it is a symlink or owned by someone else. Same content-addressed names and `keep-days` pruning.
- **OCR card mode degrades to shrink on Copilot** (its menu would point the model at copies outside the file scope); the stats row records `host-file-scope`.
- Allow-list: `bash`, `powershell`, `view`, `grep`, `rg`, `glob`, `web_fetch`. Everything else (`edit`, `create`, `task`, `ask_user`, MCP tools) passes through; MCP results are not compressed until their shape is verified on a real server.
- Not covered: Windows/PowerShell was not run on a real host; the interactive TUI was driven for the image scenario only (pty, `e2e/copilot/tui.py`: shrunk copy delivered, no permission prompt); repository-level hook files are not installed (they need folder trust and would write into your repo).

Migration and defaults: nothing changes until you run `config input-compress on`; `uninstall` removes this file (and the `sessionStart` pointer file). A same-named file that is not ours is never overwritten or removed: ownership is the exact content we write, or an older version of it in which every entry holds only the keys we write (`type`, `matcher`, `timeoutSec` 30 or 15, the command lines) and every command line is exactly one of ours; an `env`, `cwd`, another `timeoutSec` or matcher, a chained command or any other key makes the file yours, never the mere presence of the word `ctx-optimize`. Evidence: [e2e/results/copilot-2026-12-06.md](../e2e/results/copilot-2026-12-06.md), checks against the real binary at zero cost (BYOK endpoint, no paid model).

## Never in the way

The hook returns the original result untouched when: the output is small; the command is a `ctx-optimize` command
(including `code run`); the command names an artifact path (a deliberate recovery read); the result already names an
artifact; the result is an image or interrupted; the preview would not be smaller; the payload is not what we expect; or
saving the artifact fails. A hook error never fails the tool call. Artifacts are local (`<store>/artifacts`, owner-only,
removed after 7 days).

## Images the agent reads (ADR 55)

`install --claude --compress` / `--devin --compress` also install a PreToolUse hook (`ctx-optimize hook pre-tool`; Claude matcher
`Read`, Devin `read`). When the agent reads a PNG or JPEG whose long edge is over
`input-compress image-max-edge` (default 1024; `ctx-optimize config input-compress image-max-edge 1280`), the hook answers with
`updatedInput` pointing at a resized copy in `<store>/artifacts/images/<sha>-<edge>.png`. Verified on Claude Code 2.1.332 and Devin
3000.15.14: the host stores the copy's size, and the original file is byte-for-byte untouched. Tokens per image are about
ceil(w/28) x ceil(h/28): 1920x1080 costs about 2,691, at 1024x576 about 777.

- Nothing is auto-approved: the hook sends no `permissionDecision`, only the rewritten input.
- **OCR card mode (ADR 56, opt-in):** `config input-compress image-mode ocr` makes the hook point a read of Claude `Read` / Devin `read` at a
  text card in `<store>/artifacts/images/` instead: the OCR text of the image, then a menu of pixel copies (`image-variants`, default 25,50;
  a recommended size; the full-resolution copy). A read of anything in that folder passes through, and the card never names the original's path.
  Any failure falls back to the shrink above. The card is a template (`<store-root>/image-card.md` or `.ctxoptimize/image-card.md`, placeholders
  `{{path}} {{dims}} {{bytes}} {{engine}} {{ocr_text}} {{variants}} {{recommended}}`; `{{path}}` is the file name only). Engines: the OS's own OCR
  (macOS, Windows, WSL via the Windows side), or your command (`image-ocr-command`, machine config only). Check it: `config input-compress image ocr-check`.
- Passes through untouched: an image at or under the edge, GIF/WebP, a file that is missing, corrupt, over 64 MB or over 40 megapixels, a
  relative path with no `cwd`, `~/` paths, any other tool. A hook error never fails the read.
- Devin keeps its own cap (1344 px for a 1920x1080 original), so on Devin the saving is 1344 → 1024 on the long edge.
- Not possible from a hook, on either host: Claude `@file.png` (attached before any hook runs) and pasted images (no hook sees the
  bytes). Ask the agent to read the file instead of @-mentioning it. Shrinking the clipboard before paste is a klark feature, which can
  call `ctx-optimize image shrink <png>`.
- By hand: `ctx-optimize image shrink shot.png [--edge 800]` prints the path to read.
- Copies count against `input-compress max-store-mb` with the saved outputs (oldest first, never anything under a minute old), `status` lists them (count, bytes, folder), and each read adds one numbers-only `image` row to `compress.ndjson` (dimensions, estimated tokens ceil(w/28)*ceil(h/28), reason shrunk/small/unsupported/error), shown by `usage --compress` and the dashboard. There is no purge verb. The Claude entry's matcher is `Read|read`, so Devin shrinks with only the Claude hooks installed (an old `Read` entry is upgraded by `install`).
- Copies older than `input-compress keep-days` (default 7) are removed when a new one is written.

## The shunt gate: large reads go to the cheap worker (ADR 2026-12-06)

Opt-in, off by default, on Claude Code, Devin, OpenCode and AGY (on AGY it is `config shunt on` plus `delegate agy on`, see the AGY section; on OpenCode the plugin asks before a lead `read` or `shell` call; subagent sessions are never asked about, and it needs `delegate opencode on`). A frontier lead model that reads a 2,000-line file whole pays for every line on every later turn. With the gate on, the first WHOLE read of a large file is denied with a one-paragraph reason that points at the cheap read-only `ctx-scout` subagent (the role `ctx-optimize delegate claude on` installs, haiku by default); the subagent reads the file and returns a short file:line brief, so the file never enters the lead's context. Inspired by Spotify's `shunt` plugin (spotify/portal-ai-plugins); the differences are listed below.

```
ctx-optimize delegate claude on                      # installs the ctx-scout role (once)
ctx-optimize config input-compress shunt-mode route  # sets the mode AND installs the Claude hook; restart Claude Code
ctx-optimize config input-compress shunt-mode off    # back to pass-through (the hook entry stays, doing nothing)
ctx-optimize config input-compress shunt-lines 350   # lines, default 350 (Spotify's value); shunt-bytes 65536 for one-liners
```

| setting | stored key | default | values | per repo |
|---|---|---|---|---|
| `shunt-mode` | `compress.shunt_mode` | `off` | `off` or `route` (anything else is refused) | yes |
| `shunt-lines` | `compress.shunt_lines` | 350 | whole number, 0 = default | yes |
| `shunt-bytes` | `compress.shunt_bytes` | 65536 | whole number, 0 = default | yes |

`ctx-optimize config input-compress` lists all three with their effective value and source; `... shunt-mode` alone prints the value. Setting `route` prints the install result, warns when no `ctx-scout` exists yet, and reminds you to restart Claude Code.

**Migration and defaults.** Nothing changes on upgrade: the mode is `off`, `install` and `config input-compress on` do not add the hook, and an existing config without the three keys behaves as before. The only way the hook gets into `settings.json` is `shunt-mode route`. To go back, `shunt-mode off` (the entry stays and passes through) or `ctx-optimize uninstall` (removes it with every other `ctx-optimize hook *` entry; your own hooks are kept). A project can opt in or out for itself with `--project` (committable), which beats the machine value; the hook itself is user-level, so it is installed once per machine, not per repo.

The words follow the `compress.*` keys (`compress.shunt_mode`, `compress.shunt_lines`, `compress.shunt_bytes`), may be set per repo with `--project`, and are independent of `input-compress on|off` (turning compression on never turns the gate on). The hook is one PreToolUse entry, matcher `Read|Bash`, command `ctx-optimize hook shunt`; `uninstall` removes it.

**What is gated** (and nothing else):

| call | gated when | passes untouched |
|---|---|---|
| `Read` | no `offset`, `limit` or `pages`, a regular file, over `shunt-lines` lines OR over `shunt-bytes` bytes | any ranged read, a file at or under the threshold (350 lines is allowed, 351 is not), a missing file, a directory, `~/` paths, PNG/JPEG/GIF/WebP (the image hook owns them), PDF, notebooks |
| `Bash` | ONE simple command: `cat`/`less`/`more`/`bat`/`nl` of a large file, or `head`/`tail` with an explicit count over `shunt-lines` (`head -n 4000 f`, `tail -n +10 f`) | `head f`, `head -5 f`, `tail -20 f`, `tail -f f`, `head -c N f`, `sed -n 10,40p f`, `grep`, `awk`, `wc`; ANY command with a pipe, redirect, `&&`, `;`, glob or substitution is not parsed and passes; the one exception is a single plainly quoted path as the last word (`cat "big file.log"`, `cat 'a b.log'`), accepted because the quoted text is lifted out and the rest of the line must still be metacharacter-free |

**Safe fallback: the original call runs** when the mode is not `route`, the config is unreadable or malformed, the host is not Claude Code or Devin (Karya, Codex and Copilot are unchanged: the matcher is case-sensitive and the binary checks the host; Devin has its own entry, below), the hook input carries `agent_id` (the call is a subagent's own, so the worker is never blocked from the file it was sent to read), no `ctx-scout` agent file exists (under `$CLAUDE_CONFIG_DIR/agents`, `~/.claude/agents` or a repo's `.claude/agents`: nothing to route to), the session id is empty, the file cannot be statted, the path is inside the ctx-optimize store (a recovery read), or anything throws. **Deny once, then allow:** the first whole read of a file in a session is denied; reading the same file whole again in the same session is allowed (the state is a short hash per denied path under `<store>/shunt/`, pruned with the artifact retention; never a path. The check and the remember are one step under a per-session lock file, so parallel tool calls on the same file cannot both be the first read, and a `cat a b` dump remembers every file it names; a lock that cannot be taken within about a second lets the original call run). A wrong deny costs one turn, never a stuck session.

**Failure paths (checked on a real host, see the ADR's evidence):** no `ctx-scout` installed, an unreadable or malformed config, a hook binary that is missing from `PATH` (Claude reports a non-blocking hook error and runs the original call), and a `Read` that fails on its own (missing file) all end with the original call running; none blocks a session.

**Limitations.** Claude Code and, since ADR 2026-12-06-devin-routing-shunt, Devin ([below](#the-shunt-gate-on-devin)); Karya, Codex and Copilot pass through. It routes; it cannot make the lead delegate, so the saving exists only when the lead follows the reason, and the first denied read costs one extra turn. Claude Code loads a new hook entry at session start. Both worker and lead are haiku by default on the benchmark, so the saving there is context size, not a cheaper token price. Line counting stops past the threshold and a file over `shunt-bytes` is decided from its size, so the gate never reads a big file whole to judge it.

### The shunt gate on Devin

ADR 2026-12-06-devin-routing-shunt. The same gate, now on Devin 3000.16.16. `ctx-optimize config shunt on` (global; the machine veto and global-on rule of the config scope apply unchanged) adds one Devin entry to `~/.config/devin/config.json`: PreToolUse, matcher `^(read|exec|run_subagent|read_subagent)$`, command `ctx-optimize hook shunt --host devin`, plus a PostToolUse entry on `run_subagent|read_subagent` for the bookkeeping below. It reuses `shunt_lines` / `shunt_bytes`, the deny-once state and the `kind: "shunt"` audit rows (`host: "devin"`).

| call | gated when | notes |
|---|---|---|
| `read` | no `offset`/`limit`, a regular file over the line or byte threshold | a ranged read passes |
| `exec` | one simple `cat`/`less`/`more`/`bat`/`nl` (or `head`/`tail` with a big count) of a large file | the GPT-class models Devin offers read through `exec` (`cat`, `sed -n`) rather than `read`, so this is the path that matters; `sed -n`/`head`/`tail` ranges pass |

- **Deny shape:** Devin turns `permissionDecision: deny` (also `decision: block` or exit 2) into `Tool rejected: <reason>`, and the model sees the reason (verified; payloads in `internal/app/testdata/devin/3000.16.16/`).
- **A worker is never blocked.** Devin's payload has **no `agent_id`**, and a subagent's tool calls fire the same hooks with the same `session_id`, so the Claude rule cannot be copied. The gate records a window per session (`<store>/shunt/<session>.sub`): open from a `run_subagent` PreToolUse until its PostToolUse (foreground), or from the dispatch until `read_subagent` reports completion (background), 30-minute expiry. Reads inside the window are allowed and recorded as reason `subagent`.
- **Passes through** when no `ctx-*` worker file exists (nothing to route to; reason `no-worker`), on any error, malformed config or missing store.
- **Limits, stated:** the window is a heuristic, not identity. A lead's own read during a foreground subagent (parallel tool calls in one message), the Ctrl+B background edge, and background subagents (the gate stays silent until `read_subagent` completes) can let a lead read through or leave the window open until expiry; every error leans toward allowing. `SubagentStop` never fires on Devin. Devin custom subagents are experimental. The post-tool compression keeps using Devin's `overflow_path` for truncated output (vetted: a regular file under `$TMPDIR/devin-overflows-*`, size-capped).

**No model is called by the gate.** It answers `permissionDecision: "deny"` and a reason; the lead decides whether to start the subagent. That is also the main limit: the saving exists only when the lead then delegates and the brief is smaller than the file. `usage --compress` prints one `shunt:` line (large reads seen, denied, passes by reason, and the lead tokens the denied reads would have cost, bytes/4) and never counts it as saved, because the worker's cost has to be subtracted first; the benchmark in `e2e/shunt/` measures that. Rows (`kind: "shunt"`: tool, lines, bytes, reason; no path, no command) are written only with `input-compress audit on`.

How it differs from Spotify's plugin: `head -5 big` and `tail -20 big` are not blocked there and are here; a pipe anywhere disables their check, ours parses only a single simple command; their gate counts lines only (a minified one-liner passes); it cannot tell the lead from the worker; it still blocks when the worker is not set up; it uses the deprecated `{"decision":"block"}` shape. Their worker is a Portal/AiKA mode called through `portal-cli`; ours is the existing `ctx-scout` role, no new role and no new model setting.

## OpenCode (ADR 2026-12-06-opencode-host)

OpenCode v2 (verified on the v2.3.0 binary and the `anomalyco/opencode` v2 source, 2026-12-06) has no hook file: its extension
point is a plugin module. `config input-compress on` (or `ctx-optimize install --opencode --compress`) writes **one** plugin,
`<config>/plugins/ctx-optimize.js` (`<config>` = `$OPENCODE_CONFIG_DIR`, else `$XDG_CONFIG_HOME/opencode`, else `~/.config/opencode`),
under the same `hooks = ALL` gate as Karya. A file of that name that is not ours is never overwritten or removed; `uninstall`
removes only ours. The plugin has no logic: it registers `ctx.tool.hook("execute.after")` (and `execute.before`, only to know when a Code Mode program is running), pipes each completed call to
`ctx-optimize hook post-tool|pre-tool --host opencode`, and applies the reply. It fails open: a missing binary, a crash, a timeout (15 s)
or a bad reply leaves OpenCode's own result untouched. Override the binary with `CTX_OPTIMIZE_BIN`.

| | OpenCode v2 |
|---|---|
| Input compression | **Yes**, every completed tool call with text-only content (`shell`, `read`, `glob`, `grep`, `webfetch`, MCP tools): the plugin replaces `result.content` (what the model sees) with the same preview and artifact as every other host; the structured `output`/`metadata` stay as OpenCode stored them |
| Failing command | OpenCode reports a non-zero exit as a **completed** call; the real `exit_code` is passed on, the error lines are kept and the preview prints `exit status: N`. A tool that throws (`status: "error"`) is never touched |
| Image shrink (ADR 55) / OCR card (ADR 56) | **Yes**, done after the read: the plugin asks `hook pre-tool --host opencode` what to hand the model, reads that copy itself and substitutes it into the result (a smaller image replaces the `data:` item; an OCR card replaces the picture with text). OpenCode's own resize runs after our hook. The input path is deliberately not rewritten (see below) |
| Subagent routing | `ctx-optimize delegate opencode on|off|status|models` writes managed `ctx-*.md` agents ([delegate.md](delegate.md)) |
| Metrics | the same `compress.ndjson` rows, `host: "opencode"`, so `usage`, `status` and the dashboard show it with no OpenCode-specific code |
| Skills / instructions | OpenCode reads `~/.claude/skills` and AGENTS.md natively; there is no session-check hook |

**Which results are replaced (allowlist).** Only `shell`, `read`, `glob`, `grep`, `webfetch` and MCP tools. `skill`, `subagent`, `question`, `todo`, `edit`, `write` and every other tool pass through whole, because a skill's instructions or a subagent's report must not be head/tail elided. The plugin filters and the binary enforces the same list (reason `tool-not-allowed`). **How an MCP tool is recognised:** the OpenCode 2.3.0 `execute.after` event carries only `tool, sessionID, agent, messageID, id, input, status, result` (no `info`, no `codemode`; newer builds add both and are honoured too). A namespace alone proves nothing: OpenCode also registers non-MCP namespaces (`browser`, `browser.*`, `console`'s watch) and third-party plugin tools. So the plugin reads, lazily at call time (MCP servers connect after startup; one shared in-flight read, at most once a second for names still unknown), the configured MCP server names from `ctx.mcp.list()` and the tool's namespace from `ctx.tool.list()`, and treats a tool as MCP only when its namespace is a configured server (OpenCode rewrites characters outside `[A-Za-z0-9_-]` in the server name to `_`), plus the two built-in `opencode_list_mcp_resources` / `opencode_read_mcp_resource` tools. Anything unproven, or a missing list, is left alone. MCP rows are recorded with `tool: "mcp"`.

**Platform limitations (documented, not worked around):**
- Only the **v2** plugin API (`{ id, setup(ctx) }`) is supported; **a 1.x runtime is refused, not supported.** The 1.x object form (`tool.execute.after` in a returned hooks object, the `@opencode-ai/plugin` 1.17.x types) is not used by the v2.3.0 binary (the string is absent from it). `install --opencode --compress` and `config input-compress on` run `opencode --version` (3 s cap each, the whole process group killed at the cap, so a background child cannot stretch it) on what `exec.LookPath` resolves (a relative PATH entry is never executed) and on `~/.opencode/bin/opencode`, and use the HIGHEST major (a Homebrew 1.x that shadows the installer's v2 does not block the install); a machine whose highest major is below 2 writes nothing and prints "OpenCode 1.x is a 1.x runtime … not installed". With no binary or no readable version (a config directory alone) the plugin is installed. The plugin also does nothing if `ctx.tool.hook` is absent. Note `~/.config/opencode/node_modules/@opencode-ai/plugin` is only the type package for the plugins you write and says nothing about the runtime.
- The version probe reads at most 4 KB of the binary's stdout (a chatty binary is killed at once and counts as no version) and the refusal message shows only the first line, capped. If the version cannot be read at all (timeout, failure, nothing printed), the plugin is **installed with a warning** ("could not read the version of ...") rather than refused: it does nothing on a 1.x runtime. The plugin itself fails open too: each registry read it makes to recognise MCP tools (`ctx.mcp.list()`, `ctx.tool.list()`) is raced against a 2 s timeout, a read that never settles leaves that MCP result alone, and a later call retries.
- No hook sees a result before OpenCode has produced it. What OpenCode truncates or spills itself (a shell command's own output cap and `fullOutputPath`) is upstream of us; the preview is of what OpenCode kept.
- A background shell command returns a notice, not its output (`status: "running"`, `shellID`): left alone and recorded as `not-final`. The final output arrives later as a message the `execute.after` hook never sees, so it is **not** compressed.
- **Code Mode is the default route for MCP tools in OpenCode** (the model writes a program inside the `execute` tool). The program's inner calls fire the same hook in the same shape with no flag, and the program reads their result, so the plugin leaves a call alone while an `execute` call of the same message is in flight, unless the tool is registered `codemode: false` (a program cannot reach those, so a parallel direct call in that message is compressed; a tool the registry cannot place is left alone). Known gap: a `codemode: true` tool that the model calls directly in the same message as a program cannot be told from the program's inner call and stays uncompressed by design (not observed on 2.3.0, where such tools are reachable only from programs). An event without session or message ids cannot be tracked and is treated as a direct call. A program that is aborted never fires its own `execute.after`, so the tracking entry is dropped when the session moves on to another message, and after 15 minutes in any case, and the `execute` result itself is not on the allowlist. A server configured with `"codemode": false` is offered as direct tools and is compressed. Verified on a real host: the direct call is compressed, a program calling an MCP tool sees all of the data.
- Results that mix text with files (other than a `read` of an image) pass through; `status: "error"` carries no result to replace.
- `audit` for `delegate opencode` reports nothing: OpenCode sessions are SQLite and the main binary has no database driver.
- OpenCode itself keeps only the **last 2000 lines** of a shell result (the rest is in its own `shell/*.out`) before the hook runs, so the saved artifact holds that tail, and the preview says so. The OCR card uses the Claude wording.
- Reading a saved artifact (`~/ctxoptimize/<repo>/artifacts/...`, outside the project): verified on a real OpenCode 2.3.0 `run` that both `ctx-optimize read-lines` (shell) and the read tool work with no `external_directory` rule set. In an interactive session with a stricter permission rule OpenCode may ask for that path; `read-lines` stays the first choice in the preview.
- Verified on a real OpenCode v2.3.0 session (klark `ctx-optimize0test`, free local model, 19 of 19 checks: shell, failing command, image, artifact reads, MCP direct and Code Mode, binary missing, bad config, tool error). Evidence: ADR 2026-12-06-opencode-host section 5 and `e2e/results/opencode-2026-12-06-55895.md`. Re-run: `KLARK_SESSION=ctx-optimize0test MODEL=<provider/model> bash e2e/opencode/run.sh`.

**Install, defaults, examples (OpenCode).**
```sh
ctx-optimize config input-compress on        # text + image; writes <config>/plugins/ctx-optimize.js when OpenCode is found
ctx-optimize install --opencode --compress   # the same, by hand (and the skill into ~/.claude/skills, which OpenCode reads)
ctx-optimize config input-compress audit on  # optional: the compress.ndjson rows (host "opencode") behind usage --compress
CTX_OPTIMIZE_BIN=/path/to/ctx-optimize       # optional: which binary the plugin calls (default: ctx-optimize on PATH)
ctx-optimize config input-compress off       # plugin stays as a pass-through (reason "disabled"); uninstall removes it
```
Defaults: compression and audit are **off** until you turn them on; the plugin is only written when `hooks` is `ALL` (`config hooks`) and OpenCode
is found (config directory present or the binary on PATH or in `~/.opencode/bin`); an existing install (older versions had no OpenCode support) needs no
migration, just run `config input-compress on` again to add the plugin. The thresholds are the shared `input-compress` keys (lines, bytes, max-lines, ...).

## Extension points

`hook user-prompt` is the existing per-prompt store pointer (`hook-context`). `hook pre-tool` is the image hook above and does
nothing for any other tool.

## Global instructions

`install` already writes the one short always-on rule to `~/.claude/CLAUDE.md` / `~/.codex/AGENTS.md`; it now also tells the
agent that a result starting with `Original: <path>` is a preview and to recover lines with `read-lines`. The portable skill stays
one skill; the detail is in its `references/compress.md`, read on demand.

## AGY / Google Antigravity CLI (ADR 2026-12-07-agy-host): EXPERIMENTAL

`config input-compress on` (or `install --agy --compress`) adds ONE owner entry, `"ctx-optimize"`, to `~/.gemini/config/hooks.json` when `agy` is on PATH or `~/.gemini/antigravity-cli` exists (hooks = ALL; a bare `~/.gemini` is the Gemini CLI's). A `"ctx-optimize"` entry whose commands are not ours is left alone, and a `hooks.json` that is not a JSON object is never written (`uninstall` warns and carries on). Other owners are untouched, a second run changes nothing, and `uninstall` puts your file back byte for byte (the copy kept beside it, `hooks.json.ctx-optimize-before`, is removed). If you edited the file since, only our key is removed. Verified on agy 1.6.2 against a fake model (`e2e/agy/run.sh`, 47/47).

- **Text compression.** `PostToolUse` on `run_command` and `read_file` (and the older tool names) → `hook post-tool --host agy`, replacing the result through `overwriteResult`. agy itself cuts a long result to about 10 KB and keeps the whole output in its brain directory; the preview is made from the whole output, and **savings are counted against agy's cut text**. A preview that would not be smaller is dropped.
- **Image shrink: off by default.** `config input-compress agy-image on` (machine only; the image switch must also be on) adds a `PreToolUse` entry that reads a copy whose long edge is `image-max-edge` (1024) instead. agy already downscales to 2000 px. **No token saving has been measured**: Google documents a per-image token budget set by `media_resolution`, so Gemini models are not expected to pay less.
  **agy checks permission rules against the rewritten path**, so a `deny` on the original would not stop the copy. The lane therefore stays off if any config scope has a deny or ask rule that could concern reading, a config cannot be read or parsed, `toolPermission` is `strict`, a running agy's command line has any flag outside a short list of harmless ones (`--settings` and `--gemini_dir` among them) or cannot be read for certain (a path with spaces), or the file (symlinks resolved) is outside the workspace. Rules pushed by an organisation from the cloud, or added by a plugin, cannot be seen: do not switch this on if you rely on those.
- **Large-read gate: off by default.** `config shunt on` adds `run_command` to the `PreToolUse` entry: the first whole read (or `cat`) of a large file is denied with a pointer to `ctx-scout`; a repeat, a ranged read and a worker's own read are allowed. No `ctx-scout` (`delegate agy on`) means nothing is denied. `read_file` returns at most 800 lines and compression cuts that further, so the gate matters mostly with compression off.
- **Delegation:** `delegate agy on` (see [delegate.md](delegate.md)). Routing is proven, answer quality and cost are not.
- **Scripts (`run_workflow`).** A workflow script may read tool results itself (`call_tool`, not enabled in any setup we could drive, so never observed) and the hook payload says nothing about it. Once a conversation starts a workflow that names `call_tool`, or runs one from a file, its results are left whole and its calls are not denied (row reason `script-internal`).
- **Instructions:** agy loads `AGENTS.md` and `GEMINI.md` (home and workspace), so `init`'s block reaches it. No session hook.
- **Not exercised:** Google-login runs, the interactive TUI, older agy versions.

## Plugin / git distribution

Claude Code can load hooks from a plugin (`.claude-plugin/plugin.json` + `hooks/hooks.json`, shipped through a git
marketplace with `version` and `sha` pins) and Devin has `plugins install`. Either would still need the `ctx-optimize`
binary on `PATH`, and the private-repository credential flow is not described in the reference we read, so the npm /
GitHub-release binary remains the one distribution. We will revisit when a team needs a one-command private install.
