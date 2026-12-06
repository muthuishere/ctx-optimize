# Output delegation via native subagents: plan and spikes (DRAFT, 2026-11-28)

Status: PLAN ONLY. Nothing is to be built until the owner agrees ("we are not doing anything yet"). Supersedes parts of #27's constraints (no native subagent, no decision model), so it needs an ADR and owner sign-off.

## Where we stand
- Built (local main): `ctxo delegate status | run --task-file F [--resume ID] | cancel`. It runs a ToolNexus worker loop on a user-configured model (free OpenRouter models are fine) with a shell allowlist, budgets and workspace bounds. `delegate verify` checks Go/Node/Python results. Reports pass through compression.
- **The problem is discovery.** Parent agents almost never reach for it: #33 had 0/30 runs reach `delegate run` with a skill (2/30 loaded the skill). A skill plus a CLI is far from how models hand off work.
- **When to delegate** is undecided. #27 forbade a decision model and self-confidence prediction.
- **No cost/quality evidence** (#34 never ran).

## How the hosts do it today (evidence)
- **Claude Code** (claudekb, decompiled 2.1.325 bundle, proven unless noted):
  - Native subagents in ~/.claude/agents/<name>.md. Frontmatter (zod Lue): description, tools, disallowedTools, model (haiku/sonnet/opus/fable/full ID/inherit), effort, permissionMode, mcpServers, hooks, maxTurns, skills, memory, background, isolation, and more.
  - **No per-agent endpoint**: the model resolves against the session's provider, so a native Claude agent can't run on OpenRouter. Model order: CLAUDE_CODE_SUBAGENT_MODEL env > frontmatter > inherit.
  - **Our Pre/PostToolUse hooks DO fire inside subagents** (shared session hook registry; payload has agent_id), so compression and image shrink work there.
  - Only the subagent's final message returns to the parent.
  - **The delegation policy is the Agent tool's own prompt (RSn), and it leans hard AGAINST spawning:** "A fresh agent costs more than it looks... Do the work yourself when it is a handful of tool calls... When in doubt, don't spawn." No router or classifier decides delegation. This explains the 0/30: our description has to give a concrete, positive trigger that outweighs it.
  - Side models: an auto-mode permission classifier (Sonnet-class by default), a subagent_config_classifier (judges whether the USER's config pushes delegation: a config that does is detected), titles, suggestions. Compaction runs on the main model.
- **Devin 3000.15.14:** native subagents (devinfinder, evidence/subagent-tools.json and docs.devin.ai/cli/subagents.md):
  - ~/.config/devin/agents/<name>.md, or .devin/agents/ and .agents/agents/
  - YAML name/description/model/allowed-tools/max-nesting
  - tools run_subagent(title, task, profile, is_background, resume) and read_subagent
  - per-agent model pin; no OpenRouter or custom endpoint established
  - hooks inside children unproven
- **How Devin decides when to delegate:** a WRITTEN POLICY in the run_subagent tool description, not a classifier:
  - spawn for multi-step, self-contained work and broad uncertain searches
  - skip known files, direct read/grep, a few files, single commands
  - parallelize disjoint work; foreground if the answer is needed now, background otherwise

  Its "adaptive" model router is server-side (AssignModel RPC) and unrecoverable. JudgeToolCall is a safety judge, not delegation.
- **askx** (~/muthu/gitworkspace/askx, local and private): a thin completion CLI on ToolNexus with --with-tools (fundamental tools, MCP, skills), named profiles, bounded loops, explicit permissions, its own auditor, and resume. Its owner brief says "later, CTX Suite will call ASKX for delegated generation". A library is planned (asked the askx agent for its API/status).

## Side finding with big potential (Claude only, needs its own ADR)
claudekb proved a mod's **http.fetch** hook sees and can REWRITE the outgoing Messages API request body (url/method/headers/body), deny it, or fabricate a response. That is the one place where old images, or old big tool results, could be replaced in HISTORY before each request (for example an image becomes its OCR text after the model has seen it once). Today Claude only does this itself at compaction (stripMedia gives "[image]"). Risks: prompt-cache breaks on every rewrite, it lies to the transcript, and it's a sensitive hook. Spike S6 if the owner wants it.

## Proposed design (for discussion)
1. **One native "ctx-worker" agent per host**, installed globally by `ctxo install` (and removed cleanly):
   - ~/.claude/agents/ctx-worker.md and ~/.config/devin/agents/ctx-worker.md
   - The DESCRIPTION carries the delegation policy, adapted from Devin's own: "Use for self-contained, multi-step implementation, test-fix loops and refactors with clear acceptance criteria. Do not use for single-file reads, one command, or questions."
   - That gives native discoverability on both hosts.
2. **The worker's body runs OUR loop, not the host's model.** Its system prompt makes it call `ctxo delegate run` with the task plus acceptance criteria, then `ctxo delegate verify`, then return a compact report. The heavy work runs on the cheap or free model through ToolNexus (or the askx library once it exists). The native agent itself pins the cheapest host model (haiku / swe-2-flash) since it only orchestrates.
3. **The worker engine:** reuse the askx library if its API fits (profiles, tools, permissions, audit, resume); otherwise keep ctx-optimize's own ToolNexus loop. No duplicate engine.
4. **The decision:** start with the written policy (zero cost). Add an optional jevx/askx yes-no judge ONLY if spike S4 shows the policy picks wrong often enough to matter.
5. Verification stays independent (delegate verify plus the parent's own check). Worker self-report is never proof.

## Spikes (in order; real-host runs only in klark session ctx-optimize0test)
- **S1, native uptake (Claude, then Devin).** Install ctx-worker as a plain agent (no ctxo call yet) and repeat #33's protocol (n=30 positive, 20 negative controls). How often does the parent delegate unprompted, and does it delegate the RIGHT tasks? Compare against the skill baseline (0/30). Cost: haiku about $0.20, Devin free.
- **S2, hooks and context inside subagents.** Do our PostToolUse/PreToolUse hooks fire inside a Claude/Devin subagent? What exactly returns to the parent (size)? Can the parent resume the same worker?
- **S3, worker engine A/B/C** on 3 fixtures (Go/Node/Python bug plus existing tests):
  - A: parent alone (control)
  - B: native ctx-worker on the cheap host model
  - C: native ctx-worker calling `ctxo delegate run` with a free OpenRouter model plus verify

  Measure verified success, parent context used, premium tokens, worker cost, wall time. Feeds #34 without paid models.
- **S4, decision quality.** Run 40 mixed tasks (should-delegate vs should-not, labelled up front) through policy-only vs policy plus a jevx/askx judge. Measure precision/recall of the delegate decision and the judge's cost.
- **S5, askx library fit.** askx replied 2026-11-28: `import "github.com/muthuishere/askx"`, `askx.Ask(ctx, askx.Request{...}) (*askx.Result, error)`, commit 80a54a3 on main, no tag yet (v0.1.0 planned).
  - **Covers:** the full ToolNexus tool loop across OpenAI/Anthropic/Ollama/ACP (devin/opencode) and CLI adapters (claude/devin/...); profiles (profiles.yaml, ${VAR}); a permission policy (bash allow/deny, workdir confinement with realpath/symlink/hardlink checks, destructive deny-list, typed ErrPolicyDenied); JSON Schema output with repair; a JSONL audit; sessions and resume; MCP and skills. Concurrent-safe.
  - **Deps:** toolnexus/golang v0.30.0, jsonschema-go, go-toml, yaml.v3. CGO_ENABLED=0 verified on darwin/linux/windows.
  - **Doesn't cover:** independent verification (ours: delegate verify), OS sandboxing, token/cost budgets (askx #9), streaming (#5), profile fallback (#3, in progress).
  - **Fit:** strong. It could replace ctx-optimize's own worker loop. We keep verify and budgets (until askx #9). Wait for the v0.1.0 tag before pinning.

- **S6 (optional), history rewrite through a Claude mod's http.fetch.** Replace an image older than N turns with OCR text, or a big old tool result with its preview. Measure tokens and the cache-hit loss. Claude only.

## Pass lines (proposed 2026-11-28; coordinator Fable, workers Sonnet, every run passes --model)
- S1: at least 15/30 positive tasks delegated unprompted (baseline 0/30) and at most 2/20 controls delegated.
- S2: compress.ndjson has a row carrying agent_id from inside a subagent, on Claude 2.1.332 and on Devin. (Today this is read from the 2.1.325 bundle, not measured on a host.)
- S3: arm C verified success no lower than arm A, with at least 50% fewer parent tokens.
- S4: add a judge only if the policy's precision or recall is under 0.8.
- S5: task ci green and binary growth under 2 MB; blocked until askx tags v0.1.0.
- S6: net billed input tokens down at least 20% after the prompt-cache loss.

## Owner decision 2026-11-29
"we need jevx and askx": the "no decision model" constraint of #27 is lifted for jevx (yes/no decisions) and askx is the worker/subagent engine. askx facts re-checked the same day with its agent: tag v0.1.0 is public and now has budgets, streaming and fallback; askx "subagents" are SKILL.md skills per annotated profile ('askx install --subagents'), NOT native host agents; host uptake of those skills is not measured; askx has bash allow/deny and deny_commands but no shell allowlist; askx does not use jevx and will not. Spike S5 started on branch spike/askx-engine (spike.md in openspec/changes/2026-11-29-askx-engine).

## Owner decision 2026-11-29 (later the same day): native agents first
"we will use native agents and then add askx or whatever later". Order of work: (1) native ctx-worker agent per host, doing the work on the host's cheap model; (2) the engine behind it stays pluggable so askx or another worker can be added later; (3) the stdio MCP route is parked unless the native agent fails its uptake pass line. Devin evidence supports this: native profiles get their own system message, MCP tools sit behind mcp_list_tools.

Owner, same day: "we can put globally and all": the ctx-worker agent is installed GLOBALLY by 'ctx-optimize install' (~/.claude/agents/ctx-worker.md, ~/.config/devin/agents/ctx-worker.md), removed cleanly by uninstall, and governed by the output_delegation / all switches. A per-project variant is optional, later.

## Trigger design (2026-11-29, owner: "the idea is invoking a subagent when a big file write is needed")
Constraint: a PreToolUse hook on Write is TOO LATE, the model has already spent the output tokens producing the file content by the time the tool call exists. The trigger has to land before generation. Candidate arms for the #35 suite, to run on the write-heavy tier after the real-log study:
- N2: native ctx-worker agent whose description says "Use proactively for creating or rewriting multiple files ..." (description only).
- H1: UserPromptSubmit hook, deterministic rule on the prompt (create/scaffold/generate/port/write tests/docs + multi-file cues) injects one line naming the agent ("use the ctx-worker agent for the file writing; pass spec, paths, acceptance checks"). Naming the agent matters: Claude's stricter text allows spawning when an agent type is named, and Devin's base prompt forbids subagents "unless the user explicitly asks".
- H2: same hook, decision by jevx yes/no (owner allowed jevx) instead of the rule; called by the hook only when the user configured it.
- H3: PostToolUse on the first Write/Edit above N lines injects "delegate the remaining files to ctx-worker" (saves the rest of a multi-file job even when H1 missed).
Measure per arm: delegated on write-heavy / not delegated on small tasks, verified success, output tokens moved off the premium model, total cost vs arm 0.

## Owner decisions needed before any build
1. Lift #27's "no native subagent" and "no decision model" constraints (yes/no).
2. Spike order and budget (proposal: S1 and S2 first, under $1 of haiku, Devin free).
3. askx library reuse once its API is known.
