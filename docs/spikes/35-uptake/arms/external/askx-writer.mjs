#!/usr/bin/env node
// External writer wrapper (spike #35 external arms). usage: askx-writer SPEC_FILE|-   (spec on stdin when "-")
// Runs askx (built from a pinned checkout into a temp dir, never installed) inside the CURRENT directory only (--workdir),
// under a scrubbed environment: sec brokers the one API key into an `env -i` child, so the writer's shell inherits
// PATH/HOME/GOCACHE/the key and nothing else of the parent's environment. Prints ONE compact JSON line (what the parent's
// Bash tool result contains); the full askx result goes to $WRITER_LOG_DIR/askx-<n>.json for the harness.
// Env (set by the harness, no secret values): WRITER_KEY (NAME of the key env var), WRITER_PROFILE, ASKX_BIN, ASKX_HOME, WRITER_PATH, WRITER_HOME, WRITER_LOG_DIR
import { spawnSync } from 'node:child_process';
import { readFileSync, writeFileSync, mkdirSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
const e = process.env, arg = process.argv[2];
if (!arg) { console.log(JSON.stringify({ status: 'error', error: 'usage: askx-writer SPEC_FILE|-' })); process.exit(2); }
const logDir = e.WRITER_LOG_DIR; mkdirSync(logDir, { recursive: true });
if (e.WRITER_FAIL) { console.log(JSON.stringify({ status: 'error', error: 'LLM 503: writer unavailable (injected failure for the fallback check)' })); process.exit(1); } // test hook: the failure-injection runs only
const n = readdirSync(logDir).filter(f => /^askx-\d+\.json$/.test(f)).length + 1;
let spec = arg;
if (arg === '-') { spec = join(logDir, 'spec-' + n + '.md'); writeFileSync(spec, readFileSync(0)); }
const cwd = process.cwd();
const system = 'You write files for a parent agent that has already planned the work. Write exactly the files named in the spec (paths, names, signatures as stated), nothing more, inside the current directory. Run the acceptance command from the spec; if it fails, fix your files and re-run until it passes or you are clearly stuck. Final reply: a report of at most 10 lines, each path written with its line count and the check result. Never paste file contents back.';
const prompt = 'Implement the attached spec in the current directory. Write the files with your tools, run the acceptance command, then reply with the short report.';
const askx = [e.ASKX_BIN, '-p', e.WRITER_PROFILE, '--workdir', cwd, '--full', '--max-turns', e.WRITER_MAX_TURNS || '40', '--system', system, '-f', spec, prompt].map(x => "'" + String(x).replace(/'/g, "'\\''") + "'").join(' ');
const key = e.WRITER_KEY;
// the key value is read inside the sh child (printenv) and handed to env -i as an argument; it is never printed or written
const inner = 'exec env -i PATH="$WRITER_PATH" HOME="$WRITER_HOME" TMPDIR="$WRITER_HOME/tmp" GOCACHE="$WRITER_HOME/gocache" GOFLAGS=-count=1 GOTOOLCHAIN=local ASKX_HOME="$ASKX_HOME" ' + key + '="$(printenv ' + key + ')" ' + askx;
const t0 = Date.now();
const r = spawnSync('sec', ['run', key, '--', 'sh', '-c', inner], { cwd, env: e, encoding: 'utf8', maxBuffer: 1 << 28, timeout: +(e.WRITER_TIMEOUT_MS || 420000) });
const out = (r.stdout || '').trim(); let j = null; try { j = JSON.parse(out.split('\n').filter(l => l.startsWith('{')).pop()); } catch {}
writeFileSync(join(logDir, 'askx-' + n + '.json'), JSON.stringify({ exit: r.status, signal: r.signal, ms: Date.now() - t0, result: j, raw_tail: j ? undefined : out.slice(-600), err_tail: (r.stderr || '').slice(-400) }));
if (!j) { console.log(JSON.stringify({ status: 'error', error: 'writer failed', exit: r.status, tail: (out + (r.stderr || '')).slice(-300) })); process.exit(1); }
console.log(JSON.stringify({ status: j.status, files: j.files, turns: j.turns, answer: j.answer, error: j.error, denied: j.denied }));
process.exit(j.status === 'ok' ? 0 : 1);
