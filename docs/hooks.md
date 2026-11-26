# Lifecycle hooks (opt-in)

`ctx-optimize install` keeps doing exactly what it did. Two extras are opt-in:

```
ctx-optimize install --claude --compress        # PostToolUse: compress large successful Bash results
ctx-optimize install --claude --session-check   # SessionStart: one line, only if this repo needs `up`
ctx-optimize uninstall                          # removes these and everything else we installed
```

Both merge into `~/.claude/settings.json` (your other settings and hooks are untouched, a file we cannot parse is
left alone) and are idempotent. The hooks call `ctx-optimize hook post-tool` / `hook session-start`; the logic is the
same deterministic code as `ctx-optimize compress` ([cli.md](cli.md#compress-and-read-lines--shrink-a-large-output-keep-every-byte-recoverable)).
No model is involved.

## What was verified, and the limits

Tested against real hosts on 2026-11-26. Re-verify on a new major version of either.

| | Claude Code 2.1.332 | Devin 2026.8.18 |
|---|---|---|
| Replace a Bash/exec result | **Yes, successful commands**, via `hookSpecificOutput.updatedToolOutput` in the tool's own response shape | **No** (ignored; `additionalContext` adds tokens) |
| Failing command (non-zero exit) | Delivered in full: the host fires `PostToolUseFailure`, whose output cannot be replaced | n/a |
| What `install --compress` does | installs the hook | installs nothing and says why |
| Other tools (Read, Grep, MCP) | not touched: only `Bash` is matched | not touched |

So the saving applies to large *successful* Bash output on Claude Code. A 5,000-line failing build log still reaches the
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
