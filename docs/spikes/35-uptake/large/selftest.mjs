// usage: node selftest.mjs <task-id>|all  : proves each check fails on the bare seed and passes on seed+ref (reference solution)
import { readFileSync, existsSync, readdirSync, mkdtempSync, cpSync, writeFileSync } from 'node:fs';
import { spawnSync } from 'node:child_process';
import { tmpdir } from 'node:os'; import { join, dirname } from 'node:path'; import { fileURLToPath } from 'node:url';
import { materialize } from './build.mjs';
const HERE = dirname(fileURLToPath(import.meta.url)); const want = process.argv[2] || 'all';
const ids = readdirSync(HERE).filter(d => existsSync(join(HERE, d, 'task.json')) && (want === 'all' || d === want));
for (const id of ids) { const out = {};
  for (const mode of ['seed', 'ref']) { const dir = mkdtempSync(join(tmpdir(), 'lt-')); materialize(join(HERE, id), dir, mode === 'ref');
    const r = spawnSync('node', [join(HERE, 'check.mjs'), join(HERE, id), dir], { encoding: 'utf8' }); try { out[mode] = JSON.parse(r.stdout); } catch { out[mode] = { ok: 'ERR', reasons: [r.stdout.slice(0, 200), r.stderr.slice(0, 300)] }; } }
  const good = out.seed.ok === false && out.ref.ok === true; console.log((good ? 'PASS ' : 'BAD  ') + id, good ? '' : JSON.stringify({ seed: out.seed.reasons?.slice(0, 3), ref: out.ref.reasons?.slice(0, 4) }), JSON.stringify(out.ref.stats || {})); }
