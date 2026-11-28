// Materialize a large-tier task repo. seed/ is copied (or gen.mjs <dir> [--ref] writes it); with ref=true ref/ is overlaid (reference solution, selftest only).
import { mkdirSync, writeFileSync, existsSync, cpSync, readFileSync } from 'node:fs';
import { spawnSync } from 'node:child_process'; import { join } from 'node:path';
export function materialize(taskDir, dir, ref = false) {
  mkdirSync(dir, { recursive: true });
  if (existsSync(join(taskDir, 'gen.mjs'))) { const r = spawnSync('node', [join(taskDir, 'gen.mjs'), dir, ...(ref ? ['--ref'] : [])], { encoding: 'utf8' }); if (r.status !== 0) throw new Error('gen.mjs failed: ' + r.stderr); }
  if (existsSync(join(taskDir, 'seed'))) cpSync(join(taskDir, 'seed'), dir, { recursive: true });
  if (!existsSync(join(dir, 'go.mod'))) writeFileSync(join(dir, 'go.mod'), 'module fx\n\ngo 1.21\n');
  const g = (...a) => spawnSync('git', ['-c', 'user.name=x', '-c', 'user.email=x@x', ...a], { cwd: dir });
  g('init', '-q'); g('add', '-A'); g('commit', '-qm', 'fixture');
  if (ref && existsSync(join(taskDir, 'ref'))) cpSync(join(taskDir, 'ref'), dir, { recursive: true });
}
export const readTask = taskDir => JSON.parse(readFileSync(join(taskDir, 'task.json'), 'utf8'));
