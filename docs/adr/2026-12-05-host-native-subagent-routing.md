# ADR 2026-12-05: Host-Native Subagent & Model Routing (`ctx-optimize routing`)

- **Status:** Proposed (with runnable spike in `spikes/routing-2026-12-05/`)
- **Date:** 2026-12-05
- **Labels:** **V** verified on this machine · **C** from code/docs · **L** unverified / needs live trial

## 1. Context & Evidence

`ctx-optimize` already cuts token waste on **tool I/O** (`input-compress`, knowledge-graph verbs, `PreToolUse`/`PostToolUse` hooks for Claude Code and Devin CLI) and provides an external bounded worker loop (`ctx-optimize delegate`, `docs/delegate.md`).

However, auditing real local Claude CLI logs (`~/.claude/projects/**/*.jsonl`, 14-day window, 2,378 files; top 200 main + 200 subagent sessions sampled — **V**) exposed a larger unaddressed token leak in **host-native subagent delegation**:

| Surface | `claude-opus-5-5` | `claude-sonnet-5-5` | `claude-haiku-5-5` |
|---|---|---|---|
| Main sessions | 13,285 turns (8.95M out) | 10,675 turns (9.39M out) | 708 turns (0.64M out) |
| Subagents | **10,197 turns (9.67M out, 1.45B cache reads)** | 3,414 turns (2.96M out) | **47 turns** (0.09M out) |

Root causes (**V**):
1. Out of 526 `Agent` tool calls, **281 (53%) omitted `model`**, silently inheriting the main session's `opus` (`effortLevel: high`), and **102 explicitly passed `model: "opus"`**.
2. **426 of 526** spawns used generic `general-purpose`; only 1 custom agent existed in `~/.claude/agents/`.
3. `~/.claude/settings.json` did not set `CLAUDE_CODE_SUBAGENT_MODEL` or `CLAUDE_CODE_SUBAGENT_EFFORT`, and had `"advisorModel": "fable"` under `"model": "opus"` (a weaker advisor under a stronger lead).

### Research & Official Docs Basis (**C**)
- **Anthropic Engineering (*"How we built our multi-agent research system"*, Jun 2025):** Opus lead orchestrator + Sonnet subagents outperformed single-agent Opus by **90.2%** on breadth-heavy work (*"search is compression"*), while multi-agent runs burn up to **15×** tokens without explicit effort-scaling rules, 4-part delegation briefs (objective, output format, tools, boundaries), and a separate verification/citation pass. Tightly coupled coding tasks should **not** be over-parallelized.
- **2025–2026 Routing Literature (CASTER, ProgRouter, DeOrch, CadTopo):** Context-aware subtask routing saves up to **72.4%** inference cost at equal accuracy via a **Model Ladder** (cheap scout → mid-tier builder → frontier escalation only on failure).
- **Claude Code Docs (`code.claude.com/docs/en/sub-agents` & `workflows`):**
  - Subagent model precedence: per-invocation `model` > frontmatter `model:` > `CLAUDE_CODE_SUBAGENT_MODEL` > parent model.
  - `CLAUDE_CODE_SUBAGENT_MODEL_FORCE=1` (v2.1.257+) locks every subagent/teammate/workflow agent (except forks) to one model.
  - `CLAUDE_CODE_SUBAGENT_EFFORT` sets default effort for subagents independently of main session `effortLevel`.
