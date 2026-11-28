// usage: node reprocess.mjs <rows.jsonl> <workdir-root> [recheck]  : recompute tok/cost/reconcile/writes from each run's stream.jsonl (after a tokens.mjs fix) and optionally re-run the large-tier checker on the final repos.
import { readFileSync, writeFileSync, existsSync } from 'node:fs'; import { spawnSync } from 'node:child_process'; import { join, dirname } from 'node:path'; import { fileURLToPath } from 'node:url';
import { parseClaudeStream } from './tokens.mjs';
const HERE = dirname(fileURLToPath(import.meta.url)); const [file, root, recheck] = process.argv.slice(2);
const rows = readFileSync(file, 'utf8').split('\n').filter(Boolean).map(l => JSON.parse(l));
for (const r of rows) { const dir = join(root, r.tmp); const sp = join(dir, 'stream.jsonl');
  if (r.host === 'claude' && existsSync(sp)) { const p = parseClaudeStream(readFileSync(sp, 'utf8')); for (const k of ['tok', 'cost_split_usd', 'reconcile', 'writes', 'parent_tokens', 'by_model', 'first_req']) r[k] = p[k]; }
  if (recheck && r.tier === 'large' && existsSync(join(dir, 'repo'))) { const c = spawnSync('node', [join(HERE, 'large', 'check.mjs'), join(HERE, 'large', r.id), join(dir, 'repo')], { encoding: 'utf8' }); try { r.verify = JSON.parse(c.stdout); r.go_test_pass = r.verify.ok; } catch {} } }
writeFileSync(file, rows.map(r => JSON.stringify(r)).join('\n') + '\n');
