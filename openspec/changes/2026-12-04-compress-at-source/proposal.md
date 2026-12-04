# ADR 2026-12-04 compress-at-source — `ctx-optimize run`, and what the per-firing record already is (issue #54)

Status: DRAFT written first per the change flow, then measured, then built (task brief of 2026-12-04 stands in for the owner sign-off). Local branch feat/54-compress-at-source; no push, no PR.
Builds on: 2026-11-26-recoverable-compression (ADR 39), 2026-11-27-session-stats (ADR 48 part B), 2026-11-30-audit-switch-store-cap.
Supersedes, by name: ADR 50 "L1 dropped: no command wrapper" (2026-11-27). Keeps ADR 49's rejection of PreToolUse command rewriting.

## Problem (issue #54, v0.18.2)
On a real Gson task (build + full JUnit run, ~622 KB of output) input-compress moved input tokens −11 %, +21 %, −11 %, +3 % across four paired runs. The agent redirected the test output to a log file and read only its tail, so the big output never passed through a hooked tool result. There is also no record of whether the hook fired.

## What the baseline on HEAD shows (spike 2026-12-04, binary built from this worktree, audit on)
Fixture: a Go test that prints 6,010 lines / 534,356 bytes and fails three subtests (`e2e/source/fixture`).

| what the agent's tool result is | bytes the host would show | bytes after the hook | note |
|---|---|---|---|
| `go test ./... > out.log 2>&1; tail -50 out.log` | 3,916 | 1,680 | the existing hook already compresses a redirected-then-tailed result once it is over 25 lines / 8 KB |
| same, `tail -300 out.log` | 26,166 | 1,697 | |
| `grep -n FAIL out.log` | 172 | unchanged (`below-threshold`) | |
| the whole 534 KB through `compress` | 534,356 | 1,551 | the issue's "−97 %" is this row |

Three facts follow, and the ADR is built on them rather than on the issue's framing:
1. The shrink works, but the agent that redirects never receives the 534 KB. Its model-visible cost is the 4 KB tail it asked for. "−97 %" is measured against a read that did not happen; the ±11-21 % token swings are run-to-run trajectory noise, not a failed hook. **There is no large saving available on the redirect-and-tail path itself.**
2. The path the hook cannot fix is a **failing command on Claude Code**: PostToolUseFailure output cannot be replaced (references/compress.md), so a failing `go test ./...` (the commonest noisy command) reaches the model in the host's own spill form (about 2 KB head plus a path) or, below the spill limit, in full. Only the command's own process can shrink that output before the host sees it.
3. There was a record: `compress.ndjson` has tool, bytes in/shown/out, outcome and reason per firing, and `usage --compress [--session ID]` summarises it per session. It is off by default since ADR 2026-11-30 (audit switch), which is why the issue found none. That default stays (owner's decision, 2026-11-30).

## Decision
### 1. `ctx-optimize run [--out FILE] [--append] -- <cmd> [args...]` (explicit wrapper, no rewriting)
- Runs the command, stdout and stderr merged in order into ONE stream (what a terminal user sees), the child's stdin is the caller's stdin, the environment is passed through. One argument after `--` is a shell command line (`sh -c`, `cmd /C` on Windows); several are an argv, exec'd directly.
- **The agent never loses output.** The stream is written to a spool file in the artifact directory *while the command runs*, so a kill, a timeout or an `exit` in the command leaves the partial output on disk. `--out FILE` also gets the full stream, live (this is the redirect case: `run --out test.log -- go test ./...` replaces `go test ./... > test.log 2>&1`, the file is complete either way).
- **Exit code preserved**: the child's status; killed by signal N → 128+N; could not start → 127 with one message. SIGINT/SIGTERM sent to `run` are forwarded to the child and `run` still prints what it has.
- After exit: the same decision the hooks make (`compress.Decide`, real exit status passed in, so failing output is compressed too): small output is printed verbatim; large output is saved byte for byte as the artifact and replaced by the usual preview (`Original:` + `read-lines` pointer, `exit status: N`, first/middle/last, every diagnostic line). A store failure prints the full output. Over 64 MB the spool is kept as the artifact and only its last 100 lines are printed (never read whole into memory).
- **Switch**: `run` honours `input_compression`. Off (the default) = a transparent exec: output streams straight through, `--out` still works, exit code preserved, nothing saved, nothing printed extra. So installing this release changes nothing for anyone who has not switched compression on, and the verb only acts when typed.
- ctx-optimize's own commands still bypass (`run -- ctx-optimize query …` is printed verbatim) and `run` is itself a ctx-optimize command, so the PostToolUse hook never compresses its already-compressed answer twice (existing `bypass-ctx-optimize`).

### 2. Steering, not rewriting
One sentence in the global instruction block, the usage card and the skill's compress reference: for a build/test command with long output, run it as `ctx-optimize run [--out F] -- <cmd>` instead of redirecting to a file and tailing. The e2e measures whether an agent follows it unprompted; if it does not, the ADR says so.

### 3. Per-firing record (b): what is new
Existing rows already carry tool / bytes in / shown / out / outcome / reason. Added, all behind the existing audit switch:
- `run` writes a `decision` row (host `run`, tool `run`, command head, bytes in/out, outcome, reason, artifact id, non-zero `exit`); `usage --compress` therefore counts it in totals, top commands and per-session rows (session = `CLAUDE_CODE_SESSION_ID` when set).
- A passthrough whose command redirects output to a file (`> f`, `>> f`, `| tee f`, `&> f`) is labelled `redirected` instead of `below-threshold`/`empty`, so a session summary says WHY nothing was compressed (the exact blind spot of the issue).
- No new verb: `usage --compress --session ID` is the per-session summary.

## Rejected
- **PreToolUse rewrite of a redirected build/test command** (`go test > log` → `run --out log -- go test`). ADR 49's NO-GO reasons are structural and still apply: `permissionDecision: allow` would auto-approve, dropping it makes the rewritten text miss users' prefix permission rules, `set -e`/`exit`/timeouts/Ctrl-C change what is captured, the shown command stops being the one the agent wrote. Parsing arbitrary shell redirects is also unsafe. Not re-spiked: nothing in the baseline above needs it.
- **PostToolUse "digest the redirect target"**: the hook could read `out.log` after `cmd > out.log` and show a digest. That adds ~1.5 KB to a result the agent chose to keep empty; it only pays if it prevents follow-up reads, which is exactly what the e2e measures for the wrapper. Not built.
- Turning audit on by default: owner decision 2026-11-30.

## Limits (stated, not hidden)
- `run` only helps when the agent uses it. Adoption is measured, not assumed.
- On the exact redirect-then-small-tail path the model-visible bytes are already small; the saving available there is a fraction of a KB per call.
- Colour/TTY: merged output goes through a pipe, so a tool that colours only on a TTY prints plain text.
- Interleaving of stdout and stderr is the kernel's order on one pipe, as in `2>&1`.

## Verification (filled in below after the build)
