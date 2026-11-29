// H2: same injection as H1, but the yes/no comes from jevx. Any error or non-yes -> inject nothing. Logs latency per decision.
import { spawnSync } from 'node:child_process';
import { payload, log, inject, NUDGE } from './lib.mjs';
const p = payload.prompt || payload.user_prompt || '';
const Q = 'Does this request ask for creating or rewriting several files, or one file longer than about 100 lines? Reply yes only for large file-writing jobs, not for small edits, reads, commands or questions.';
const t0 = Date.now();
const r = spawnSync('sec', ['run', 'TYPESAFE_API_KEY', '--', 'jevx', 'is', Q, '--raw'], { input: p, encoding: 'utf8', timeout: 20000 });
const ms = Date.now() - t0; const out = (r.stdout || '').trim();
let yes = false; try { const j = JSON.parse(out); const pr = j.answers?.is?.noul; yes = typeof pr === 'number' && pr >= 0.5; log({ hook: 'h2', decision: yes, ms, exit: r.status, jevx: j }); }
catch { yes = r.status === 0; log({ hook: 'h2', decision: yes, ms, exit: r.status, raw: out.slice(0, 200), err: (r.stderr || '').slice(0, 120) }); if (r.status !== 0) yes = false; }
if (yes) inject('UserPromptSubmit', NUDGE);
