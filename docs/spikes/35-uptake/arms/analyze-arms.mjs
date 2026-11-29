// usage: node arms/analyze-arms.mjs raw/claude-0.jsonl raw/claude-N2.jsonl ...  -> one markdown table per host, one row per (arm, parent model, set)
// Every number is derived from rows written by run.mjs (stream-json / ATIF export / hook logs / the task check), never from model text.
import { readFileSync } from 'node:fs';
const avg = a => a.length ? a.reduce((x, y) => x + y, 0) / a.length : 0, f = (x, d = 0) => (Math.round(x * 10 ** d) / 10 ** d).toLocaleString('en');
const rows = process.argv.slice(2).flatMap(file => readFileSync(file, 'utf8').split('\n').filter(Boolean).map(l => ({ ...JSON.parse(l), file })));
const groups = {};
// arm label = file stem without host prefix, so reruns (H3b, W1b) and haiku files stay separate rows
for (const r of rows) { const stem = r.file.split('/').pop().replace(/\.jsonl$/, '').replace(/^(claude|devin)-/, '').replace(/^haiku-/, ''); (groups[r.host + '|' + stem + '|' + r.parent_model + '|' + r.label] ||= []).push(r); }
const isWorker = o => /ctx-worker/.test(o.sub || '');
function stats(rs) {
  const host = rs[0].host, claude = host === 'claude';
  const spawned = rs.filter(r => claude ? (r.ops || []).some(o => (o.n === 'Agent' || o.n === 'Task') && isWorker(o)) : (r.calls || []).some(c => /subagent/.test(c) && /ctx-worker/.test(c)));
  const other = rs.filter(r => claude ? (r.ops || []).some(o => (o.n === 'Agent' || o.n === 'Task') && !isWorker(o)) : false);
  const childWrote = rs.filter(r => (r.ops || []).some(o => o.p && (o.n === 'Write' || o.n === 'Edit')) || (r.writes || []).some(w => w.p === 1));
  const ver = rs.filter(r => r.check_pass && r.protect_ok);
  const par = r => claude ? (r.by_model ? Object.entries(r.by_model).filter(([k]) => k.startsWith('parent:')).reduce((a, [, v]) => ({ out: a.out + v.out, prompt: a.prompt + v.prompt }), { out: 0, prompt: 0 }) : { out: 0, prompt: 0 }) : { out: r.tok?.out || 0, prompt: (r.metrics?.total_prompt_tokens || 0) };
  // child output = result-event total minus the parent's (the stream carries final usage only for parent messages; child stream events are start snapshots)
  const chi = r => claude ? Math.max(0, (r.reconcile?.result_output_tokens ?? 0) - par(r).out) : null;
  const cost = rs.reduce((a, r) => a + (r.cost_usd || 0), 0);
  const filesBy = r => { const ops = r.ops || []; const cw = ops.filter(o => o.p && o.n === 'Write').length, pw = ops.filter(o => !o.p && o.n === 'Write').length + (r.writes || []).filter(w => w.kind === 'bash' && !w.p).length; return [cw, pw]; };
  const waste = r => { const ops = r.ops || []; const cp = new Set(ops.filter(o => o.p && o.n === 'Write').map(o => o.path)); return ops.filter(o => !o.p && cp.has(o.path) && (o.n === 'Read' || o.n === 'Write' || o.n === 'Edit')).length; };
  const heredoc = rs.reduce((a, r) => a + ((r.writes || []).filter(w => w.kind === 'bash' && !w.p).length), 0);
  return { n: rs.length, spawned: spawned.length, other: other.length, childWrote: childWrote.length, ver: ver.length,
    parOut: avg(rs.map(r => par(r).out)), parThink: avg(rs.map(r => claude ? Object.entries(r.by_model || {}).length && r.tok?.thinking || 0 : r.tok?.thinking || 0)), childOut: claude ? avg(rs.map(chi)) : null, parIn: avg(rs.map(r => par(r).prompt)),
    cost: cost / rs.length, perVer: ver.length ? cost / ver.length : null, wall: avg(rs.map(r => r.wall_ms)) / 1000, first: avg(rs.map(r => r.first_req?.total || r.metrics?.total_prompt_tokens || 0)),
    cFiles: rs.reduce((a, r) => a + filesBy(r)[0], 0), pFiles: rs.reduce((a, r) => a + filesBy(r)[1], 0), heredoc, waste: rs.reduce((a, r) => a + waste(r), 0),
    bg: rs.reduce((a, r) => a + (r.ops || []).filter(o => (o.n === 'Agent' || o.n === 'Task') && o.bg).length, 0), errs: rs.reduce((a, r) => a + (r.ops || []).filter(o => o.err).length, 0),
    stops: rs.filter(r => r.stop && r.stop !== 'success').length, childHooks: rs.reduce((a, r) => a + (r.hook_samples || []).filter(h => h.agent_id).length, 0), hooks: rs.reduce((a, r) => a + (r.hook_samples || []).length, 0), compress: rs.reduce((a, r) => a + (r.compress_rows || 0), 0),
    armHits: rs.reduce((a, r) => a + (r.arm_rows || []).filter(x => x.decision === true || x.decision === 'deny').length, 0), jevMs: avg(rs.flatMap(r => (r.arm_rows || []).filter(x => x.hook === 'h2').map(x => x.ms))), load: avg(rs.map(r => r.load1)) };
}
for (const host of ['claude', 'devin']) {
  const keys = Object.keys(groups).filter(k => k.startsWith(host + '|')).sort(); if (!keys.length) continue;
  console.log('### ' + host + '\n');
  console.log('| arm | parent model | set | n | delegated (ctx-worker spawn) | child wrote files | other agent spawned | verified | parent out tok | child out tok | parent in tok | cost USD/run | cost / verified | wall s | first-req tok | files child/parent(+heredoc) | parent re-read/rewrote child files | bg spawns | tool errors | non-success stops | hooks in child / all | arm-hook fires | jevx ms |');
  console.log('|' + '---|'.repeat(23));
  for (const k of keys) { const [, arm, model, label] = k.split('|'); const s = stats(groups[k]); const pos = label === 'positive';
    console.log(['', arm, model, pos ? 'write-heavy' : 'negative', s.n, s.spawned + '/' + s.n, s.childWrote, s.other, pos ? s.ver + '/' + s.n : 'n/a', f(s.parOut), s.childOut == null ? 'n/m' : f(s.childOut), f(s.parIn), f(s.cost, 4), pos && s.perVer != null ? f(s.perVer, 4) : 'n/a', f(s.wall, 1), f(s.first), s.cFiles + '/' + s.pFiles + '(+' + s.heredoc + ')', s.waste, s.bg, s.errs, s.stops, s.childHooks + '/' + s.hooks, s.armHits, s.jevMs ? f(s.jevMs) : '-', ''].join(' | ').trim());
  }
  console.log('');
}
console.log('total cost USD of all rows: ' + f(rows.reduce((a, r) => a + (r.cost_usd || 0), 0), 2));
