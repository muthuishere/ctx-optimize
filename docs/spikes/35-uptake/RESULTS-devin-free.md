# #35 Devin on the two FREE models: native delegation, external writer, and hook rewrites

Date 2026-11-29. Devin 3000.15.14, Claude Code 2.1.332. Owner order: Devin's paid quota is exhausted, so only free models (checked per row in sessions.db: every parent message is swe-2-1-medium, every native child message swe-2-flash-medium; no paid model ran). Protocol as RESULTS-arms-pilot.md: pilot-tasks.json, 6 write-heavy tasks x n=2 = 12, plus 6 negatives x n=2 = 12 per cell, verdict = acceptance command on the final repo + byte-compare of protected files. Output delegation is **parked** by the owner, so this is a work-in-progress record, and several cells are partial.

## Step 0: models
`devin models` lists 56 families; free (no price shown): swe-2-1-*, swe-2-*, swe-2-flash-*, plus fusion-* wrappers (excluded: they wrap a premium lead model). One-turn probes with the paid quota exhausted: swe-2-1-medium and swe-2-flash-medium both answered. **P (parent) = swe-2-1-medium, W (writer) = swe-2-flash-medium.** Two distinct free models exist, so parent and child differ here (the earlier free-pair rows used the same model for both).

## Cells (parent P; load = median 1-minute load average of the host, 12-15 here because other agents were running)
| cell | what | write-heavy delegated | negatives delegated | verified (write-heavy) | parent out tok/run | parent summed prompt tok/run | child (native) out / prompt tok per run | median wall s | status |
|---|---|---|---|---|---|---|---|---|---|
| F0 | stock | 0/12 | 0/12 | 11/12 | 7,845 | 279k | - | 232 | complete |
| F1 | native: project AGENTS.md rule + profile pinned W | **3/12** | 0/12 | 12/12 | 6,603 | 438k | 3,662 / 86k | 235 | complete |
| F2 | native: user-level rule-framed UserPromptSubmit hook (H1x) + user-level profile pinned W, nothing in the project | **5/12** | 0/12 | 11/12 | 6,231 | 512k | 8,061 / 176k | 212 | complete |
| F3 | native: user-level AGENTS.md rule + user-level profile | 1/5 | not run | 4/5 | (n=5, not comparable) | | | 196 | **PARTIAL: 5 of 24 rows** (stopped, see below) |
| F4 | external writer (no profile; rule says: write .writer-spec.md, run `askx-writer`, poll get_output, run the acceptance yourself, fall back if it fails) | 5/5 | not run | 5/5 | 9,146 (n=5) | 665k | writer: 31k prompt / 36k out (incl. reasoning) | 428 | **PARTIAL: 5 rows, tasks P1 (x2), P2 (x2), P3 (x1) only** |
F5 (agy as writer) and the large tier were not run (owner parked the work).

