# ctx-optimize handover — 2026-11-27 (supersedes the 2026-11-26 file)

## UPDATE evening 2026-11-27
- Local main = dce57f9 (nothing pushed). Since fb47fd6: smart-preview perf, ADR 53 error context + 100-line budget + IDF, spike findings for all-tools and images (e2e/images/run.sh), ADR 55 image shrink (c251605), ADR 54 compress all tools (dce57f9, conflicts resolved by hand). task ci green. No worktrees left.
- Open: Devin runs BOTH ~/.claude/settings.json and its own config.json hooks, so installing on both doubles the work and stats rows (no dedupe yet); Claude Grep not exercised live; image copies not in status/--purge or stats; ADR 52 install design still to discuss; issue #37.

## UPDATE later on 2026-11-27
- Local main = fb47fd6. Merged since 4763ac2: test/51-edge-cases (review GO), feat/smart-preview (ADR 51, review GO), feat/session-stats (5 review rounds; command head = fixed known-tools list or 'other'; final review GO). task ci green. Nothing pushed. All three agents stopped.
- Open: smart-preview follow-ups (52 MB input takes 7.6 s; the keep-every-diagnostic test checks the smart candidate, not Process output). Owner to decide on the 40-diagnostic cap.
- Issue #37 filed: valid e2e matrix numbers + delegate verify analytics.
- Draft ADR 52 (local, uncommitted): openspec/changes/2026-11-27-compress-standalone. Owner wants to DISCUSS before anything is built. Agreed so far: skip hosts that aren't found, --purge is its own flag, ask at a terminal or read config. Part names and Devin --project still open.


Untracked on purpose: never `git add -A` (other untracked work). Everything is **local only**: nothing pushed, no PRs, no release. Push/version/release/paid runs need the owner.

## Standing rules
- No push, no PRs, no releases, no paid runs (OpenRouter free models are OK; Devin Free plan OK; Claude haiku ~$0.01/session OK).
- **Do not post to the Deemwar WhatsApp group** unless the owner says so. Report to the CEO session only: `klark msg reply --to LocalMacbookpro/deemwar-one-os/deemwar-one-os "<text>"`.
- "worktree" means **`klark worktree create --branch B --base main --label L --no-focus --trust-repository`** (not git worktree, not Agent isolation); then `klark agent start <name> --kind claude --pane <pane> -- --dangerously-skip-permissions` and `klark msg send LocalMacbookpro/muthuoss/<name> "<task>"`. Agent names: lowercase, digits, - or _.
- E2E runs inside the klark session **ctx-optimize0test** (never open Ghostty tabs via aos); `task e2e` = e2e/aos/run.sh.
- Doctrine: ADR -> owner agreement -> code; binary deterministic, no LLM; every change gets an independent read-only review before merging to LOCAL main; `task ci` green; merge --no-ff by hand; never `git add -A`; no Co-authored-by.
- Removed the global graphify git hook (moved to ~/.config/git/hooks/post-checkout.graphify-removed-20261127).

## State of local main = 4763ac2 (origin/main still 5c2559f, v0.17.0 line)
Merged locally since the last handover: #24 compress/read-lines (ADR 39), #26 hooks (40), #28 auto install (42), #25 ToolNexus models (41), #31 delegate (43), #32 verify + canary fix (44), ADR 45 delegate report through compress, ADR 46 install top-up, ADR 47 verify for Node/Python, #36 fix (ADR 49: compress from Claude's persistedOutputPath), ADR 48 e2e harness, ADR 50 S1 Devin PostToolUse compression (#51 spike), ctxo alias (4763ac2).
Issue #36 filed on GitHub (compress artifact was a partial head); fixed locally.

