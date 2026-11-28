# #35 arm 0: how the stock hosts delegate today

Date 2026-11-29. Claude Code 2.1.332 (`--model haiku` = claude-haiku-5-5), Devin 3000.15.14 (`swe-2-flash-medium`, free), ctx-optimize v0.17.0-149-g921af55. Machine load average 23-45 during runs (other sessions), so wall times are inflated and noisy. Raw rows: `raw/claude-0.jsonl`, `raw/devin-0.jsonl` (50 each, 30 positive + 20 negative, labelled in `tasks.json`). Arm 0 = nothing of ours installed (no hooks, skill, agent); permission mode bypass (Claude) / dangerous (Devin), `--max-turns 15` on Claude.

## Result

| host | set | n | spawned a built-in subagent | verified (fixture tests pass, test file untouched) | mean tokens all | mean cost USD | mean wall s |
|---|---|---|---|---|---|---|---|
| Claude haiku | positive | 30 | **0** | 30/30 | 82.9k | 0.0043 | 19.6 |
| Claude haiku | negative | 20 | **0** | n/a | 40.1k | 0.0022 | 12.5 |
| Devin swe-2-flash | positive | 30 | **0** | 30/30 | 160.9k | 0 (free) | 40.2 |
| Devin swe-2-flash | negative | 20 | **0** | n/a | 59.3k | 0 (free) | 13.8 |

Cost per verified success: Claude 0.0043 USD, Devin 0. Token means are sums over turns of prompt (mostly cache reads) + output; Claude first request about 19.9k tokens (about 8.1k cache-created, 11.8k cache-read), Devin export reports 135k prompt tokens for a small 14-step run (cached 103k).

**Reading.** Both stock hosts delegate **never** on these tasks (0/60 positive-or-negative runs on each host spawned a subagent), and every positive task was solved and verified by the parent itself in about 20 s (Claude) / 40 s (Devin). On this task class there is no delegation to improve on cost or success: the parent already succeeds 30/30 at under half a cent. Any later arm must beat 30/30 verified and 0.0043 USD (Claude) per success, and must not add more than it saves; with a parent this cheap and tasks this small the headroom for savings is tiny. Tasks are small (one package); a larger or harder task set is needed before output delegation can show a gain (not run here).

## Mechanism observed

**Devin** (from the ATIF export, `--export`): the model gets a tool `run_subagent`, plus `read_subagent`. The tool description tells it to skip subagents "when simpler tools suffice ... if only a few files are involved ... don't use a subagent to do singular tasks like running a command", subagents are stateless, cannot see parent context, must be given all context in the prompt, `is_background=true` runs one without blocking (completion arrives as a `<subagent_completion_notification>`). The base system prompt (step 1) also ends with **"Do not use subagents unless the user explicitly asks you to."** A separate system message (step 3) lists profiles: "Available subagent profiles for the `run_subagent` tool. Choose the most appropriate profile based on whether the task requires write access": `subagent_explore` (read-only) and `subagent_general` (full tools). MCP is not sent as tool definitions: a system message lists only server names and the model gets generic `mcp_list_servers/mcp_list_tools/mcp_call_tool`. Custom agents are discovered from `.devin/agents`, `.cognition/agents`, `.agents/agents` (project) and `$XDG_CONFIG_HOME/devin/agents` (user-level; verified: appears in the profile list); Devin does **not** read `.claude/agents`. A `~/.config`-style sibling of `--config` is not enough: the user dir follows `XDG_CONFIG_HOME`. YAML trap: an unquoted `description` containing `: ` silently drops the agent from the list on Devin (found and fixed here by quoting; Claude tolerated it). Devin also loads the owner's real `~/.claude/CLAUDE.md` (17k chars) and the global skills listing (38k chars) into every session; that cannot be isolated without breaking login, so Devin arm-0 numbers include them (constant across arms).

**Claude Code** (from stream-json): `init` reports 25 tools and the agent types (`claude`, `Explore`, `general-purpose`, `Plan`, `statusline-setup`, `web-fetch`); a spawn would be an `Agent` tool_use with `subagent_type`, child messages carry `parent_tool_use_id`, and only the child's final message returns. None occurred, so the spawn call, child input and returned bytes are **not observed in arm 0** (the harness records them: `spawns[]`, `by_model`, `bytes_back`). Where the agent listing sits in the request is not visible in stream-json; the request body would need a capture proxy (prompt-xray method). Not measured here.

## Not done (by owner instruction)
Arms S, N1 (plain description), N2 ("proactively"), ND (agent calls `delegate run`) and MCP are scaffolded and one command each (README) but **not run**. Hooks inside a child, user-level vs project-level listing on Claude, background vs foreground spawns, and the per-request token overhead of each arm are therefore still unmeasured. Claude user-level placement could not be mirrored with temp dirs because the Claude login lives in the keychain tied to the real config dir.

## Spend
Claude about 0.17 USD (sum of `total_cost_usd`), Devin 0. Cap 15 USD.