Reading, honestly: with a stronger free parent the uptake is low: the project rule gets 3/12, the rule-framed hook 5/12 (the earlier same-model free pair got 9/12 and 12/12). The negatives never delegate (0/12 in every complete cell), so there is no false-trigger cost. Verification does not drop when the child writes. **Parent output tokens fall only 16-21% (6.6k and 6.2k against 7.8k) and parent summed prompt tokens rise 57-83%** (the parent re-reads the child's files and runs the checks), so on this plan there is no measurable token saving, and the free models make no money move anyway. n=12 per cell, runs shared a loaded machine and a rate-limited free tier: treat differences of a few runs as noise. F3 and F4 numbers are too thin to rank; the F4 row only shows the mechanism works (5/5 delegated and verified) and that it is slow (writer 164-455 s per task, median run 428 s against about 200 s for native).

F4 writer: the owner's opencode Go plan model opencode-go/glm-5.3 through arms3's wrapper (`arms/external/opencode-writer.mjs`; askx v0.1.0's opencode preset passes flags opencode 2.3 rejects, so askx itself is not in the path). Writer usage from the wrapper log: status ok 5/5, 10-27 turns, 0 tool failures, 1-9 files each; parent rewrites of writer files: 4 edit calls in one run of 5 (the other four runs: 0). Tool errors on the Devin side: 0 in all cells.

## How Devin delegates (from the exports and sessions.db)
- Tool: `run_subagent` with arguments title, task, profile, optionally is_background. Observed: always foreground (is_background false) in the 9 native delegations, task text 1.7-4.0 k chars written by the parent (it restates paths, schema and protected files), and the call blocks until the child ends.
- What comes back: one string, `Subagent agent_id=<id> completed successfully:` followed by the child's final report, 0.4-1.1 k chars. Not the files, not the child's transcript. With `is_background: true` (see probe D) the parent instead gets `Background subagent started with agent_id=..` and is notified later (read_subagent tool or a completion notification).
- The child's model is the `model:` pinned in the profile file; there is no per-call model field in tool_input (keys seen: title, task, profile, is_background). The child chain is recorded in sessions.db `subagent_heads`; the ATIF export holds the parent only.
- Profile discovery: the profile list is a system node (`Available subagent profiles`), user-level agents under `$XDG_CONFIG_HOME/devin/agents` appear there (listed 100% of runs). The base prompt forbids subagents unless the user asks, which is why the rule line must name run_subagent and the profile, and why a hook that frames the same sentence as a standing project rule beats a plain AGENTS.md line (5/12 vs 3/12 here, 12/12 vs 9/12 on the same-model pair).
- Hooks in the child: yes. PostToolUse/PreToolUse hooks fired for the child's write calls (in delegated runs the hook log has 1-12 write rows while the parent made 0-3 write calls). But the hook payload carries only hook_event_name, tool_name, tool_input, tool_use_id, session_id, prompt_id: **no agent_id / agent_type**, so a hook cannot tell child from parent. Claude's payloads do carry both (probe C below). Whether the child inherits AGENTS.md rules was not measured.
- External writer on Devin: `exec` runs a command for 10 s idle / 30 s total, then moves it to the background and returns a shell_id; the parent must poll `get_output`. With the rule line as arms3 wrote it for Claude, the parent polled five times and the run ended with the writer unfinished; with one added sentence ("keep calling get_output on its shell_id until it prints its result, never stop or kill it") it works. Writer runs of 164-455 s sit on top of a parent that must stay alive, so 600 s run timeouts were too short for F4 (set to 1200 s).

### Difference from Claude Code
Claude's `Agent` tool takes subagent_type, an optional per-call `model`, and run_in_background; its hand-back is a text block starting `[Subagent hand-back]`; hook payloads of the child's tool calls carry agent_id and agent_type. Devin has profile + is_background only (model comes from the profile), compact `Subagent agent_id=...` result, and child hooks without any marker. Uptake: a Sonnet parent followed the project rule 11/12 and a global rule 10/12 (earlier results); the free stronger Devin parent 3/12, and a premium Devin parent 0/12 with a user-level rule. Rule following on Devin depends on the parent model far more than on where the rule sits.

## PreToolUse rewrite probes (mechanism tests, free models / minimal Claude spend)
The user prompt explicitly asks for a named subagent, so these test the rewrite, not obedience. Hooks: `arms/probes/hook-d.mjs`, `hook-c.mjs`; runners `probe-d.mjs`, `probe-c.mjs`; rows `raw/devin-free/probe-{c,d}.jsonl`.
Hook output used on both hosts: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{...the whole tool_input with changes}}}`; `permissionDecision:"deny"` + `permissionDecisionReason` for the deny variant.

**Devin (probe-a pinned to P, probe-cheap pinned to W; hook matcher run_subagent):**
| variant | runs | result (checked in sessions.db) |
|---|---|---|
| rewrite profile -> probe-cheap + marker line appended to task | 3 | hook fired 3/3; child chain ran on **swe-2-flash-medium** 3/3 although the parent asked for probe-a (P) and the export still records probe-a; marker in the child's task text 3/3; result.txt actually written 2/3 (the third child claimed it, the file was absent: a child slip); parent was told only `Subagent agent_id=.. completed successfully` plus the child report, nothing about the rewrite |
| rewrite is_background false -> true | 1 | honoured: parent received `Background subagent started with agent_id=..`, child ran on P (profile untouched, no marker), parent finished the task |
| deny with reason | 1 | no child started; parent received `Tool rejected: <reason>`, then wrote the files itself and said so in its final message |
| control without rewriting | 1 | **lost**: the free-tier rate limit hit it and the harness retried for 1,664 s, row flagged RATE LIMITED; no clean no-hook control. The bgonly run is a de-facto control for profile/model (child on P as pinned). |
Hook payload on Devin: keys hook_event_name, tool_name, tool_input, tool_use_id, session_id, prompt_id; tool_input keys title, task, profile (+ is_background when the model set it). Oddity: in the is_background run the hook logged twice for one run_subagent call in the export (not investigated).

**Claude Code (sonnet parent, temp CLAUDE_CONFIG_DIR, 4 runs, 0.18 USD total, no InputValidationError):**
| variant | runs | result |
|---|---|---|
| control | 1 | child general-purpose on sonnet-5-5, no marker |
| subagent_type -> ctx-worker (agent file pinned haiku) + marker in prompt | 2 | child ran on **claude-haiku-5-5** 2/2, child tool-call hook payloads show agent_type ctx-worker, marker reached the child 2/2, result.txt written 2/2; result event usage: sonnet ~400 out tokens, haiku 930-1,020 |
| model:'haiku' added + marker | 1 | child on haiku-5-5 (agent_type stayed general-purpose), marker reached it, result.txt written |
So the rewrite works for every field tried on both hosts. Surprising: the stream/transcript shows the model's ORIGINAL Agent input (subagent_type general-purpose, no marker) and the hand-back text carries no hint of the rewrite, so only per-model usage and the child's own messages reveal it. Claude's Agent hook payload has description, prompt, subagent_type, run_in_background (no model unless the model supplied one). run_in_background rewriting was not tested on Claude.

## Harness changes and traps
- `run.mjs`: arms F0-F4 (F1 = R1, F2 = H1x, F3 = D1 on the free pair via DEVIN_MODEL / DEVIN_CHILD_MODEL; F4 = external writer shim on PATH), row fields sub_calls (profile, bg, task/result chars), writer_calls, writer_logs, parent_writes_after_writer, tool_errors, SKIPDONE (resume), RM_TMP (delete each run dir after its row), and a retry that re-queues a run when the free tier rate-limits it. `arms/analyze-devin-free.mjs` makes the table. Rows are sanitized aggregates (arms/sanitize-rows.mjs).
- **Free-tier rate limit**: "Reached free model rate limit ... reset in N minutes" appears when about 9 Devin runs go in parallel and persists while several cells share the quota. Rows that hit it (exit 1 after 5 s, or killed mid-run) were discarded and re-run; an early batch of 9 parallel runs was thrown away. F3 and F4 were stopped at 5 rows each to give the probes quota, then the owner parked the work; they were not resumed.
- Runs that hit the 600 s timeout stay in the table (P4 timed out: both F0 runs, one F1 run, one F2 run; the repo was still checked afterwards, which is why a timed-out run can show verified).
- Devin `-p` needs stdin from /dev/null; the real `~/.local/share/devin/cli/sessions.db` is shared and was only read (never copied per run).
- Not done: F5 (agy as writer via askx), the large tier, resuming F3 (19 rows) and F4 (19 rows), a clean Devin control for probe D, Devin child rule inheritance.
- Spend: Claude 0.18 USD (probe C); Devin free models only; writer on the owner's opencode Go plan; no OpenRouter.
