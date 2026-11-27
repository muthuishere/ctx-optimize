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
L1 Command wrapper (Devin + Claude, all exits): `ctx-optimize run -- <cmd>` runs the command in its own process, saves the full output as an artifact, prints the preview + read-lines hint, and exits with the command's own status. Failing builds get compressed too. Delivery: (a) Devin/Claude PreToolUse rewrite only if the host accepts updatedInput WITHOUT auto-approving (spike: Devin's PreToolUse contract; the Claude 'allow' problem from #36 must not come back), wrapping only simple commands (no cd/export/set -e/exit); (b) otherwise the skill + SessionStart pointer tell the agent to prefix noisy commands (builds, tests, logs, find, git log). Measure how often the agent actually uses it (the #33 lesson: hints are weak, so (a) is preferred).
L2 Read/search compression: `ctx-optimize read <file> [--lines a:b]` and `ctx-optimize grep` that return outline/preview + hint for big files instead of the whole file, using the existing graph (card/outline) for code. Skill steers Devin to it; Claude additionally via PostToolUse on Read where replacement works (spike).
L3 Agent-input compression: `ctx-optimize compress --file <paste>` / a UserPromptSubmit hook that detects a large pasted block, saves it as an artifact and replaces it with a preview + hint (spike per host: can UserPromptSubmit rewrite the prompt, or only add context?).
L4 Subagent offload (no LLM in our binary): the host's own subagent (Devin subagent / Claude Task) or the external `delegate` worker reads the full artifact and returns a short answer; our part is the artifact + a fixed instruction. Optional judge: jevx (installed globally) as a companion-side, user-configured check "is this preview enough?", downgrade-only, same rule as ToolNexus: never in the main binary.
L5 History (later, Claude only): a local proxy via ANTHROPIC_BASE_URL that swaps old large tool_result blocks for their previews, deterministic so the prompt cache prefix stays byte-stable (#35). Devin's model endpoint is not ours to proxy. Needs its own ADR: it is a network-serving component.

## How we show it
- e2e harness gets a `compress` matrix per host: same task list (noisy build, failing test log, big file read, big grep, pasted log), measured with and without each lane: bytes the model received (from the host transcript/our artifact log), turns, task verified (delegate verify where code changes), wall time.
- ADR 48 part B analytics (bytes in/out per event, recoveries) moves up: it is the "show" for real sessions, not just the harness.
- Result table per host in e2e/results and a short report.

## Order
1. Spike Devin's PreToolUse/UserPromptSubmit contracts (can it rewrite input? does it auto-approve?) — $0, Devin Free.
2. L1 `ctx-optimize run` + Devin delivery, harness matrix, analytics record.
3. L2 read/grep for Devin.
4. Same lanes on Claude Code (plus Read replacement spike).
5. L3 paste compression; L4 subagent/jevx; L5 proxy ADR last.

## Open questions for the owner
1. OK to add `ctx-optimize run` / `read` / `grep` verbs to the main binary (deterministic, no network)?
2. jevx as an optional companion-side judge: install globally and wire like ToolNexus?
3. L5 proxy: worth an ADR now or after L1-L3 numbers?
