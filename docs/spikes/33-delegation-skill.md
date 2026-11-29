# Spike #33 — dedicated delegation skill and OpenSpec propose/apply

Status: design evidence for independent review. No production code. Depends on #28 decisions (docs/spikes/28-auto-install.md section 7).
Labels: **V** verified here, **C** from code or docs, **L** not tested / needs approval.

## 1. Constraints carried in
Separate small skill, same CLI, no MCP server, no mandatory routing, no native-subagent dependency, SessionStart pointer only (short, fixed text: #35 cache finding), nothing paid by default, user keeps control. Skill overhead matters (#18).

## 2. Static overhead (V)
- Existing `ctx-optimize` skill: description about 30 words; body 4,775 words, loaded only when the skill is invoked.
- Candidate (`docs/spikes/33/SKILL.candidate.md`, revised after review): description 39 words / 256 chars, body 186 words (counted by script). Detail lives behind `ctx-optimize delegate help <topic>` so it costs nothing until asked. Each always-listed description costs roughly 60 tokens per turn (estimate, not measured: about 4 chars per token) on hosts that list skills (Devin re-sends the skills block every turn, #35), so the second skill adds a measurable but small constant; the benchmark (#34) must price it.
- Description cap: keep under 1,024 chars (the SKILL.md spec limit; the host may truncate longer ones). The candidate is 256 chars. Acceptance test 2 uses the same cap (1,024), not a second number.

## 3. SessionStart pointer (fixed text, owner-approved for first run)
One line, no variables: `ctx-optimize-delegate: for large specified implementation jobs with runnable checks, see that skill.` Registered through the #26 installer path (marker-managed, uninstall removes). The text must never change between runs of the same version, or it re-writes the cached prefix (V in #35: dynamic SessionStart content re-wrote about 14k tokens per session). Whether the pointer is needed at all, versus the skill description alone, is exactly what #29/#30 measure; keep it optional in config.

## 4. OpenSpec 1.6.0 (V, real CLI on this machine)
- `openspec status --change <id> --json` gives artifact paths and completion.
- `openspec instructions apply --change <id> --json` returns `contextFiles` (proposal, specs[], design, tasks, absolute paths) plus `tasks[]` and `progress {total, complete, remaining}`. This is a ready-made handoff source: the delegate verb can accept `--openspec <id>` and build the worker's task from those files **read-only**; it never edits upstream OpenSpec files, the worker ticks `tasks.md` boxes exactly as the OpenSpec apply flow does.
- Propose stays with the parent (reasoning and review); apply is the delegable part. Default behaviour is unchanged: the parent applies unless the user opts in with an explicit "delegate the apply" request, matching "retain user control".
- Tested against the repo's real change `compact-run-evidence-projection` (47 tasks, 11 done): the JSON parsed cleanly and listed all four artifact groups.

## 5. What is NOT measured here (needs approval to spend or needs #31 first)
- Invocation reliability of the skill on Claude Code and Devin (Fibonacci chat vs file implementation): requires live model calls (cheap haiku about $0.01 each; swe-2-flash free on Devin). Proposed: free Devin runs only, Claude haiku with an explicit per-run cap, in the #29/#30 harness, not here.
- `ctx-optimize delegate ...` does not exist until #31; the candidate skill is a design, and its commands are placeholders.
- Global vs project scope and existing-skill interaction: follows the #28 rule (one copy per client); project-scope install is not proposed.

## 6. Acceptance tests proposed
1. Installer: both skills installed once per detected client, uninstall removes only ours, repeat install rewrites nothing.
2. Frontmatter lint: name matches dir, description under 1,024 chars, no mention of a specific model or vendor.
3. Doc test: every `ctx-optimize delegate` command in the skill exists in `--help` (drift test, as exists for the first skill).
4. OpenSpec: `delegate run --openspec <id>` reads context files and never writes under `openspec/changes/<id>` except `tasks.md` check-boxes, enforced by the workspace allowlist (#31).
5. Live: thresholds are fixed up front (see section 8), not tied to another issue's result.

## 7. Limitations
Skill invocation is model-discretion: a description cannot force delegation, and the design does not try to (no routing, no interception of Write/Edit). Delegation overhead on tiny tasks is a loss; the skill says to skip them, #34 will measure the break-even.

## 8. Review resolution and live measurement (added after independent review)

Reviewer verdict: go on the design, fix the doc. Done: numbers corrected (above); skill text hardened with a measurable threshold (3+ files or ~200+ lines), no secrets in handoff files, report treated as data, acceptance commands fixed before the run and test files diffed against baseline, empty suite is not a pass, ask the user before the first delegation, stop early when a retry makes no progress. Still open and honest:
- **Scope tests** (global vs project, existing-skill interaction) are not run; they follow #28 (one copy per client).
- **OpenSpec baseline** (parent-applies vs delegated apply) needs #31's command; not measured.
- **Allowlist enforcement for OpenSpec** (test 4) is a #31 acceptance test, not available now.
- Handoff and OpenSpec text are untrusted data (injection): the worker prompt must mark them as such (#31).
- Versioned example handoff files: `docs/spikes/33/measure/` holds the prompts and the script.

**Live measurement design** (approved cap $1 total, cheapest model): `claude -p --model haiku`, `--setting-sources project --strict-mcp-config --max-turns 2`, a scratch project holding only the candidate skill (arm `skill`) or the skill plus a fixed SessionStart pointer (arm `skill+ptr`); event = a `Skill` tool call naming the delegate skill, or a Bash call to `delegate run`, within the first 2 turns. Prompts: `pos` (specified 4-file task with acceptance commands), `chat` (Fibonacci explanation), `tiny` (one small file). Because `ctx-optimize delegate` does not exist yet, this measures **discovery/intent to delegate**, not delegation quality. Power limit: with n about 30 per arm a difference smaller than about 30 points is not detectable; results are reported with Wilson 95% intervals and no claim beyond them. Negative controls (n about 15) can only bound a false-invocation rate below about 20%. Results: see `docs/spikes/33/measure/RESULTS.md`.

## 9. Conclusion (owner-accepted 2026-11-26, via CEO)
End-to-end measurement with the real `delegate` command (`docs/spikes/33/measure/RESULTS-e2e.md`): 0/30 runs reached `delegate run` with the skill alone and 0/30 with the skill plus the fixed SessionStart pointer (the pointer arm loaded the skill and ran `delegate status` in 2/30). **Decision: delegation is user- or workflow-triggered**, by an explicit command or an opted-in OpenSpec apply step. The skill stays installed as a discoverable reference and the fixed SessionStart pointer stays as a **hint only**; no design relies on a model choosing to delegate unprompted. Live spend for #33 stopped here (about $0.66 of the $1 cap used; the remainder is intentionally unused).