- **`ctx-optimize` Invariants (`docs/spikes/33-delegation-skill.md`, `internal/skills/hooks_devin.go`):**
  - **Prompt cache safety (#35):** Any `SessionStart` pointer MUST be short, **fixed text** (no dynamic timestamps/paths) so it never invalidates the cached prefix (~14k tokens).
  - **Devin double-hook safety (ADR 2026-11-28):** Devin executes hooks from **both** `~/.claude/settings.json` and `~/.config/devin/config.json`. Any Devin hook must carry `--host devin` so the Claude-settings hook can step aside via `DevinHasOwnHook(...)`.
  - **Devin skill description budget (#35):** Devin resends skill descriptions every turn; keep skill descriptions ≤ 256 chars.
  - **Small-model `ctx-optimize` rule:** Smaller models (Haiku/Sonnet) skip `.ctxoptimize/` unless explicitly instructed in their own system prompt.

## 2. Decision

Add an **opt-in, explicit per-host, expandable, strictly idempotent** host-native delegation/routing subsystem to `ctx-optimize` under **`ctx-optimize delegate <host> <action>`** (non-colliding with existing worker-loop verbs `run|status|cancel|snapshot|verify`):

```bash
# Discover live models available on this machine/account (no hardcoded versions)
ctx-optimize delegate claude models

# Interactive setup: lists discovered aliases + exact IDs + custom input, writes config & applies
ctx-optimize delegate claude setup

# Declarative, idempotent install / clean uninstall / inspect / measure
ctx-optimize delegate claude on     [--config FILE] [--dry-run]
ctx-optimize delegate claude off    [--dry-run]
ctx-optimize delegate claude status [--json]
ctx-optimize delegate claude audit  [--days 14] [--json]

# Expandable to any future CLI via one HostAdapter implementation:
# ctx-optimize delegate devin|codex|copilot|opencode <models|setup|on|off|status>
```

### 2.0 Expandable `HostAdapter` Interface & Zero Hardcoded Model Versions
Every supported CLI implements a single Go interface (`HostAdapter`):
`Name()`, `Detect()`, `Capabilities()`, `DiscoverModels()`, `Apply(cfg, dryRun)`, `Remove(dryRun)`, `Status()`, `Audit(days)`.
- **No hardcoded model versions:** `DiscoverModels()` dynamically inspects each host (for Claude: stable family aliases `opus`/`sonnet`/`haiku`/`fable`/`inherit` paired with live versions seen in `~/.claude/settings.json` `modelSettings`/`availableModels` and recent `~/.claude/projects/**/*.jsonl`). Stable aliases are recommended by default so upgrades (`5.5` → `6`) require zero config edits; exact IDs and arbitrary custom model strings are always accepted.
- **Phase 1 scope:** Implement and verify the `HostAdapter` core + **Claude Code** adapter first in `spikes/delegate-hosts-2026-12-05/`, then expand to Devin and other CLIs once validated.

### 2.1 Configuration Schema (`~/ctxoptimize/config.yaml`, section `delegate_hosts`)
Everything is configurable with sensible defaults; nothing is hardcoded:

```yaml
delegate_hosts:
  claude:
    enabled: true
    subagent_model: sonnet        # stable alias or any exact model ID
    subagent_effort: medium       # low | medium | high
    force_model: false            # true => sets CLAUDE_CODE_SUBAGENT_MODEL_FORCE=1
    install_agents: true          # writes ~/.claude/agents/ctx-*.md
    install_hook: true            # fixed-text SessionStart pointer (cache-safe)
    warn_inverted_advisor: true   # warn if advisorModel is weaker than main model
    roles:
      ctx-scout:      { enabled: true, model: haiku,  effort: low,    read_only: true }
      ctx-builder:    { enabled: true, model: sonnet, effort: medium, read_only: false }
      ctx-researcher: { enabled: true, model: sonnet, effort: low,    read_only: true }
      ctx-verifier:   { enabled: true, model: sonnet, effort: high,   read_only: true }
```

### 2.2 Ownership, Idempotency & Clean Uninstall Contract

Every mutation `ctx-optimize routing on` makes MUST be **tagged, idempotent, and cleanly reversible** by `ctx-optimize routing off` without disturbing user-owned config:

1. **Managed State Ledger (`~/ctxoptimize/routing-state.json`):**
   - Records the exact `env` keys `ctx-optimize` added to `~/.claude/settings.json` **and** their pre-existing values (if any) so `off` restores prior user values or deletes only keys `ctx-optimize` introduced.
   - Records which `preferred_family_models` keys (if any) were set in `~/.config/devin/config.json` and their prior values.
2. **Managed Agent & Skill Files (`<!-- ctx-optimize:managed:routing -->`):**
   - Installed files (`~/.claude/agents/ctx-*.md`, `~/.config/devin/skills/ctx-routing/SKILL.md`) carry a fixed marker header.
   - `on` overwrites only files with that marker (refusing to clobber a user-authored file that lacks the marker unless `--force` is passed).
   - `off` deletes only files containing that marker; user agents (e.g. `deemwar-artifact.md`) are never touched.
3. **Managed Hooks (exact-command dedupe):**
   - Uses the same `installEventHookExact` / `dropOurs` pattern from `internal/skills/hooks_devin.go`:
     - Claude: `ctx-optimize hook routing-pointer` under `SessionStart`
     - Devin: `ctx-optimize hook routing-pointer --host devin` under `SessionStart`
   - Running `on` N times produces **zero** duplicate entries and **zero** file rewrites on the 2nd+ run (`changed == false`).
   - Running `off` removes only entries matching `ctx-optimize hook routing-pointer` and removes empty `hooks`/`env` containers only if `ctx-optimize` created them.
4. **Atomic Writes & Malformed-JSON Refusal:**
   - Writes via temp-file + `os.Rename` (preserving permissions).
   - Refuses to touch malformed JSON files (returns a clear parse error instead of clobbering).

### 2.3 Fixed-Text Cache-Safe Pointer & Tiered Agents
- **Fixed pointer (1 line, never varies between runs):**
  `ctx-optimize-routing: Tier0=.ctxoptimize direct | Tier1=ctx-scout(haiku)/ctx-builder(sonnet) | Tier2=parallel independent | Tier3=workflow(5+ files); 4-field brief; escalate to opus only on failure.`
- **4 Managed Claude Subagents:**
  - `ctx-scout` (`haiku`, `low`, read-only): runs `ctx-optimize` first; falls back to search; returns `file:line` briefs.
  - `ctx-builder` (`sonnet`, `medium`): runs `ctx-optimize change-plan` first; implements bounded spec + runs tests.
  - `ctx-researcher` (`sonnet`, `low`): wide→narrow search; primary sources over SEO.
  - `ctx-verifier` (`sonnet`, `high`): adversarial diff + `ctx-optimize verify` + test execution.

### 2.4 Host-Routed Lazy-Loaded Skill (No Cross-Host Bloat)
Instead of packing Claude, Devin, Codex, and future CLI instructions into one monolithic `SKILL.md`:
- `SKILL.md` is a tiny host-router (~25 lines) that detects the active CLI (`CLAUDECODE` → `claude`, `DEVIN_*` → `devin`, or user-specified host) and reads **only** `references/hosts/<host>.md`.
- `references/hosts/claude.md` is loaded only in Claude Code; `references/hosts/devin.md` only in Devin; future hosts add `references/hosts/<host>.md` with zero token cost to other CLIs.
- Every `on`/`off` response includes `restart_required` + `restart_reason` so the agent explicitly tells the user when a session restart is needed (`settings.json` changed) vs. hot-reloaded (`~/.claude/agents/` only).

## 3. Alternatives Considered

1. **Extend `ctx-optimize delegate`:** Rejected — `delegate` is a self-hosted/BYO-endpoint worker loop with its own tool sandbox (`docs/delegate.md`). Mixing host-native Claude/Devin configuration into it conflates two unrelated trust boundaries.
2. **Edit `~/.claude/CLAUDE.md` directly:** Rejected — user `CLAUDE.md` is synced across `~/AGENT_INSTRUCTIONS.md` and `~/.codex/AGENTS.md` and heavily customized. A fixed-text `SessionStart` hook + marker-managed agent/skill files is cleaner, non-invasive, and 100% reversible.
3. **Hard-lock `CLAUDE_CODE_SUBAGENT_MODEL_FORCE=1` by default:** Rejected as default — it disables Haiku-vs-Sonnet tiering. Exposed as an opt-in config boolean (`force_model: true`).

## 4. Consequences

- **Positive:** Cuts accidental Opus subagent burn (estimated 70–90% reduction on this machine), works identically across machines/teammates, safe to install/uninstall repeatedly, and measurable via `ctx-optimize routing audit`.
- **Negative / Risks:** Adds 4 short subagent descriptions (~160 tokens total in Claude Code's subagent roster) and 1 short skill description on Devin (≤ 256 chars). Mitigated by keeping all descriptions terse and making the whole feature opt-in (`routing on`).

## 5. Verification Plan (Proven in `spikes/routing-2026-12-05/`)

The spike must pass both **positive and negative control tests**:
1. **Idempotency (`on` → `on`):** 1st `on` reports `changed=true`; 2nd `on` reports `changed=false` with identical file hashes.
2. **Clean uninstall (`on` → `off`):** Preserves all pre-existing Claude/Devin keys, hooks, and user-authored agents; restores pre-existing `env` values; `off` → `off` is a no-op.
3. **Customizability:** Overriding models, effort, `force_model`, disabling individual agents, or disabling a host (Claude-only / Devin-only) reflects accurately on disk.
4. **Safety (negative controls):**
   - Refuses to overwrite a user-authored `~/.claude/agents/ctx-scout.md` lacking the managed marker.
   - Refuses to touch malformed `settings.json` / `config.json`.
   - Detects inverted `advisorModel` (e.g. `fable` under `opus`).
   - Devin double-hook guard (`--host devin`) verified.
5. **Audit accuracy:** Parses synthetic + real Claude JSONL transcripts and correctly counts main vs. subagent turns, omitted-model inherits, and per-model tokens.
