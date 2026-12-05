# ADR 2026-12-04 compress-at-source — `ctx-optimize run`, and what the per-firing record already is (issue #54)

Status: IMPLEMENTED on branch feat/54-compress-at-source (ADR written first, then measured, then built; the 2026-12-04 task brief stands in for the owner sign-off). Ships dark. Local commits only: no push, no PR, no release.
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
- `run` writes a `decision` row (host `run`, tool `run`, command head, bytes in/out, outcome, reason, artifact id, non-zero `exit`); it appears in the totals, top commands and per-session rows (session = `CLAUDE_CODE_SESSION_ID` when set). **A run row never claims a saving**: `bytes_shown` is set equal to `bytes_out`, because what the host would have shown without `run` is unknown (Claude spills a long result to ~2 KB, Devin to a ~43 KB view, a redirected command shows nothing). A first build recorded shown = full output and printed "saved 520 KB, ~133,000 tokens" for the fixture, the very misreading the issue made; the e2e below shows the real cost is about 2 KB either way. `usage --compress` instead prints a separate line, `run: N command(s), X of output -> Y printed, the full copies kept as artifacts; not counted as saved`, and `--json` gets a `run` block.
- A passthrough whose command redirects output to a file (`> f`, `>> f`, `| tee f`, `&> f`) is labelled `redirected` instead of `below-threshold`/`empty`, so a session summary says WHY nothing was compressed (the exact blind spot of the issue).
- No new verb: `usage --compress --session ID` is the per-session summary.

## Rejected
- **PreToolUse rewrite of a redirected build/test command** (`go test > log` → `run --out log -- go test`). ADR 49's NO-GO reasons are structural and still apply: `permissionDecision: allow` would auto-approve, dropping it makes the rewritten text miss users' prefix permission rules, `set -e`/`exit`/timeouts/Ctrl-C change what is captured, the shown command stops being the one the agent wrote. Parsing arbitrary shell redirects is also unsafe. Not re-spiked: nothing in the baseline above needs it.
- **PostToolUse "digest the redirect target"**: the hook could read `out.log` after `cmd > out.log` and show a digest. That adds ~1.5 KB to a result the agent chose to keep empty; it only pays if it prevents follow-up reads, which is exactly what the e2e measures for the wrapper. Not built.
- **A PreToolUse nudge** (additionalContext "use run" when a build/test command redirects to a file): not built. The instruction-block sentence already failed to change behaviour (0/12 below), and a nudge would add tokens to every matching call for an effect nobody has shown.
- Turning audit on by default: owner decision 2026-11-30.

## Limits (stated, not hidden)
- `run` only helps when the agent uses it. Adoption is measured, not assumed.
- On the exact redirect-then-small-tail path the model-visible bytes are already small; the saving available there is a fraction of a KB per call.
- Colour/TTY: merged output goes through a pipe, so a tool that colours only on a TTY prints plain text.
- Interleaving of stdout and stderr is the kernel's order on one pipe, as in `2>&1`.

## Verification

### Unit tests (internal/app/run_test.go, hermetic: TestMain pins HOME/XDG/store; stdlib only)
Exit code and signal status (7 stays 7, SIGTERM is 143, missing command 127); small output verbatim with stdout/stderr in order and no spool left behind; large failing output becomes the preview with pointer, `exit status: 1` and the failure line, `--out` holds all 601 lines, the artifact is byte-identical to it, the spool is removed; compression off is a pass-through (full output, `--out` still filled, no artifact dir created); stdin passes through (on and off); several arguments are an argv, not a shell line; **the output is on disk while the command is still running and a SIGTERM keeps it** (the test waits for 600 lines in the spool, signals, and checks 143 plus the preview); an unusable store falls back to a full pass-through; a stream over the memory limit keeps the spool and prints the tail; a bad `--out` path exits 2 without running the command; `--append`; own ctx-optimize command lines are never compressed; flags after `--` (`--help`, `--bogus`) belong to the child; audit rows only when audit is on (no command line or path in a row; `disabled` row when compression is off); the per-session `usage` summary shows the `run:` line and 0 saved; `redirectsToFile` table; the post-tool hook labels a redirected pass-through `redirected` and a plain one `below-threshold`. `go test -race -count=3` on these is clean. `task ci` green (vet, test, build, smoke).

Overhead: `run -- 'seq 1 200000'` (1.3 MB, 200,000 lines) 0.05 s three times vs 0.03-0.05 s raw (load average 84 at the time; not a benchmark).

