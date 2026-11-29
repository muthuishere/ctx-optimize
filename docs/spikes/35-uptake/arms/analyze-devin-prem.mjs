// usage: node arms/analyze-devin-prem.mjs raw/devin-prem-*.jsonl -> one row per (file stem, set)
// Tokens come from Devin's sessions.db (assistant nodes' metadata.metrics, split parent / child chain by subagent_heads); the ATIF export holds the parent only.
// Cost = list price from `devin models` (USD per 1M tokens): input and cache-WRITE tokens at the input price (write premium unknown, so this is a lower bound), cache-read at the cached price, output at the output price.
import { readFileSync } from 'node:fs';
const PRICE = { 'claude-sonnet-5-5-medium': [2, 0.1, 10], 'claude-haiku-5-5-medium': [0.1, 0.01, 0.5], 'claude-opus-5-5-medium': [4, 0.2, 20], 'claude-fable-5-2-medium': [8, 0.2, 40] };
const cost = u => { const p = PRICE[u.model]; return p && u.calls ? ((u.input + u.cache_write) * p[0] + u.cache_read * p[1] + u.output * p[2]) / 1e6 : 0; };
const avg = a => a.length ? a.reduce((x, y) => x + y, 0) / a.length : 0, f = (x, d = 0) => (Math.round(x * 10 ** d) / 10 ** d).toLocaleString('en');
const rows = process.argv.slice(2).flatMap(file => readFileSync(file, 'utf8').split('\n').filter(Boolean).map(l => ({ ...JSON.parse(l), file })));
const g = {}; for (const r of rows) (g[r.file.split('/').pop().replace(/\.jsonl$/, '') + '|' + (r.label === 'positive' ? 'write-heavy' : r.kind === undefined ? '?' : (r.tier === 'large' ? 'large' : 'negative'))] ||= []).push(r);
console.log('| cell | set | n | delegated | verified | profile listed | parent out tok | child out tok | parent summed prompt tok (in+cache) | child summed prompt tok | parent USD/run | child USD/run | total USD/run | total USD |');
console.log('|' + '---|'.repeat(14));
let all = 0;
for (const [k, rs] of Object.entries(g).sort()) {
  const [cell, set] = k.split('|'); const u = rs.filter(r => r.dv_usage);
  const P = r => r.dv_usage.parent, C = r => r.dv_usage.child, pin = x => x.input + x.cache_read + x.cache_write;
  const tot = rs.reduce((a, r) => a + (r.dv_usage ? cost(P(r)) + cost(C(r)) : 0), 0); all += tot;
  const ver = rs.filter(r => r.large ? 0 : (r.verify ? r.verify.ok : r.check_pass && r.protect_ok)).length;
  console.log(['', cell, set, rs.length, rs.filter(r => r.agent_called).length + '/' + rs.length, ver + '/' + rs.length, rs.filter(r => r.dv_profile_listed).length + '/' + rs.length,
    f(avg(u.map(r => P(r).output))), f(avg(u.map(r => C(r).output))), f(avg(u.map(r => pin(P(r))))), f(avg(u.map(r => pin(C(r))))),
    f(avg(u.map(r => cost(P(r)))), 4), f(avg(u.map(r => cost(C(r)))), 4), f(avg(u.map(r => cost(P(r)) + cost(C(r)))), 4), f(tot, 2), ''].join(' | ').trim());
}
console.log('\nlist-price total USD: ' + f(all, 2));
