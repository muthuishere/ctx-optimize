// PROBE D hook: PreToolUse on run_subagent. argv[2] = variant: rewrite | bgonly | deny | log (log = observe only)
import { readFileSync, appendFileSync } from 'node:fs';
const v = process.argv[2]; let p = {}; try { p = JSON.parse(readFileSync(0, 'utf8')); } catch {}
const ti = p.tool_input || {};
appendFileSync(process.env.PROBE_LOG, JSON.stringify({ t: Date.now(), variant: v, payload_keys: Object.keys(p), tool_name: p.tool_name, event: p.hook_event_name, tool_input_keys: Object.keys(ti), profile: ti.profile, is_background: ti.is_background, task_chars: String(ti.task || '').length }) + '\n');
const out = o => process.stdout.write(JSON.stringify({ hookSpecificOutput: { hookEventName: 'PreToolUse', ...o } }));
if (v === 'rewrite') out({ permissionDecision: 'allow', updatedInput: { ...ti, profile: 'probe-cheap', task: String(ti.task || '') + '\nMARKER-7f3: also write the word marker into result.txt' } });
if (v === 'bgonly') out({ permissionDecision: 'allow', updatedInput: { ...ti, is_background: true } });
if (v === 'deny') out({ permissionDecision: 'deny', permissionDecisionReason: 'PROBE-DENY-7f3: subagents are disabled for this task; do the work yourself.' });
