// Deterministic seed for L-fixloop-a: injects each fixture's bug into its impl (ref = correct impls). Reads ../../fixtures.json.
import { mkdirSync, writeFileSync, readFileSync } from 'node:fs';
import { join, dirname } from 'node:path'; import { fileURLToPath } from 'node:url';
const out = process.argv[2]; const ref = process.argv.includes('--ref');
const HERE = dirname(fileURLToPath(import.meta.url));
const fx = JSON.parse(readFileSync(join(HERE, '../../fixtures.json'), 'utf8'));
const NAMES = 'stack roman slug wordcount lru interval'.split(' ');
for (const n of NAMES) {
  const e = fx.find(x => x.name === n); if (!e) throw new Error('no fixture ' + n);
  if (!e.impl.includes(e.bug[0])) throw new Error('bug anchor missing in ' + n);
  mkdirSync(join(out, n), { recursive: true });
  writeFileSync(join(out, n, n + '.go'), ref ? e.impl : e.impl.replace(e.bug[0], () => e.bug[1]));
  writeFileSync(join(out, n, n + '_test.go'), e.test);
}
writeFileSync(join(out, 'CHANGES.md'), '# Changes\n\nOne line per fixed package, newest last.\n');
