# ADR 40 — opt-in lifecycle hooks through the existing installer (issue #26)

Status: ACCEPTED — owner direction 2026-11-26. Builds on ADR 39 (`compress`, issue #24). Local commits only.

## Verified host behaviour (real runs, 2026-11-26; synthetic payloads in the tests are copied from these)
| | Claude Code 2.1.332 | Devin 2026.8.18 |
|---|---|---|
| Hook config | `~/.claude/settings.json` `hooks` | `~/.config/devin/config.json` `hooks` (Claude hook format; also reads the Claude hook file) |
| PostToolUse payload | `tool_name` `Bash`, `tool_input.command`, `tool_response {stdout, stderr, interrupted, isImage, noOutputExpected}`, `tool_use_id`, `duration_ms` | `tool_name` `exec`, `tool_input.command`, `tool_response {success, output (ends "Exit code: N"), error}` |
| Replace the result | YES, successful Bash only: `hookSpecificOutput.updatedToolOutput` must be the tool's OWN object shape (a string is silently ignored; verified) | NO: `updatedToolOutput` (string and object), `decision:block`, `suppressOutput` all ignored; `additionalContext` is delivered but ADDS tokens |
| Failing command | separate `PostToolUseFailure` event (`error` = "Exit code N\n<output>"); a returned `updatedToolOutput` is ignored (verified) | n/a |
| Exit status in PostToolUse | not present: the event only fires for success, so exit 0 is implied | inside `output` text |

## Decision
- `ctx-optimize hook <event>` is the one thin adapter entry; behaviour lives in `internal/compress` (ADR 39) and the existing code.
  A hook never fails the host (a panic is recovered and unknown flags are accepted): bad payload, unknown event, storage error, interrupted/image results all end as silent success
  with the original result. Events: `post-tool`, `session-start`, `user-prompt` (= the existing `hook-context`), `pre-tool`
  (reserved no-op; no interception is promised).
- Opt-in only: `install --claude --compress` adds a `PostToolUse` entry (matcher `Bash`, timeout 30) and `--session-check` a
  `SessionStart` entry. The default `install` is byte-for-byte what it was. Merge into settings.json (every other setting and
  hook untouched, including a user's hook that shares a matcher group with ours; the file's mode is kept and user strings are not HTML-escaped, parse failure leaves the file alone), idempotent, removed by `uninstall`.
- Devin: nothing is installed for compression because it would save no tokens; `install` says so. Devin gets the global
  instructions, the skill and, via the Claude file, the SessionStart check. We do not claim savings the host does not give.
- Bypasses: every `ctx-optimize` command, a command that names an artifact path (an intentional recovery read), a result
  that already names an artifact, small output, a preview that is not smaller, image/interrupted results.
- Failing commands are NOT compressed (host cannot replace them); documented, not worked around.
- Global instructions stay minimal: the existing always-on block gains two lines (recover a preview with `read-lines`). One
  portable skill; the detail lives in `references/compress.md`, read on demand.
- SessionStart prints one line only when a repo has a committed `.ctxoptimize` config but no local store; otherwise silence.
- Distribution: a native plugin (`.claude-plugin/plugin.json` + `hooks/hooks.json`, marketplace over git, `version` pin,
  `sha` pin) is viable for Claude Code, and Devin has `plugins install`, but both need the `ctx-optimize` binary on PATH
  anyway and the private-git credential story is not documented in the reference we could read. Not adopted now; the npm /
  release binary distribution is unchanged. Revisit when a team wants one-command private install.

## Verification
End to end against real Claude Code 2.1.332 (`claude -p` with the built binary on PATH): the model received the preview and
the artifact, and recovered lines through `read-lines`. Unit tests for every pass-through case, installer merge /
idempotency / uninstall / unparseable settings, Devin refusal message. `task ci` green.
