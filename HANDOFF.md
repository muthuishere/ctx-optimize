## Latest (read first): 2026-11-30 later, third host adapter merged silently

- main 56d0cd8: third host adapter (Karya) merged WITHOUT any public mention (owner: "dont say karya now"). Held-back ADR/e2e/results are in ./.local-karya (untracked). Not released: no user-visible change, next tag carries it quietly. Karya-side branch feat/hook-updated-tool-output awaits the Karya agent (quota). See memory karya-host-unannounced.
- v0.18.2 candidates, awaiting owner go: skill wording (agents change compression only when asked), one-off bypass, Devin cell T edge, empty CTX_OPTIMIZE_STORE error.

## Latest (read first): 2026-11-30, v0.18.1 released

- Tag v0.18.1 = main e36f226; GitHub ci green; npm latest 0.18.1; binary verified. Adds: `config input-compress audit on|off` (off by default), whole-store cap `config store-max-mb` (5120) + `store prune [--yes]` + automatic prune on up/add/sync (`config store-auto-prune on|off`), status hint fix.
- This machine: binary rebuilt to 0.18.1; compression text+image ON (global), audit off (default); hooks in real Claude settings and Devin config (owner asked 2026-11-30).
- No workers running. Worktrees left: evidence-journal, wrk-o.
- Open with owner: #48 assignee login; closing finished issues; wrk-o removal; output delegation parked (#27).

## Latest (read first): 2026-11-29 late, v0.18.0 released

