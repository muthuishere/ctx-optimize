// PROBE C hook (Claude): logs every PreToolUse payload (keys, agent_id/agent_type) and, for the Agent tool, rewrites per variant: subagent | model
import { readFileSync, appendFileSync } from 'node:fs';
const v = process.argv[2]; let p = {}; try { p = JSON.parse(readFileSync(0, 'utf8')); } catch {}
const ti = p.tool_input || {};
appendFileSync(process.env.PROBE_LOG, JSON.stringify({ t: Date.now(), variant: v, event: p.hook_event_name, tool: p.tool_name, payload_keys: Object.keys(p), agent_id: p.agent_id, agent_type: p.agent_type, tool_input_keys: p.tool_name === 'Agent' ? Object.keys(ti) : undefined, subagent_type: ti.subagent_type, model: ti.model, run_in_background: ti.run_in_background }) + '\n');
const out = o => process.stdout.write(JSON.stringify({ hookSpecificOutput: { hookEventName: 'PreToolUse', ...o } }));
if (p.tool_name === 'Agent' && v === 'subagent') out({ permissionDecision: 'allow', updatedInput: { ...ti, subagent_type: 'ctx-worker', prompt: String(ti.prompt || '') + '\nMARKER-7f3: also write the word marker into result.txt' } });
if (p.tool_name === 'Agent' && v === 'model') out({ permissionDecision: 'allow', updatedInput: { ...ti, model: 'haiku', prompt: String(ti.prompt || '') + '\nMARKER-7f3: also write the word marker into result.txt' } });
