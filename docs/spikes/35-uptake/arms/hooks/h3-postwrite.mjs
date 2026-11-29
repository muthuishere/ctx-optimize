// H3: PostToolUse. After the first Write/Edit of more than 80 lines by the PARENT in this run, inject a delegate nudge once.
import { existsSync, writeFileSync } from 'node:fs';
import { payload, log, inject, host } from './lib.mjs';
const tool = String(payload.tool_name || '').toLowerCase(); const ti = payload.tool_input || {};
const isShell = ['bash', 'exec'].includes(tool); const cmdText = String(ti.command || ti.cmd || '');
// a shell call counts as a file write when it redirects or tees into a file with a heredoc or a long printf/echo body
const shellWrite = isShell && (/<<-?\s*['"]?\w+['"]?/.test(cmdText) && /(\btee\b|>>?\s*[\w./~$"'{}-]+)/.test(cmdText) || (/(\bprintf|\becho|\bcat)\b[^|\n]*>>?\s*[\w./~$"'-]+/.test(cmdText) && cmdText.length > 600));
if (payload.agent_id || !(['write', 'edit', 'multiedit'].includes(tool) || shellWrite)) process.exit(0);
const body = shellWrite ? cmdText : (ti.content ?? ti.new_string ?? ti.new_str ?? '');
const n = String(body).split('\n').length;
const flag = (process.env.ARMLOG || '/tmp/armlog') + '.h3flag';
if (n > 80 && !existsSync(flag)) {
  writeFileSync(flag, '1'); log({ hook: 'h3', decision: true, lines: n, path: ti.file_path || ti.path });
  inject('PostToolUse', host === 'devin'
    ? 'You just wrote a file of ' + n + ' lines. Delegate the remaining files of this task: call run_subagent with the ctx-worker profile, giving it the spec, the remaining target paths and the acceptance checks; review its report and run the checks.'
    : 'You just wrote a file of ' + n + ' lines. Delegate the remaining files of this task to the ctx-worker agent (Agent tool, subagent_type ctx-worker) with the spec, remaining target paths and acceptance checks; review its report and run the checks.');
} else log({ hook: 'h3', decision: false, lines: n });
