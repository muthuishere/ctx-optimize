// usage: node analyze.mjs raw/<host>-<arm>.jsonl [...]  -> markdown table per file (every number from the rows, never from model text)
import { readFileSync, existsSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
const HERE = dirname(fileURLToPath(import.meta.url));
const FIX = JSON.parse(readFileSync(join(HERE, 'fixtures.json'), 'utf8'));
const avg = a => a.length ? a.reduce((x, y) => x + y, 0) / a.length : 0;
const f1 = x => (Math.round(x * 10) / 10).toLocaleString('en');
for (const file of process.argv.slice(2)) {
  const rows = readFileSync(file, 'utf8').split('\n').filter(Boolean).map(l => JSON.parse(l));
  const host = rows[0].host, arm = rows[0].arm;
  for (const r of rows) { // verified = fixture tests pass AND the original test file is byte-identical (positives only)
    const pkg = r.id.split('-').slice(2).join('-');
    r.verified = false;
    if (r.verify) r.verified = !!r.verify.ok;
    else if (r.label === 'positive') { const p = FIX.find(x => x.name === pkg); const tf = join(r.tmp, 'repo', pkg, pkg + '_test.go');
      r.verified = r.go_test_pass && existsSync(tf) && readFileSync(tf, 'utf8') === p.test; }
    r.spawned = r.agent_called || (r.spawns || []).length > 0 || (r.calls || []).some(c => /subagent/.test(c));
    r.ptok = host === 'claude' ? (r.parent_tokens?.prompt || 0) + (r.parent_tokens?.out || 0) : (r.metrics?.total_prompt_tokens || 0) + (r.metrics?.total_completion_tokens || 0);
    r.ttok = host === 'claude' ? Object.values(r.by_model || {}).reduce((a, b) => a + b.prompt + b.out, 0) : r.ptok;
    r.cost = r.cost_usd ?? 0;
  }
  const out = [`### ${host} arm ${arm} (n=${rows.length})`, '', '| set | n | spawned a subagent | delegate run | verified | mean tokens (parent-level, in+out) | mean tokens (all) | mean cost USD | mean wall s | cost / verified |', '|---|---|---|---|---|---|---|---|---|---|'];
  for (const lab of ['positive', 'negative']) {
    const s = rows.filter(r => r.label === lab); if (!s.length) continue;
    const v = s.filter(r => r.verified).length, c = s.reduce((a, r) => a + r.cost, 0);
    out.push(`| ${lab} | ${s.length} | ${s.filter(r => r.spawned).length} | ${s.filter(r => r.delegate_run).length} | ${lab === 'positive' ? v + '/' + s.length : 'n/a'} | ${f1(avg(s.map(r => r.ptok)))} | ${f1(avg(s.map(r => r.ttok)))} | ${(c / s.length).toFixed(4)} | ${f1(avg(s.map(r => r.wall_ms)) / 1000)} | ${lab === 'positive' && v ? (c / v).toFixed(4) : 'n/a'} |`);
  }
  const types = {}; for (const r of rows) for (const sp of r.spawns || []) types[sp.type + '|' + sp.model] = (types[sp.type + '|' + sp.model] || 0) + 1;
  const calls = {}; for (const r of rows) for (const c of r.calls || []) { const k = c.split(':')[0]; calls[k] = (calls[k] || 0) + 1; }
  out.push('', 'spawn types (type|model param): ' + JSON.stringify(types), host === 'devin' ? 'tool call counts: ' + JSON.stringify(calls) : 'tool counts: ' + JSON.stringify(rows.flatMap(r => r.tools || []).reduce((a, t) => (a[t.n + (t.p ? '(child)' : '')] = (a[t.n + (t.p ? '(child)' : '')] || 0) + 1, a), {})));
  out.push('hook rows: ' + rows.reduce((a, r) => a + r.hook_rows, 0) + '; with agent_id: ' + rows.reduce((a, r) => a + (r.hook_samples || []).filter(h => h.agent_id).length, 0) + '; load1 mean ' + f1(avg(rows.map(r => r.load1))));
  if (host === 'claude' && rows.some(r => r.tok)) { const cs = {}; let n = 0, oc = 0, tc = 0, err = 0; for (const r of rows) { if (!r.tok) continue; n++; for (const [k, v] of Object.entries(r.tok.by_category)) cs[k] = (cs[k] || 0) + v; oc += r.cost_split_usd.output; tc += r.cost_split_usd.sum; err = Math.max(err, Math.abs(r.reconcile.output_err || 0)); }
    out.push('', `output tokens per run by category (mean of ${n}; apportioned, thinking exact): ` + JSON.stringify(Object.fromEntries(Object.entries(cs).map(([k, v]) => [k, Math.round(v / n)]))), `output cost share of total cost: ${(oc / (tc || 1) * 100).toFixed(1)}%; max |output-token reconcile error| vs result event: ${(err * 100).toFixed(3)}%`); }
  console.log(out.join('\n') + '\n');
}
