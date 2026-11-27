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
| Other tools (Read, Grep, MCP) | not touched: only `Bash` is matched | not touched: only `exec` is matched |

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
shrunk. We do not intercept before the model and do not replace prompts you attach directly.

## Never in the way

The hook returns the original result untouched when: the output is small; the command is a `ctx-optimize` command
(including `code run`); the command names an artifact path (a deliberate recovery read); the result already names an
artifact; the result is an image or interrupted; the preview would not be smaller; the payload is not what we expect; or
saving the artifact fails. A hook error never fails the tool call. Artifacts are local (`<store>/artifacts`, owner-only,
removed after 7 days).

## Extension points

`hook user-prompt` is the existing per-prompt store pointer (`hook-context`). `hook pre-tool` exists so a host adapter can
be wired later; today it reads and discards its input. Nothing is intercepted before a model call.

## Global instructions

`install` already writes the one short always-on rule to `~/.claude/CLAUDE.md` / `~/.codex/AGENTS.md`; it now also tells the
agent that a result ending in `Original: <path>` is a preview and to recover lines with `read-lines`. The portable skill stays
one skill; the detail is in its `references/compress.md`, read on demand.

## Plugin / git distribution

Claude Code can load hooks from a plugin (`.claude-plugin/plugin.json` + `hooks/hooks.json`, shipped through a git
marketplace with `version` and `sha` pins) and Devin has `plugins install`. Either would still need the `ctx-optimize`
binary on `PATH`, and the private-repository credential flow is not described in the reference we read, so the npm /
GitHub-release binary remains the one distribution. We will revisit when a team needs a one-command private install.
