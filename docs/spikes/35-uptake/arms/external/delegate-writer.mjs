#!/usr/bin/env node
// X3 wrapper: `delegate-writer TASK_FILE` = ctx-optimize delegate run --task-file TASK_FILE --workspace . --json under a scrubbed environment
// (same sec -> env -i brokering as askx-writer). The worker config (model, shell allowlist) lives in the per-run CTX_OPTIMIZE_STORE/config.yaml.
// Prints the delegate report as-is (that is what the parent's Bash result contains); a copy goes to $WRITER_LOG_DIR/delegate-<n>.json.
import { spawnSync } from 'node:child_process';
import { writeFileSync, mkdirSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
const e = process.env, task = process.argv[2];
if (!task) { console.log(JSON.stringify({ status: 'error', error: 'usage: delegate-writer TASK_FILE' })); process.exit(2); }
mkdirSync(e.WRITER_LOG_DIR, { recursive: true });
const n = readdirSync(e.WRITER_LOG_DIR).filter(f => /^delegate-\d+\.json$/.test(f)).length + 1;
const key = e.WRITER_KEY;
const inner = 'exec env -i PATH="$WRITER_PATH" HOME="$WRITER_HOME" TMPDIR="$WRITER_HOME/tmp" GOCACHE="$WRITER_HOME/gocache" CTX_OPTIMIZE_STORE="$CTX_OPTIMIZE_STORE" ' + key + '="$(printenv ' + key + ')" ' + "'" + e.CTX_BIN + "' delegate run --task-file '" + task.replace(/'/g, "'\\''") + "' --workspace . --json";
const t0 = Date.now();
const r = spawnSync('sec', ['run', key, '--', 'sh', '-c', inner], { cwd: process.cwd(), env: e, encoding: 'utf8', maxBuffer: 1 << 28, timeout: +(e.WRITER_TIMEOUT_MS || 420000) });
const out = (r.stdout || '').trim();
writeFileSync(join(e.WRITER_LOG_DIR, 'delegate-' + n + '.json'), JSON.stringify({ exit: r.status, ms: Date.now() - t0, out, err_tail: (r.stderr || '').slice(-400) }));
console.log(out || JSON.stringify({ status: 'error', error: 'delegate produced no output', exit: r.status, tail: (r.stderr || '').slice(-300) }));
process.exit(r.status === 0 ? 0 : 1);