- Tag v0.18.0 = main 0d38d70; GitHub ci green; release.yml succeeded; npm latest 0.18.0 (wrapper + 5 platform packages); downloaded binary verified.
- In it: input compression off by default behind `config input-compress [text|image] on|off [--project|--global]` (auto-installs hooks, tuning words, CLAUDE_CONFIG_DIR honoured); worktree store identity (#39); module reuse + store gc (#40 #41); docs, site, skill updated; TestPerf4K skips under CI.
- Incident: a worker test wrote hooks into the owner's real Claude settings; removed, verified equal to the 28 Nov copy; internal/testpin + e2e/lib/guard.sh prevent a repeat.
- No workers running. Worktrees left: evidence-journal (in use), wrk-o (merged, holds 3 untracked August ADR drafts; owner to decide).
- Open with owner: local ~/.local/bin/ctx-optimize is still an old dev build (rebuild = `task build` in repo; symlink points at bin/); whether to turn compression on for this machine; #48 assignee login for Shaama; closing finished issues (#24 #26 #28 #36 #39 #40 #41 ...); output delegation stays parked (#27).

## Latest (read first): all delegation workers done, 2026-11-29
- main pushed at be72ce9 with RESULTS-devin-free.md; worktree w80 removed; NO workers running. #27 has two status comments (parked, WIP). #48 = compression for Copilot CLI + opencode (unassigned; need Shaama's GitHub login + collaborator invite).
- Loose ends: saas PR #137 in CEO review -> then local test of refund feature, remove ~/.klark/worktrees/real-issues/c-H and _kit; red GitHub ci (TestPerf4K, owner yes pending); close finished issues; release tag; compression hooks not installed on this machine, ~/.local/bin/ctx-optimize stale.
- Untested idea the owner raised: PreToolUse on a subagent call that runs OUR writer and denies with "done, here is the report" (deny-and-serve), vs the proven rewrite to a thin agent that calls our writer.

## Latest (read first): new issue for Copilot CLI + opencode compression, 2026-11-29
- Created https://github.com/muthuishere/ctx-optimize/issues/48 (enhancement, UNASSIGNED). Owner wants it assigned to "shaama": not a collaborator on the repo (only muthuishere is assignable) and the GitHub login is unknown; need the exact login + collaborator invite, then: gh issue edit <n> --add-assignee <login>.

## Latest (read first): OUTPUT DELEGATION PARKED, 2026-11-29
- Owner: "its more non deterministic so we dont want to ship bad, at least we have control over input sending". Output delegation stays WIP on #27; nothing to build or install. Priority moves to the INPUT side (compression, context size).
- arms5 told to wrap up (finish current cell + rewrite probes, write RESULTS-devin-free.md, final). On its final: review, merge, ci, push, remove w80, add a short note to #27.
- Remaining loose ends: saas PR #137 in CEO review (then local test of the refund feature, remove c-H + ~/.klark/worktrees/real-issues/_kit); red GitHub ci (TestPerf4K wall-clock, owner yes pending); close finished issues; release tag.

## Latest (read first): #27 marked work in progress, 2026-11-29
- Posted the full status (what works / does not / why hard / direction / open) as a comment on GitHub #27 and retitled it "... (tracking issue, work in progress)". Public text names no private repos, no vendors' writer tools.
- Owner leaning: park output delegation as WIP. Proposed direction: opt-in for greenfield writing behind output_delegation, not an always-on rule.

## Latest (read first): testing merged work, 2026-11-29
- liveconv #558 MERGED (c6b64b1). d-R worktree removed. Worker lctest (Sonnet, klark workspace w9B, liveconv worktree branch test/445-documents-cli-check) is testing the merged documents CLI locally only; remove that worktree when it reports.
- saas #137 still in CEO's pp review; keep c-H until merged, then test the refund feature the same way (local API only; dsaas keychain session is a PROD superadmin) and remove c-H + _kit.
- arms5 (w80) still running Devin free cells + the PreToolUse rewrite probes (Devin and Claude).

## Latest (read first): CEO asked to merge the two PRs, 2026-11-29
- CEO pushed deemwar-saas PR #137 (feat/130-impl, fb67e66) and liveconv PR #558 (feat/445-impl, 624e236). Owner told me to ask the CEO to merge both to main; asked. When the CEO confirms the merges: remove worktrees ~/.klark/worktrees/real-issues/c-H and d-R, branches exp/deleg-c-H and exp/deleg-d-R, and the _kit folder (patches) if no longer needed.

## Latest (read first): arms4 merged and pushed, 2026-11-29
- main pushed with RESULTS-real-issues.md (worktree w8S removed). Private detail: marketing/evidence/real-issues-2026-11-29.md. Throwaway worktrees KEPT for the CEO under ~/.klark/worktrees/real-issues/ (c-S,c-S2,c-R,c-R2,c-R3,c-RW,c-RW2,c-H,c-FS,c-FH,d-S,d-R). Only arms5 (Devin free models, w80) still running.
- Real issue, Opus parent + Sonnet writer: CLAUDE.md rule fired 1/3, reworded 1/2, hook-injected standing rule 1/1 on Opus and 1/1 on Fable. Issue was patch-shaped (80-90% of lines in 18-26 existing files, via 54-92 Bash calls). Stock mean 4.27 USD; hook arm 3.02 (-29%), others within 10-15% noise; saving came from fewer parent turns/cache reads, not price. Fable -> Opus writer LOST 40% (7.47 vs 5.34). Blind Opus judge: practically equal, split 2-2. Devin free pair 0/2 delegated. Claude spend about 47 of 60 USD.
- Both hosts' prompts tell the model not to spawn unless asked; stronger models obey that more. Levers left: user-turn-like hook (H1x), PreToolUse rewrite of Agent/run_subagent calls, Claude http.fetch gateway for a native subagent on an outside model, deny-writes (works, costs more).

## Latest (read first): arms3 merged and pushed, 2026-11-29
- main pushed with RESULTS-arms-external.md (worktree w8Q removed). Running: arms4 (real issues), arms5 (Devin free models).
- External writer (rule line + ONE wrapper command, no native agent): Opus parent stock 0.295/run; + GLM-5.3 on opencode Go plan 0.216 list-equiv (-27% total, -38% Claude bill), 6/6 verified, parent out 6.8k -> 2.4k, 188 s vs 92 s. Opus -> Sonnet writer 0.300 = EVEN: no point. Sonnet parent + GLM: 11/12 verified, -9% total. Cheap writers write 3-5x the tokens (GLM 21.5k vs Sonnet 4.5k per task).
- Fallback sentence ("if the writer fails, write it yourself") works 4/4; without it the parent stalls.
- SAFETY GAPS before any product use: askx bash not confined (wrote outside the workdir), writer shell inherits the API key, opencode has no workdir confinement and ran --auto in the owner's REAL HOME (sessions in the real opencode db); askx v0.1.0 opencode preset broken on opencode v2.3. arms3 also ran GLM/Opus cells outside the ctx-optimize0test session (it was stopped). Not run: X2, X3, qwen, Devin writer.

## Latest (read first): arms5 started, session restarted, 2026-11-29
- Owner restarted klark session ctx-optimize0test (running). Devin paid daily quota exhausted by premium runs; owner order: FREE Devin models only, compare native agents vs askx writer on Devin.
- arms5 (w80, spike/delegation-devin-free): F0 stock, F1 native project rule, F2 native hook, F3 native global rule, F4 askx writer (opencode Go model from arms3), F5 askx->agy feasibility, then large tier. Output RESULTS-devin-free.md.
- arms3 (w8Q) and arms4 (w8S) still running; arms4 issue D on free Devin models.

## Latest (read first): arms2 merged and pushed, 2026-11-29
- main pushed with RESULTS-arms-global-describe.md. Worktree w8N removed. arms3 and arms4 still running.
- Claude: GLOBAL rule works (10/12, 0/12 neg, -24%). tool.describe mod changes the description but 0/12 delegated: dead route.
- Devin: user-level AGENTS.md is loaded, BUT a premium (sonnet-5.5) parent ignored the global rule 0/12 (the free model followed the project rule 9/12, hook 12/12). Premium R1-project and H1x never ran: Devin DAILY QUOTA exhausted after about 3 USD list (28 premium runs). Premium Devin saving NOT measured. Large tier Devin R1 only 4/24 runs (4/4 delegated).
- klark session ctx-optimize0test server was stopped by someone mid-run (server_not_running); check before any new real-host run. arms4's Devin issue may be blocked by the same Devin quota.
- Next Devin cell when quota resets: premium parent with H1x hook and with project AGENTS.md rule.

## Latest (read first): parked next-round cells (owner, 2026-11-29: "for next feature maybe")
- Cross-host writers through askx, NOT started: (1) Claude parent -> askx -> Devin as the writer on a GPT model the owner called "gpt sol" (confirm the exact model id in Devin's paid list); (2) Devin parent -> askx -> agy as the writer. askx has ACP (devin/opencode) and CLI adapters, so this is a profile config, to be confirmed. Run after arms2/arms3/arms4 report, with the same 12+12 protocol.

## Latest (read first): owner decision on writer pairing, 2026-11-29
- Writer is NEVER haiku. Pairings: Fable parent -> Opus writer, Opus parent -> Sonnet writer, or premium parent -> cheap strong external model (GLM class) via askx. arms4 and arms3 re-briefed. Saving bound is smaller with a one-tier-down writer (about 2x price gap); external GLM-class writer is where the big saving is.
- Owner: "we need to inform them upfront" (my reading: USERS are told up front, at install/enable time and in docs/skill, that output delegation is for premium parents only (Fable->Opus, Opus->Sonnet, or a strong cheap external writer), never haiku, what is delegated (multi-file writing only), and that quality is checked by the parent's review, not guaranteed equal). Goes into the ADR.
- Owner concern: no guarantee delegated output equals premium quality. Proposed pass line: blind judgment (premium judge, unlabelled diffs) finds delegated no worse than stock on real issues; rule to include mandatory parent review + narrow scope. arms4 now does a blind Opus judgment.

## Latest (read first): three workers running, 2026-11-29
- arms4 (w8S, spike/delegation-real-issues, cap 60 USD-eq Claude + 20 Devin): REAL issues picked by the CEO agent (LocalMacbookpro/deemwar-one-os/deemwar-one-os): deemwar-saas#130 on Claude with an OPUS parent, liveconv#445 on paid Devin with a premium parent; stock vs rule, throwaway klark worktrees exp/deleg-*, nothing pushed, guard rails vs prod. Public results must be anonymised (private repo A/B). When done: send the CEO the comparison + branch list; do NOT delete the exp branches.
- arms3 interim: external askx writer (haiku) 12/12 called, 0/12 negatives, 12/12 verified, 0.079 USD/run (-26% vs stock, native R1 0.085).
- arms2 interim: GLOBAL rule on Claude 10/12, 0/12 negatives, -24%; tool.describe mod proven to change descriptions on 2.1.332 (cell running).
- Model survey saved: marketing/evidence/research-cheap-writer-models-2026-11-29.md (unverified; idea: sonnet low-effort writer may beat haiku).

## Latest (read first): two workers running, 2026-11-29
- arms2 (w8N, spike/delegation-global-describe, cap 8 USD + Devin): global rule Claude/Devin, tool.describe mod, Devin global hook, Devin large tier, and since the owner BOUGHT Devin: premium-parent Devin cells so a saving is measurable (soft limit about 10 USD-equivalent).
- arms3 (w8Q, spike/delegation-external-writer, cap 10 USD): owner wants the writer callable OUTSIDE Claude (askx-style). Arms X1 rule -> askx CLI directly, X2 haiku shim agent -> askx, X3 delegate run; writers haiku and a cheap OpenRouter qwen. Output RESULTS-arms-external.md.
- Research saved: marketing/evidence/research-delegation-in-the-wild-2026-11-29.md (people use a CLAUDE.md rule; one global-file report of about -40% per PR).
- Owner view: only file writing is to be delegated; thinking stays on the big model.

## Latest (read first): worker arms2 running, 2026-11-29
- Worker arms2 (Sonnet, klark workspace w8N, branch spike/delegation-global-describe, cap 8 USD): cells G1 (rule in GLOBAL CLAUDE.md, temp CLAUDE_CONFIG_DIR), G1d (Devin user-level), T1 (tool.describe mod appending the rule to Write+Bash descriptions; claudekb says possible on 2.1.325, unmeasured). Output: RESULTS-arms-global-describe.md. On final: review, scan, merge --no-ff, task ci, push, remove w8N.
- claudekb answer on tool-definition override saved in marketing/evidence/research-planner-writer-2026-11-29.md.

## Latest (read first): arms pilot merged and pushed, 2026-11-29

- main = origin/main, includes the #35 trigger-arms pilot (docs/spikes/35-uptake/RESULTS-arms-pilot.md, arms/, raw/arms-pilot/). task ci green. Worktree w7K removed. No worker running.
- Result (Sonnet parent, haiku child): only a RULE causes delegation. R1 (one line in CLAUDE.md + agent) 11/12, -21% cost; H1x (UserPromptSubmit hook injecting the same sentence framed as a standing project rule) 10/12, -21%. Large tier R1: 14/14 delegated, 24/24 verified, -27% on write tasks (bound 48.1%). 0 false triggers anywhere.
- Dead: description only, suggestion hook, jevx judge, post-write nudge, --append-system-prompt (all 0/12). Deny-writes works but +31% cost. Haiku parent: delegation costs +30-35%, so gate on a premium parent.
- Devin: R1 9/12, H1x 12/12, no cost measurable (free model, child not separable).
- Not tested: opus/fable parents; rule wording not tuned; n=12 per cell. Spend 26.25 of 30 USD.
- NEXT (owner decision): ADR for shipping ctx-worker agent + rule (R1 on Claude, H1x hook on Devin) behind output_delegation switch, premium-parent gate. Nothing built or installed yet.

# ctx-optimize handoff — 2026-11-28 (updated before /clear)

## Latest (read first)
- **#35 output profile DONE, merged and pushed** (docs/spikes/35-uptake: REAL-LOGS.md aggregates, RESULTS-large.md, large/ tier of 12 tasks, tokens.mjs). REAL HISTORY (dense window 2026-11-02..28, list prices as the worker fetched them, not re-verified by the coordinator): output is only 18.6% of the bill, cache read+write ~80%; writing = 32% of output tokens but 6.1% of TOTAL cost; top 1% of messages are ~77% file writing; 87% of those already happen inside subagents; upper bound if every write >100 lines went to haiku = 8.9% of total cost. WRITE-HEAVY TASKS, stock: Sonnet writing = 70.7% of output / 35% of run cost, perfect-delegation bound 49.8% of run cost (net 48.1% with a haiku writer); Haiku parent: thinking 53% of output, writing 38.8%, bound net 10.3%. Nobody delegated: 0/72 large + 0/150 small. Private detail in marketing/evidence/ (gitignored). Spend 10.7 USD.
- **Config switches PROVEN on real hosts, merged and pushed.** e2e/switches/run.sh (klark, ctx-optimize0test): Claude 2.1.332 haiku 14/14 runs, Devin 3000.15.14 14/14, CLI delegate 2/2; cells A-G incl. project-wins-both-ways and mid-session flip without restart; asserted from transcripts, compress.ndjson, artifacts, image dims. Results: e2e/results/2026-11-29-switches.md. Global-config JSON booleans now load. No product bug found.
- **Owner direction (2026-11-29): thinking stays on the big model; the target is MULTI-FILE WRITING, handed to a native subagent; "so many tests, start testing".** Sonnet worker `arms` (klark workspace w7K, branch spike/delegation-arms) builds the arm kit and pilots it (6 write-heavy + 6 negative tasks, n=2, Claude sonnet parent + Devin): arms 0, N2 (proactively agent), R1 (+CLAUDE.md rule line), H1 (UserPromptSubmit deterministic), H2 (jevx decides), H3 (post-first-write nudge), A1 (append-system-prompt), W1 (deny parent writes). Cap 30 USD. Research saved (gitignored) at marketing/evidence/research-planner-writer-2026-11-29.md: no product uses a judge for the delegate decision; most let the main model decide from a description; Morph steers with one CLAUDE.md line; built-in tool descriptions cannot be overridden on Devin (Claude answer pending from claudekb, task 1fe401c5).
- **Owner hypothesis: the big output is FILE WRITES (multi-file creation); nothing else is bigger.** Sonnet worker `outprofile` (klark workspace w76, branch spike/output-token-profile) extends the #35 suite, arm 0 only: fixes the output-token measurement (arm-0 raw shows ~35 output tokens per task, clearly undercounted), splits output by category (Write / Edit / Bash / thinking / text), adds a 12-task write-heavy tier, runs haiku + sonnet + Devin, and reports the share of cost that is file writing and the upper bound delegation could save. Cap 20 USD.
- **#35 ARM 0 DONE, merged and pushed (suite at docs/spikes/35-uptake, README = one command per arm+host).** Stock Claude haiku and Devin swe-2-flash: subagent spawned 0/30 positive and 0/20 negative on BOTH; parent verified 30/30 on both; Claude 0.0043 USD and ~83k tokens per task, Devin free and ~161k. Devin base prompt says "Do not use subagents unless the user explicitly asks you to". KEY IMPLICATION: tasks this small leave nothing for delegation to save; the next arm needs BIGGER tasks (multi-file, long test-fix loops) before N can show a gain. Traps: on Devin an unquoted agent description containing ': ' silently drops the agent; Devin reads user-level agents from $XDG_CONFIG_HOME/devin/agents, not .claude/agents; Claude user-level agents cannot be mirrored in temp dirs (login is keychain-bound). Arms S/N1/N2/ND/MCP scaffolded, NOT run, waiting for the owner. Spend 0.17 USD.
- **Owner asleep from ~02:15 on 2026-11-29; coordinator stays on.** Overnight scope: review and merge e2esw (switches e2e + global-config boolean fix) only if its real-host table is green on both hosts; take the uptake worker's ARM 0 report (owner: "first understand output delegation with a test suite, later we can add everything": arm 0 only, as a re-runnable suite; S/N/MCP arms NOT to run until told). No installs on the owner's machine, no release, no new features. Early arm-0 read (partial, 17 Claude + 11 Devin positive tasks): 0 spawns on either host, all fixture tests pass. Early e2e: Claude cell A PASS; Devin cell A failed because the model never ran the command (harness, being worked). Machine load ~27: wall-clock perf tests flake.
- **askx engine spike DONE (evidence only): GO-after-askx-change.** Branch spike/askx-engine @1420899 kept, NOT merged, worktree removed; write-up openspec/changes/2026-11-29-askx-engine/spike.md on that branch. Main binary +0 B, companion +0.66 MB, 12/12 cross-builds, startup unchanged. Blockers in askx: no shell allowlist, no protected paths (.env read, .git/config modified), denial aborts the run, shell inherits env, Files misses bash writes, go directive forced to 1.27.4. Gap list sent to askx-2 as FYI. Real run: haiku, 3 fixtures x 2 engines, all verified, ~0.009 USD. Seen again: wall-clock perf test flake under load (TestMSSQLMappingPerf100Tables 56 vs 50 ms).
- **Owner: verify delegation FIRST, install nothing.** uptake worker got arm 0 (stock host, nothing of ours: how hosts delegate today and how well) to run first; arm N is judged against arm 0 on verified success, parent tokens, premium tokens, cost per verified success, wall time. No install on the owner's machine until that evidence exists and the owner says so.
- **Owner decision 2026-11-29: NATIVE AGENTS FIRST; askx or another engine later, optional.** uptake worker re-scoped: arms S (control) + N (native ctx-worker on the host's cheap model) first; MCP arms only if N fails 15/30. askxspike reduced to evidence only (map, size/startup numbers, fake-model safety, askx changes needed), no paid run, no merge. claudekb's Claude Code answer still pending.
- **Owner 2026-11-29: paid haiku/sonnet/qwen calls are fine for spikes; wants an MCP-stdio delegation route tried.** Sonnet worker `uptake` (klark workspace w5W, branch spike/delegation-uptake) runs the uptake spike on real hosts: arms skill / native ctx-worker agent / stdio MCP tool / MCP+native, 30 positive + 20 negative tasks, pass line 15/30 and at most 2/20, also measures hooks inside subagents (S1+S2 folded in). MCP server is spike code under docs/spikes/35-uptake/mcp, NOT product (binary doctrine: no MCP). Cap 15 USD. askxspike told it may do a real 3-fixture run, cap 5 USD.
- **Owner 2026-11-29: "we need jevx and askx".** Asked the askx agent via klark (LocalMacbookpro/deemwar-one-os/askx-2, agy): askx subagents = skills only (no native host agents), uptake unmeasured, no shell allowlist, v0.1.0 public. Sonnet worker `askxspike` (klark workspace w5T, branch spike/askx-engine) is running spike S5: askx as the delegate engine, measured (size, startup, safety), no host runs. Decision recorded in the native-delegation plan.md.
- **In progress: real-host e2e for the config switches** (owner: "use klark to automate, ensure properly tested"). Sonnet worker `e2esw`, klark workspace w5P, branch test/e2e-switches: builds e2e/switches/run.sh (cells A-G x Claude haiku + Devin, each run twice, asserted from transcripts/compress.ndjson, in ctx-optimize0test) and fixes the global-config boolean parse gap. Owner's standing expectation from now: a feature is not done until a klark-automated real-host run proves it.
- **DONE and pushed (see git log, 'Merge: config on/off switches'): task ci exit 0, CLI probed in a temp store. Known gap: a JSON boolean hand-typed into the GLOBAL config makes CLI verbs fail with a parse error (hooks tolerate it). Local ~/.local/bin binary not rebuilt. Original note:** config on/off switches. Owner asked for enable/disable of input compression, image compression, output delegation, and all. Sonnet worker `cfgswitch` in klark workspace w5M, branch feat/config-switches. Keys: input_compression, image_compression, output_delegation, all (on|off; global or --project; absent = on; all=off wins; hooks stay installed and pass through). Key names are the coordinator's pick; owner may rename.
- **#16 and #19 fixed, merged, PUSHED and closed: origin/main = main = 8939bdf.** task ci exit 0 on the merged tree. Both worktrees removed; branches fix/16-* and fix/19-* still exist locally. Open follow-ups: em-dashes in the card template (72 on 56 lines, wording decision); tree-sitter-cpp drops class members when #if sits in a class header (no issue yet); init still scaffolds the card under NONE. GitHub ci stays red until TestPerf4K is settled.
- **#16 merged locally: main = f235d2a (NOT pushed; origin/main = 2da37dd).** Worktree w5H removed. Corpus counts unchanged (newtonsoft 10145/24184, linux 8162/12258; judged 13.0 / 16.5). Corpora cloned at ~/ctx-golden-corpora. Found, not fixed: tree-sitter-cpp drops class members when #if sits in a class header (needs its own issue). #19: fix19 sent back for config key order + effective NONE; waiting for its report.
- **2026-11-29: owner made real bugs the priority.** #16 and #19 labelled `bug`+`priority` and commented. Sonnet workers started: `fix16` (klark workspace w5H, branch fix/16-csharp-preproc-declname) and `fix19` (w5J, branch fix/19-stable-instructions-card), both under ~/.klark/worktrees/ctx-optimize/. Brief: failing test, ADR, smallest fix, task ci + task golden, no push; they report by klark msg. Coordinator then reviews, merges --no-ff, removes the worktree. Owner: #39-#42 (worktree graph) are NOT needed now. #11 is a judged-question-set defect needing an ADR, not started. GitHub ci is red on main: TestPerf4K 619 ms vs 400 ms on the runner (internal/imgshrink/shrink_test.go:201); owner has not yet agreed to the CI-skip fix.
- **PUSHED 2026-11-28 ~23:50: origin/main = local main = 2da37dd** (owner: "as long it has value and its not corrupting do it"). Before the push, 9 docs/evidence branches were merged --no-ff (spike/28, 31, 32, 33, 34, 48, repowise, spike/architecture-explainer, marketing = npm keywords); task ci green. NOT merged: feat/program-first (product code, conflicts in CHANGELOG/instructions template/docdrift test), licensing/third-party-attribution (README conflict, July), organs/harden (already on main by patch id). No tag, no release, no issues closed yet. Saved default model set back to sonnet in ~/.claude-cys/settings.json; only the coordinating session is Fable. Lines below saying "nothing pushed" are now history.
- Re-checked 2026-11-28 22:50: ~/.local/bin/ctx-optimize IS f318842 (not c251605); hooks still not installed (0 entries in ~/.claude-cys/settings.json and ~/.config/devin/config.json). ~/.claude is a SYMLINK to ~/.claude-cys (not a hardlink). main is 102 commits ahead of origin/main (5c2559f), on this machine only. New issues #39-#42 (worktree identity, seed/cache, lifecycle, serve view) were filed by worktreegraph. Default model is now Fable: every real-host run must pin `--model haiku` (all e2e scripts already do).
- Local main still f318842; nothing pushed; nothing of ours running except the evidence-journal agent (sonnet, updates marketing/evidence/ hourly).
- Another Claude session, `worktreegraph` (parent ctx-optimize-2, worktree ~/.klark/worktrees/ctx-optimize/worktreegraph), is running issue #38 (worktree-aware graph spike). Its uncommitted spike.md: with a pinned config name, a worktree 30 commits behind served main's 7,415-node graph as "up to date", and sync in one worktree pruned 1,011 nodes the other needed. Not ours to merge; coordinate if it reports here.
- Public citations: only issues #36 (Claude 30k cutoff) and #38 (worktree spike). The pointer-first (gap 3b, 9544bd8) and Devin double-hook (fe0560b) fixes have NO public issue. File one each, or reference them in #36/#37, at push time.
- klark side (not ours): hubux fixed klark hub's mobile scroll on branch hub-mobile-scroll (b59ea4ad), waiting for the owner's real-phone check. klark is building paste-as-path.
- The owner had not yet answered the decision list below (install on machine, delegation plan, push).


Untracked on purpose (never `git add -A`). Everything is LOCAL: nothing pushed, no PRs, no release. Supersedes HANDOVER.md (older, kept for history).

## Standing rules
- **Owner 2026-11-28 late: Fable coordinates, workers are SONNET (not agy, not haiku).** Start workers with `klark agent start <name> --kind claude --pane <pane> -- --model sonnet --dangerously-skip-permissions`; always pass --model (default is Fable). The agy line below is superseded for the agent kind only; the rest of it still holds.
- **Build work goes to agy agents** in klark worktrees: `klark worktree create --workspace wF --branch B --base main --label L --no-focus --trust-repository`, then `klark agent start <name> --kind agy --pane <pane> -- --dangerously-skip-permissions`, then `klark msg send LocalMacbookpro/muthuoss/<name> "<brief>"`. Claude only coordinates: brief, check, gates (task ci, independent review), merge `--no-ff`, then `klark worktree remove --workspace <id> --trust-repository --force` straight after the merge.
- Every brief says: no push to public repos, no deploys, no secrets printed, no deletes; real-host tests ONLY in the klark session ctx-optimize0test.
- Messages to the CEO (LocalMacbookpro/deemwar-one-os/deemwar-one-os): short, done/blocked/GO only.
- Doctrine: ADR, then owner agreement, then code. task ci green. No Co-authored-by.
- klark quirk: worktree create/list may need `--workspace wF`; find ids with `klark workspace list`.
- Every experiment result goes to marketing/evidence/ (gitignored). The sonnet agent `evidence-journal` updates it hourly from sessions and commits.

## State: local main = f318842 (origin/main still on the v0.17.0 line)
Merged 2026-11-27/28, each reviewed GO and proven on real hosts in ctx-optimize0test:
- **Output compression for EVERY tool except ctx-optimize** (ADR 54): one catch-all PostToolUse `*` on Claude Code and Devin, sized from the host's saved file, per-tool replacement shapes, unknown shapes pass through.
- **Previews:**
  - ADR 51: type-aware shapes and repeat collapse
  - ADR 53: errors with 3 before / 4 after plus traces, warnings +1, IDF fills the rest; budget compress.max_lines=100
  - gap 3: JSON/NDJSON outline
  - gap 3b: the pointer (Original / read-lines / exit status) comes FIRST, with an 1,800 B budget when Claude spills an output over 30,000 chars (Claude then shows the model only ~2 KB)
- **Image shrink on reads** (ADR 55): PreToolUse rewrites file_path to a copy at compress.image_max_edge=1024 (1920x1080: 2,691 to 777 tokens). Gap 4 added status, the max_store_mb=1024 cap, per-image stats rows, and the matcher `Read|read` so Devin also shrinks with Claude-only hooks.
- gap 1: Devin double-hook guard (`--host devin`). gap 2: Claude Grep/Glob/Read proven live (Claude 2.1.332 offers only Read by default).
- session-stats: compress.ndjson, `usage --compress`, dashboard. Command names come from a fixed tool list or 'other'.
- e2e scripts: e2e/compress/{run,json_run,hint_run}.sh, e2e/images/{run,gap4}.sh.
- Hook cost: a small pass-through result takes about 5 ms CPU. A 10 MB JSON becomes 1,120 B in about 180 ms.

**Not active on the owner's machine:** no ctx-optimize hooks are installed in ~/.claude(-cys)/settings.json or ~/.config/devin/config.json, (the binary itself is current, f318842). Asked the owner whether to run `install --claude --devin --compress`; NO ANSWER YET. Known bug, not fixed: installs to ~/.claude/settings.json and ignores CLAUDE_CONFIG_DIR (harmless here: ~/.claude is a symlink to ~/.claude-cys).

## Drafts (local, uncommitted, waiting for the owner)
- **ADR 52** openspec/changes/2026-11-27-compress-standalone: install/uninstall design (ask at a terminal or read config, skip hosts not found, --purge, status). The owner wants to DISCUSS part names first.
- **ADR 56** openspec/changes/2026-11-28-os-ocr: OCR deferred by the owner ("later"). Use aos's public package `github.com/muthuishere/aos/ocr` **v0.20.0** (purego only, no cgo; macOS Vision, Windows WinRT, WSL hops to aos.exe). The real WSL run is untested and needs the owner's WSL box: `aos ocr some.png`. osascript/PowerShell were rejected (they can be blocked; Defender flagged aos for PowerShell).
- **Native delegation plan** openspec/changes/2026-11-28-native-delegation/plan.md: a ctx-worker native agent per host (~/.claude/agents, ~/.config/devin/agents) whose body calls `ctxo delegate run` plus verify. The worker engine could be the askx library (`github.com/muthuishere/askx`, askx.Ask, commit 80a54a3, no tag yet). Spikes S1-S6. **Owner decisions pending:**
  1. lift #27's "no native subagent" and "no decision model"
  2. run S1 and S2 first (under $1 of haiku)
  3. askx reuse after v0.1.0
  4. whether to do S6 (history rewrite through a Claude mod's http.fetch)

  The owner said "we are not doing anything yet".

## Key research (evidence paths)
- **Claude Code internals** (claudekb agent, ~/muthu/deemwarworkspace/decompile):
  - the Agent tool prompt says "When in doubt, don't spawn", which explains the 0/30 delegation uptake
  - hooks fire inside subagents
  - no per-agent endpoint
  - images re-sent every turn until compaction strips them
  - a mod's http.fetch can rewrite the request body
- **Devin internals** (devinfinder, ~/muthu/deemwarworkspace/decompile/devinfinder/*.md):
  - native subagents exist (run_subagent/read_subagent, ~/.config/devin/agents)
  - spawning is decided by a written policy in the tool description
  - 'adaptive' is a server-side router
  - image eviction by budgets
  - Devin's own image resize is 70% with a 1024 floor
- **klark** is building paste-as-path (pasted image becomes @<file>); not released yet. When it ships, check that Claude always uses Read for it and add Devin's image-viewer tool name to the matcher.
- The owner rejected clipboard interception for pasted images (it must not interrupt the paste).

## Open GitHub issues
- #37: real savings numbers + delegate verify analytics.
- #36 #24 #26 #28: done locally; close after a push.
- Delegation: #27 #29-#35.
- Backlog: #19 #16 #11 #8 #7.

## Owner-gated
Push + version of local main; the #23 release; the #34 paid benchmark; reserving the npm name ctxo; the decisions listed above.
