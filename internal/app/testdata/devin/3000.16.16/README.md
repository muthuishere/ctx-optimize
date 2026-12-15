Payloads captured from Devin CLI 3000.16.16 (macOS, free plan, real binary, klark session ctx-optimize0test, 2026-12-06; spike for
openspec/changes/2026-12-06-devin-routing-shunt). Paths are rewritten to /work/fx. Key facts, all OBSERVED:
- A subagent's tool call fires the same hooks with the SAME keys, session_id and prompt_id as the lead: no agent_id, no cwd, no transcript_path. The only
  boundary is the run_subagent PreToolUse/PostToolUse pair around a foreground subagent. A background run_subagent returns at once ("Background
  subagent started with agent_id=XXXX"); its tool calls happen later, while the lead runs on or waits in read_subagent.
- pretool-read-whole.json / pretool-read-ranged.json: read {file_path (absolute), offset?, limit?}. pretool-exec-cat.json: exec {command} (relative path).
- Deny, all three reach the model as "Tool rejected: <reason>": {"decision":"block","reason":R}; exit 2 + stderr R;
  {"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":R}} (the shape hookShunt prints for Claude).
- A deny also rejected the SUBAGENT's own whole read (it reported "Tool rejected: ..."): the gate must not deny while a subagent window is open.
- SubagentStop never fired. DEVIN_PROJECT_DIR is set for hooks; DEVIN_TRACEPARENT identical for lead and subagent.
- posttool-*-background.json and pretool/posttool-read-subagent-block.json are reconstructed from the live run's logged fields (tool_response text shortened).