### Real-host e2e (e2e/source/run.sh, klark session ctx-optimize0test, KLARK_SESSION exported explicitly)
Claude Code 2.1.336 (haiku) and Devin 3000.16.16 (free plan), 3 reps per cell, fresh workspace and agent per rep, the same fixture (6,010 lines / 534,356 bytes, three failing subtests), hooks on and audit on in every cell. Arm `head` = the binary built from 91fa9d7 (this branch's fork point, input-compress ON, not hooks off); arm `change` = this worktree, whose instruction block names `run`. Scenarios: `redirect` (prompt: "run go test ./... with its full output saved to test.log, then read it"), `fail` (prompt: just run the tests), and the forced variants `redirect_run` / `fail_run` (prompt gives the exact `run` command; arm change only). Every rep's answer was checked on disk (exactly case07, case21, case33): 36/36 verified. Numbers come from files: Claude = the transcript usage block (input + cache creation + cache read, summed over turns) and tool-result bytes; Devin = `final_metrics.total_prompt_tokens` of its ATIF transcript (the old note "Devin has no local transcript" is out of date: 3000.16.x writes `~/.local/share/devin/cli/transcripts`). Raw per-rep lines: e2e/results/source-2026-12-04-7316.md (the full matrix) and -50861.md (Devin forced cells re-run with the binary's absolute path); the combined summary and the last Devin cell: -52222.md. The guard reported the real config, audit log and Claude/Devin settings UNCHANGED after every run. Machine load varied (90 at one start, 5-7 at others) and is recorded per run.

Best of 3 (lowest prompt-token total) / the three values; turns = assistant messages (Claude) or steps (Devin):

| host | scenario | arm | tokens, best of 3 | all three | turns | tool-result bytes (min..max) | used run |
|---|---|---|---|---|---|---|---|
| claude | redirect | head | 151,173 | 191,554 / 151,173 / 191,039 | 5/4/5 | 283..1,411 | 0/3 |
| claude | redirect | change (steering only) | 151,489 | 151,489 / 151,559 / 152,045 | 4/4/4 | 280..1,174 | 0/3 |
| claude | redirect_run | change (told to use run) | **114,630** | 114,898 / 115,072 / 114,630 | 3/3/3 | 1,776..1,881 | 3/3 |
| claude | fail | head | 116,189 | 153,968 / 116,189 / 153,898 | 4/3/4 | 2,042..3,172 | 0/3 |
| claude | fail | change (steering only) | 154,067 | 154,242 / 154,234 / 154,067 | 4/4/4 | 1,964 | 0/3 |
| claude | fail_run | change (told to use run) | **114,524** | 114,708 / 114,524 / 114,630 | 3/3/3 | 1,717..1,862 | 3/3 |
| devin | redirect | head | 110,743 | 112,722 / 141,224 / 110,743 | 15/16/15 | 419..2,147 | 0/3 |
| devin | redirect | change (steering only) | 111,676 | 111,933 / 111,676 / 139,681 | 15/15/16 | 438..1,686 | 0/3 |
| devin | redirect_run | change (told to use run) | **82,938** | 110,730 / 82,985 / 82,938 | 15/14/14 | 1,934..2,009 | 3/3 |
| devin | fail | head | 111,731 | 114,164 / 111,731 / 114,417 | 15/15/15 | 2,353..4,604 | 0/3 |
| devin | fail | change (steering only) | 83,744 | 83,744 / 114,625 / 85,077 | 14/15/14 | 4,343..4,570 | 0/3 |
| devin | fail_run | change (told to use run) | **82,944** | 112,509 / 83,220 / 82,944 | 15/14/14 | 1,845..2,181 | 3/3 |

What it says, without rounding in our favour:
1. **Tokens follow turns, not bytes.** Every model call re-sends the whole context, so the totals jump in whole-call steps: about 38 K tokens per Claude turn (4 vs 3 turns: 151 K vs 114 K) and about 28 K per Devin step (15 vs 14: 112 K vs 83 K). Tool-result bytes are 0.3-5 KB in every cell; the 534 KB never reaches the model in any arm. The issue's "-97 %" (156 K to 4.3 K tokens) compares against a read that does not happen, and the +-11-21 % it saw is the same turn-count noise visible here between identical arms (Claude `redirect` head: 151 K, 191 K, 191 K).
2. **Steering by a sentence did not work: 0 of 12** steered reps (both hosts, both scenarios) ran `ctx-optimize run`. Without adoption the arms are identical up to noise, so no with/without delta can be claimed for the steering text. On Devin it cannot work yet in any case: its exec shell resolves `ctx-optimize` from the owner's own PATH (an older build with no `run`), which the first Claude "forced" cell exposed the same way (`unknown command "run"`, 22 KB of usage text) until the harness put the arm binary first on PATH (Claude) or gave its absolute path (Devin).
3. **When the agent does run it (told the exact command), it saves one turn**: Claude 151,173 -> 114,630 (-24 %, redirect) and 116,189 -> 114,524 (-1.4 %, fail; the head arm got lucky with a 3-turn path once, median 153,898 -> 114,630, -26 %); Devin 110,743 -> 82,938 (-25 %, redirect) and 111,731 -> 82,944 (-26 %, fail). The mechanism is visible in the transcripts: the failures are inside the digest, so there is no grep-the-log turn. n = 3 per cell and a trajectory is either N or N+1 turns, so read these as "one turn", not as a percentage with an error bar.
4. **The failing-command gap is real but small in bytes**: Claude's own spill already hands the model about 2 KB of a failing 534 KB run (head `fail`: 2,042 B), so `run` (1.7 KB) is no smaller where it matters; the benefit is the turn it removes.
5. **(b) the record**: with audit on, the real Claude run wrote `"reason":"redirected"` for the `go test > test.log; tail` commands where the 0.18.2 binary in arm head wrote `below-threshold` for the same session shape; the full-matrix binaries predate the "never claims a saving" change (they printed "saved 520 KB" for the forced run). A final one-cell re-run (Claude, fail_run, 114,626 tokens, 3 turns, used run, verified) on the shipped code prints `bytes shown 1.6 KB -> out 1.6 KB · saved 0 B` and `run: 1 command(s), 521.8 KB of output -> 1.6 KB printed, the full copies kept as artifacts; not counted as saved (the host might have shown less)`; the unit test pins that line.

### Not done / limits
No PreToolUse rewrite or nudge (rejected above); no Devin/Karya steering until a release carrying `run` is installed on the machine; `run` shows output when the command ends, not live (with compression on); `task golden` not run (extract/query/analyze untouched); no push, PR, release or deploy.
