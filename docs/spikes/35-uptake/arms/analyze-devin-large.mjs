// usage: node arms/analyze-devin-large.mjs raw/devin-large.jsonl raw/arms-pilot/devin-large-R1.jsonl ...  (one row per file x write-kind / other)
import { readFileSync } from 'node:fs';
const avg = a => a.length ? a.reduce((x, y) => x + y, 0) / a.length : 0, f = x => Math.round(x).toLocaleString('en');
console.log('| file | tasks | n | delegated | verified | parent out tok | child out tok | parent summed prompt tok | child summed prompt tok |'); console.log('|' + '---|'.repeat(9));
for (const file of process.argv.slice(2)) {
  const rows = readFileSync(file, 'utf8').split('\n').filter(Boolean).map(l => JSON.parse(l)).filter(r => r.tier === 'large' && (!r.arm || true));
  for (const [name, pick] of [['write-kind (7)', r => r.kind === 'write'], ['non-write (5)', r => r.kind !== 'write']]) {
    const rs = rows.filter(pick); if (!rs.length) continue;
    const P = r => r.dv_usage ? r.dv_usage.parent : { output: r.tok?.out || 0, input: r.metrics?.total_prompt_tokens || 0, cache_read: 0, cache_write: 0 }, C = r => r.dv_usage ? r.dv_usage.child : { output: 0, input: 0, cache_read: 0, cache_write: 0 };
    const pin = x => x.input + x.cache_read + x.cache_write;
    console.log(['', file.split('/').pop(), name, rs.length, rs.filter(r => r.agent_called).length + '/' + rs.length, rs.filter(r => r.verify?.ok).length + '/' + rs.length, f(avg(rs.map(r => P(r).output))), f(avg(rs.map(r => C(r).output))), f(avg(rs.map(r => pin(P(r))))), f(avg(rs.map(r => pin(C(r))))), ''].join(' | ').trim());
  }
}