## Verified facts
- Claude Code PostToolUse replaces successful Bash output; payload has persistedOutputPath/persistedOutputSize for large output; PostToolUseFailure cannot be replaced. PreToolUse tee rewrite was REJECTED (auto-approve, set -e/timeout loss).
- Devin 3000.15.14: PostToolUse updatedToolOutput {success,output,error} IS honoured (older Devin ignored it), tool name exec, overflow_path = full text, session_id on every event, fires for failing commands too. Prompt rewrite (updatedPrompt), block/reason, additionalContext still ignored. Spike: openspec/changes/2026-11-27-input-compression/spike-devin-hooks.md.
- Real e2e numbers (Devin, $0): 20,000 lines 43,154 -> 576 B; 3,000-line failing loop 24,181 -> 1,927 B, full artifact + read-lines reach the middle. Claude: 17.9 KB -> 0.85 KB, 191 KB -> 3.4 KB, 289 KB -> 0.6 KB (synthetic).
- E2E harness 13/13 (compress mid+huge via real haiku, first-run/top-up at a real tty, verify go/node/python).
- Delegation: 0/30 agent runs reached delegate run unprompted (#33); delegation is user/workflow-triggered. No cost/quality numbers yet (#34 needs owner budget). OpenRouter free tool-capable models seen: google/gemma-4-31b-it:free, nvidia/nemotron-3.5-lightning:free, google/gemma-4-26b-a4b-it:free; OPENROUTER_API_KEY is in sec (`sec run OPENROUTER_API_KEY -- ...`).

## In flight (klark worktrees, all local; agents report with klark msg to LocalMacbookpro/muthuoss/ctx-optimize)
| agent | worktree / branch | task | state |
|---|---|---|---|
| compress-edge | ~/.klark/worktrees/ctx-optimize/test-51-edge-cases (test/51-edge-cases, 1838f1b) | edge tests (threshold, >64MB, empty overflow, uninstall leaves no empty hook entry), Devin overflow uid check, docs row on failing commands | working; merge after review GO |
| session-stats | .../feat-session-stats (feat/session-stats) | numbers-only compress.ndjson events, `usage --compress`, /api/usage block + dashboard panel, with/without e2e matrix (Devin then Claude) | launcher subagent was starting it (check `klark msg ls --local`) |
| smart-preview | .../feat-smart-preview (feat/smart-preview) | type-aware previews (test/compiler/list), repeat collapsing, golden tests | same |
| ctxo-alias | feat/ctxo-alias | DONE, merged 4763ac2; its pane is blocked on a prompt and can be closed (`klark workspace close`) | |
Merge procedure for each: read its report, `git merge --no-ff <branch>`, resolve CHANGELOG by hand, `task ci`, tell the agent to stop, remove the klark worktree.

## Owner-gated / open
1. Push + version for the local main chain; then close GitHub issues #24 #25 #26 #28 #29 #30 #31 #32 #33 #36 and tracking #27 (issues #34, #35 and the old backlog #19 #16 #11 #8 #7 stay open).
2. #23 program-first release (feat/program-first 2e91adc, open PR).
3. #34 paid benchmark pilot (CEO proposed Sonnet, $2 ceiling).
4. npm name `ctxo` is unclaimed (404): decide whether to reserve it (until then `npx ctxo` is a squat risk). Windows .cmd shim mangles ^ & % in args; Windows untested on a real box.
5. Owner decisions pending from ADR 50: read/grep verbs for the main binary (file/search compression), jevx as optional companion-side judge, analytics on by default (local file only) or opt-in.

## Plan: input compression (ADR 50, draft on spike/50-input-compression, merged to main as docs)
Hooks only, per session (no wrapper, no history proxy). Next in order: per-session numbers + with/without matrix (session-stats); smarter previews (smart-preview: type-aware, collapse repeats, show only changes on reruns using session_id); saved outputs indexed in the store so query/card/change-plan return exact lines (read-lines optional); file-read outline and search/MCP result compression after a replaceability spike per host; never-compress list + per-command opt-out; offline tuning via subagent/jevx; pasted-text last (no host lets a hook rewrite a prompt).

## Delegation plan (not started)
Devin first, then Claude: free OpenRouter worker via the companion (ToolNexus inside it), 3 fixtures (Go/Node/Python with a bug + existing tests), runs A (agent alone) vs B (delegate run + delegate verify), scored from disk, added to e2e as a delegate scenario; feeds #34. Open question: what "ADP" meant (ToolNexus decision API as a judge, or the main agent using the same free model).

## Honest limits
Shell allowlist is a filter not a sandbox; no OS sandbox; Python/Node verifier can be forged by a verifier-aware worker (documented); pytest/jest/TS not covered by verify; worker-written helpers named like tests can cause false incomplete; Devin cannot rewrite prompts; compression numbers so far are synthetic or harness runs, not real-session totals (session-stats fixes that).

## Useful commands
Gate `task ci`; e2e `task e2e` (needs klark session ctx-optimize0test, aos, claude, go); `klark msg ls --local`; `klark agent read <name> --lines 30`; `klark worktree list`.
