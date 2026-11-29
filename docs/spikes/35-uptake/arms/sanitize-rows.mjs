// usage: node arms/sanitize-rows.mjs <in.jsonl> <out.jsonl>  -> aggregates only: no temp paths, prompts, check output, subagent task text, tool paths (hashed), hook payloads
import { readFileSync, writeFileSync } from 'node:fs'; import { createHash } from 'node:crypto';
const h = s => createHash('sha1').update(String(s)).digest('hex').slice(0, 8);
const out = readFileSync(process.argv[2], 'utf8').split('\n').filter(Boolean).map(l => {
  const r = JSON.parse(l);
  delete r.tmp; delete r.check_tail; delete r.arm_rows; delete r.init_tools;
  if (r.ops) r.ops = r.ops.map(o => ({ ...o, path: o.path ? h(o.path) : o.path }));
  if (r.hook_samples) r.hook_samples = r.hook_samples.map(x => ({ k: x.k, tool: x.tool, agent_id: !!x.agent_id, agent_type: x.agent_type }));
  if (r.calls) r.calls = r.calls.map(c => String(c).split(':')[0] + (/ctx-worker/.test(c) ? ':ctx-worker' : ''));
  if (r.verify) r.verify = { ok: r.verify.ok, stats: r.verify.stats };
  if (r.writes) r.writes = r.writes.map(w => ({ ...w, path: undefined, p: w.p, kind: w.kind }));
  return JSON.stringify(r);
});
writeFileSync(process.argv[3], out.join('\n') + '\n');
