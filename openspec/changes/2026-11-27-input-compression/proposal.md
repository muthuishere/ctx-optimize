# ADR 50 (DRAFT) — input compression everywhere: Devin first, then Claude Code

Status: DRAFT plan for owner discussion, 2026-11-27. No product code until agreed. Hosts in scope: Devin first, Claude Code next. No others.

## Where we are (measured)
- Claude Code: PostToolUse replaces large successful Bash output (17.9 KB -> 0.85 KB, 191 KB -> 3.4 KB, 289 KB -> 0.6 KB; full original recoverable via read-lines, #36 fixed). Failing commands, Read/Grep/MCP results and pasted prompts are NOT compressed.
- Devin 2026.8.18: result replacement is ignored, so today Devin gets zero compression. additionalContext only adds tokens.

## The places input enters the model
1. Tool results between calls: Bash/exec (success and failure), file reads, grep/search, MCP/web results.
2. Agent input: text the user pastes or attaches, files the agent is told to read, subagent reports.
3. History: every earlier tool result is re-sent on every turn until compaction.

## Lanes (each a separate spike, measured by the e2e harness, Devin first)
L1 (dropped, owner 2026-11-27): no command wrapper. Compression happens only in hooks.
L2 Read/search compression: `ctx-optimize read <file> [--lines a:b]` and `ctx-optimize grep` that return outline/preview + hint for big files instead of the whole file, using the existing graph (card/outline) for code. Skill steers Devin to it; Claude additionally via PostToolUse on Read where replacement works (spike).
L3 Agent-input compression: `ctx-optimize compress --file <paste>` / a UserPromptSubmit hook that detects a large pasted block, saves it as an artifact and replaces it with a preview + hint (spike per host: can UserPromptSubmit rewrite the prompt, or only add context?).
L4 Subagent offload (no LLM in our binary): the host's own subagent (Devin subagent / Claude Task) or the external `delegate` worker reads the full artifact and returns a short answer; our part is the artifact + a fixed instruction. Optional judge: jevx (installed globally) as a companion-side, user-configured check "is this preview enough?", downgrade-only, same rule as ToolNexus: never in the main binary.

## Session lifecycle (no proxy; everything scoped to one agent session, built on ADR 39 compress/read-lines)
| hook | Devin | Claude Code | what we do |
|---|---|---|---|
| SessionStart | yes | yes | record session id; one fixed line: "large output comes back as a preview + read-lines" (fixed text, cache-safe) |
| UserPromptSubmit | yes | yes | big pasted block -> artifact + preview, if the host lets the hook rewrite the prompt (spike); else a pointer only |
| PreToolUse | spike | yes | nothing rewritten; spike only records what Devin's PreToolUse can do |
| PostToolUse | **yes since 3000.15.14** — shipped in spike #51 (matcher `exec`, overflow_path full text, failures too) | yes | Claude: existing compress + #36 full-output fix; extend matcher to Read/Grep/MCP if replacement works there (spike) |
| PostToolUseFailure | ? | yes (not replaceable) | spike whether either host lets a hook replace failing output |
| PreCompact / PostCompaction | yes | yes | keep the pointer alive (exists for Devin, ADR 42) |
| SessionEnd | spike | yes | write that session's numbers (events, bytes in/out, recoveries) to the analytics log; drop the session's tee/temp files |

Every hook fails open (a hook error never fails the tool call) and every number is per session, so the e2e harness and the dashboard can show "this session: N KB in, M KB to the model".

## How we show it
- e2e harness gets a `compress` matrix per host: same task list (noisy build, failing test log, big file read, big grep, pasted log), measured with and without each lane: bytes the model received (from the host transcript/our artifact log), turns, task verified (delegate verify where code changes), wall time.
- ADR 48 part B analytics (bytes in/out per event, recoveries) moves up: it is the "show" for real sessions, not just the harness.
- Result table per host in e2e/results and a short report.

## Order
1. Spike Devin's PreToolUse/UserPromptSubmit contracts (can it rewrite input? does it auto-approve?) — $0, Devin Free.
2. Devin hooks that work (from step 1) + harness matrix + analytics record.
3. L2 read/grep for Devin.
4. Same lanes on Claude Code (plus Read replacement spike).
5. L3 paste compression; L4 subagent/jevx.

## Open questions for the owner
1. OK to add `read` / `grep` verbs (L2) to the main binary (deterministic, no network)? No wrapper verb.
2. jevx as an optional companion-side judge: install globally and wire like ToolNexus?
3. (dropped) no history proxy: per-session hooks only (owner, 2026-11-27).

## Result: Devin PostToolUse compression (spike #51, devin 3000.15.14, 2026-11-27, $0)

`hook post-tool` now also handles Devin's `exec` payload: body from `overflow_path` (guarded: symlinks evaluated, regular file under `os.TempDir()/devin-overflows-*`, ≤ 64 MB, UTF-8) or from `output` minus Devin's "Output from command in shell X:" header; exit code parsed from the trailing `\n\nExit code: N`; reply in Devin's own `{success, output, error}` shape (overflow_path dropped). Anything off-shape, `success:false`, a non-empty `error`, own commands, artifact reads and already-compressed text pass through. `install --devin --compress` merges the `PostToolUse`/`exec` hook into Devin's config.json (same merge rules as the pointer hooks; `uninstall` removes it).

Real e2e (temp `--config`, fresh worktree binary, temp store):
| scenario | Devin would show | after | artifact | model saw |
|---|---|---|---|---|
| `seq 1 20000` | 43,160 B (view of 108,894 B) | 526 B | 20,000 lines; read-lines 10000 ok | quoted `Original:` + `exit status: 0` |
| 3,000-line loop, exit 1 | 27,066 B | 615 B | 3,000 lines; read-lines 1700 ok | quoted `Original:` + `exit status: 1` |

Re-run 2026-11-27 (second worker, hook stdin/stdout tee'd to disk, temp `--config` with only the PostToolUse hook):
| scenario | Devin would show | after | full (overflow_path) | artifact | read-lines |
|---|---|---|---|---|---|
| `seq 1 20000` | 43,154 B | 576 B | 108,894 B | 20,000 lines | line 10000 ok |
| 3,000 lines "build line N failed check", exit 1 | 24,181 B | 1,927 B | 85,893 B | 3,000 lines | line 1500 ok |
