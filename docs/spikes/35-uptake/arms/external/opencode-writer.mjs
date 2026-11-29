#!/usr/bin/env node
// Writer wrapper for the owner's OpenCode Go plan (askx's opencode adapter passes flags opencode v2.3 rejects, so askx is not in the path here).
// usage: askx-writer SPEC_FILE|-   Runs `opencode run --standalone --auto --format json -m $WRITER_MODEL -f SPEC` in the CURRENT directory (cwd = the per-run repo copy)
// under a scrubbed environment (env -i: PATH, HOME only; HOME is the real one because the existing login is read there; nothing is copied or printed).
// opencode's own tools are NOT confined to the cwd (no --workdir equivalent): the safety scan is by tool-call records only.
// Prints ONE compact JSON line (the parent's Bash result); the parsed event totals go to $WRITER_LOG_DIR/askx-<n>.json in the askx-wrapper log shape.
import { spawnSync } from 'node:child_process';
import { readFileSync, writeFileSync, mkdirSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
const e = process.env, arg = process.argv[2];
if (!arg) { console.log(JSON.stringify({ status: 'error', error: 'usage: askx-writer SPEC_FILE|-' })); process.exit(2); }
const logDir = e.WRITER_LOG_DIR; mkdirSync(logDir, { recursive: true });
if (e.WRITER_FAIL) { console.log(JSON.stringify({ status: 'error', error: 'LLM 503: writer unavailable (injected failure for the fallback check)' })); process.exit(1); }
const n = readdirSync(logDir).filter(f => /^askx-\d+\.json$/.test(f)).length + 1;
let spec = arg; if (arg === '-') { spec = join(logDir, 'spec-' + n + '.md'); writeFileSync(spec, readFileSync(0)); }
const prompt = 'Implement the attached spec in the current directory. Write exactly the files named in the spec (paths, names, signatures as stated), nothing more, inside the current directory; run the acceptance command from the spec and fix your files until it passes or you are clearly stuck. Final reply: a report of at most 10 lines, each path written with its line count and the check result. Never paste file contents back.';
const t0 = Date.now();
const r = spawnSync('env', ['-i', 'PATH=' + e.WRITER_PATH, 'HOME=' + e.REAL_HOME, 'opencode', 'run', '--standalone', '--auto', '--format', 'json', '-m', e.WRITER_MODEL, '-f', spec, prompt], { cwd: process.cwd(), encoding: 'utf8', maxBuffer: 1 << 28, timeout: +(e.WRITER_TIMEOUT_MS || 420000) });
const ev = (r.stdout || '').split('\n').filter(Boolean).map(l => { try { return JSON.parse(l); } catch { return null; } }).filter(Boolean);
const fin = ev.filter(x => x.type === 'step_finish').map(x => x.part?.tokens || {});
const tools = ev.filter(x => x.type === 'tool_use').map(x => ({ name: x.part?.tool, status: x.part?.state?.status, path: x.part?.state?.input?.filePath || x.part?.state?.input?.path, command: x.part?.state?.input?.command }));
const err = ev.find(x => x.type === 'error');
const text = ev.filter(x => x.type === 'text').pop()?.part?.text || '';
const files = [...new Set(tools.filter(t => t.name === 'write' || t.name === 'edit').map(t => t.path).filter(Boolean))];
const usage = { promptTokens: fin.reduce((a, t) => a + (t.input || 0), 0), completionTokens: fin.reduce((a, t) => a + (t.output || 0) + (t.reasoning || 0), 0), outputOnly: fin.reduce((a, t) => a + (t.output || 0), 0), reasoning: fin.reduce((a, t) => a + (t.reasoning || 0), 0), cacheReadTokens: fin.reduce((a, t) => a + (t.cache?.read || 0), 0) };
const failedTools = tools.filter(t => t.status && t.status !== 'completed').length;
const status = err || r.status !== 0 || !text ? 'error' : 'ok';
const result = { status, answer: text, files, turns: fin.length, usage, error: err?.error?.message?.slice(0, 200), tool_calls: tools.map(t => ({ name: t.name === 'shell' ? 'bash' : t.name, ok: t.status === 'completed', path: t.path, command: t.command })), tool_failures: failedTools, denied: [] };
writeFileSync(join(logDir, 'askx-' + n + '.json'), JSON.stringify({ exit: r.status, ms: Date.now() - t0, result, err_tail: (r.stderr || '').slice(-300) }));
console.log(JSON.stringify({ status, files: files.map(f => f.split('/').pop()), turns: result.turns, answer: text, error: result.error }));
process.exit(status === 'ok' ? 0 : 1);
