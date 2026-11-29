// Devin free-model cells (F0..F4): node arms/analyze-devin-free.mjs raw/devin-free/F*.jsonl
import { readFileSync } from 'node:fs';
const med = a => { const s = a.filter(x => x != null).sort((x, y) => x - y); return s.length ? s[Math.floor(s.length / 2)] : null; };
const sum = (a, f) => a.reduce((x, r) => x + (f(r) || 0), 0);
const out = [];
for (const f of process.argv.slice(2)) {
  const rows = readFileSync(f, 'utf8').split('\n').filter(Boolean).map(l => JSON.parse(l)).filter(r => !r.rate_limited);
  const pos = rows.filter(r => r.label === 'positive'), neg = rows.filter(r => r.label !== 'positive');
  const deleg = r => r.agent_called || r.writer_called;
  const ver = r => r.check_pass === true && r.protect_ok === true;
  const pm = new Set(), cm = new Set(); for (const r of rows) { if (r.dv_usage?.parent.model) pm.add(r.dv_usage.parent.model); if (r.dv_usage?.child.model) cm.add(r.dv_usage.child.model); }
  const pin = r => (r.dv_usage?.parent.input || 0) + (r.dv_usage?.parent.cache_read || 0) + (r.dv_usage?.parent.cache_write || 0);
  const cin = r => (r.dv_usage?.child.input || 0) + (r.dv_usage?.child.cache_read || 0) + (r.dv_usage?.child.cache_write || 0);
  const wtok = r => (r.writer_logs || []).reduce((x, l) => x + (l.usage?.promptTokens || 0), 0), wout = r => (r.writer_logs || []).reduce((x, l) => x + (l.usage?.completionTokens || 0), 0);
  out.push({ cell: f.split('/').pop().replace('.jsonl', ''), n_pos: pos.length, n_neg: neg.length, deleg_pos: pos.filter(deleg).length, deleg_neg: neg.filter(deleg).length, verified_pos: pos.filter(ver).length,
    parent_out_pos: Math.round(sum(pos, r => r.dv_usage?.parent.output) / (pos.length || 1)), parent_prompt_pos: Math.round(sum(pos, pin) / (pos.length || 1)),
    child_out_pos: Math.round(sum(pos, r => r.dv_usage?.child.output) / (pos.length || 1)), child_prompt_pos: Math.round(sum(pos, cin) / (pos.length || 1)),
    writer_prompt_pos: Math.round(sum(pos, wtok) / (pos.length || 1)), writer_out_pos: Math.round(sum(pos, wout) / (pos.length || 1)),
    tool_errors: sum(rows, r => r.tool_errors), parent_rewrites_after_writer: sum(pos, r => r.parent_writes_after_writer), parent_write_calls_pos: sum(pos, r => r.parent_write_calls),
    wall_med_pos_s: Math.round((med(pos.map(r => r.wall_ms)) || 0) / 1000), load_med: med(rows.map(r => r.load1)), parent_models: [...pm].join(','), child_models: [...cm].join(','), rl_retries: sum(rows, r => r.rl_retries) });
}
console.log(JSON.stringify(out, null, 1));
