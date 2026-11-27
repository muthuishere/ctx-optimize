# Lifecycle hooks (opt-in)

`ctx-optimize install` keeps doing exactly what it did. Two extras are opt-in:

```
ctx-optimize install --claude --compress        # PostToolUse: compress large successful Bash results
ctx-optimize install --devin --compress         # PostToolUse on Devin's exec tool (successful and failing commands)
ctx-optimize install --claude --session-check   # SessionStart: one line, only if this repo needs `up`
ctx-optimize uninstall                          # removes these and everything else we installed
```

Claude hooks merge into `~/.claude/settings.json`, the Devin hook into `~/.config/devin/config.json` (matcher `exec`; your other settings and hooks are untouched, a file we cannot parse is
left alone) and are idempotent. The hooks call `ctx-optimize hook post-tool` / `hook session-start`; the logic is the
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
| Other tools (Grep, MCP) | not touched: only `Bash` is matched for output | not touched: only `exec` is matched for output |
| Image reads (ADR 55, see below) | PreToolUse `updatedInput` on `Read` | PreToolUse `updatedInput` on the read tools |

Measured on Devin 3000.15.14 ($0): `seq 1 20000` — Devin would have shown 43,160 bytes (a 26 KB view of a 108,894-byte
output); after compression 526 bytes, artifact holds all 20,000 lines. A failing 3,000-line loop (exit 1): 27,066 → 615 bytes,
`exit status: 1` kept. Re-run 2026-11-27 (fresh worktree build, hook stdin/stdout captured on disk): `seq 1 20000` 43,154 → 576 bytes
(full 108,894), artifact 20,000 lines, `read-lines` line 10000 ok; 3,000 lines with longer text, exit 1: 24,181 → 1,927 bytes (full 85,893),
artifact 3,000 lines, `read-lines` line 1500 ok. Byte counts after compression include the artifact path, so they vary with the store location.

**What the preview keeps (ADR 53).** Up to 100 lines (`ctx-optimize config compress.max_lines N`, default 100; the set is audited), each verbatim with its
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

## Never in the way

The hook returns the original result untouched when: the output is small; the command is a `ctx-optimize` command
(including `code run`); the command names an artifact path (a deliberate recovery read); the result already names an
artifact; the result is an image or interrupted; the preview would not be smaller; the payload is not what we expect; or
saving the artifact fails. A hook error never fails the tool call. Artifacts are local (`<store>/artifacts`, owner-only,
removed after 7 days).

## Images the agent reads (ADR 55)

`install --claude --compress` / `--devin --compress` also install a PreToolUse hook (`ctx-optimize hook pre-tool`; Claude matcher
`Read`, Devin `read`). When the agent reads a PNG or JPEG whose long edge is over
`compress.image_max_edge` (default 1024; `ctx-optimize config compress.image_max_edge 1280`), the hook answers with
`updatedInput` pointing at a resized copy in `<store>/artifacts/images/<sha>-<edge>.png`. Verified on Claude Code 2.1.332 and Devin
3000.15.14: the host stores the copy's size, and the original file is byte-for-byte untouched. Tokens per image are about
ceil(w/28) x ceil(h/28): 1920x1080 costs about 2,691, at 1024x576 about 777.

- Nothing is auto-approved: the hook sends no `permissionDecision`, only the rewritten input.
- Passes through untouched: an image at or under the edge, GIF/WebP, a file that is missing, corrupt, over 64 MB or over 120 megapixels, a
  relative path with no `cwd`, `~/` paths, any other tool. A hook error never fails the read.
- Devin keeps its own cap (1344 px for a 1920x1080 original), so on Devin the saving is 1344 → 1024 on the long edge.
- Not possible from a hook, on either host: Claude `@file.png` (attached before any hook runs) and pasted images (no hook sees the
  bytes). Ask the agent to read the file instead of @-mentioning it. Shrinking the clipboard before paste is a klark feature, which can
  call `ctx-optimize image shrink <png>`.
- By hand: `ctx-optimize image shrink shot.png [--edge 800]` prints the path to read.
- Copies older than `compress.keep_days` (default 7) are removed when a new one is written.

## Extension points

`hook user-prompt` is the existing per-prompt store pointer (`hook-context`). `hook pre-tool` is the image hook above and does
nothing for any other tool.

## Global instructions

`install` already writes the one short always-on rule to `~/.claude/CLAUDE.md` / `~/.codex/AGENTS.md`; it now also tells the
agent that a result ending in `Original: <path>` is a preview and to recover lines with `read-lines`. The portable skill stays
one skill; the detail is in its `references/compress.md`, read on demand.

## Plugin / git distribution

Claude Code can load hooks from a plugin (`.claude-plugin/plugin.json` + `hooks/hooks.json`, shipped through a git
marketplace with `version` and `sha` pins) and Devin has `plugins install`. Either would still need the `ctx-optimize`
binary on `PATH`, and the private-repository credential flow is not described in the reference we read, so the npm /
GitHub-release binary remains the one distribution. We will revisit when a team needs a one-command private install.
