// W1 (Claude only, exploratory): deny the PARENT a Write that creates a NEW file, so new files must come from the ctx-worker agent.
// A settings-level permissions.deny cannot tell parent from child (it would block the child too), so this is a PreToolUse hook that checks agent_id.
import { existsSync } from 'node:fs';
import { isAbsolute, join } from 'node:path';
import { payload, log } from './lib.mjs';
const tool = payload.tool_name; const fp = payload.tool_input?.file_path || '';
const cmdText = String(payload.tool_input?.command || '');
// W1 as first specified (Write only) never fired on sonnet, which writes new files through Bash heredocs; so the PARENT's shell file-writes are denied too
const shellWrite = tool === 'Bash' && (/<<-?\s*['"]?\w+['"]?/.test(cmdText) && /(\btee\b|>>?\s*[\w./~$"'{}-]+)/.test(cmdText) || (/(\bprintf|\becho|\bcat)\b[^|\n]*>>?\s*[\w./~$"'-]+/.test(cmdText) && cmdText.length > 600));
if (payload.agent_id) process.exit(0);
if (shellWrite) { log({ hook: 'w1', decision: 'deny', via: 'bash', chars: cmdText.length }); process.stdout.write(JSON.stringify({ hookSpecificOutput: { hookEventName: 'PreToolUse', permissionDecision: 'deny', permissionDecisionReason: 'Creating files through the shell is delegated: hand the file writing to the ctx-worker agent (Agent tool, subagent_type ctx-worker) with the spec, paths and acceptance checks.' } })); process.exit(0); }
if (tool !== 'Write' || !fp) process.exit(0);
const abs = isAbsolute(fp) ? fp : join(payload.cwd || process.cwd(), fp);
if (existsSync(abs)) { log({ hook: 'w1', decision: 'allow-existing', path: fp }); process.exit(0); }
log({ hook: 'w1', decision: 'deny', path: fp });
process.stdout.write(JSON.stringify({ hookSpecificOutput: { hookEventName: 'PreToolUse', permissionDecision: 'deny', permissionDecisionReason: 'Creating new files is delegated: hand the file writing to the ctx-worker agent (Agent tool, subagent_type ctx-worker) with the spec, paths and acceptance checks.' } }));
