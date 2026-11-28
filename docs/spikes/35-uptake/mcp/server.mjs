// Spike #35 arm M: minimal stdio MCP server, ONE tool: delegate(task, acceptance_criteria, files[]).
// Not product code: ctx-optimize ships no MCP (CLAUDE.md). No network listener; JSON-RPC lines on stdin/stdout.
// env: WORKSPACE (dir to work in), DELEGATE_LOG (optional ndjson call log), CTX_BIN (default ctx-optimize)
import { spawnSync } from 'node:child_process';
import { mkdtempSync, writeFileSync, appendFileSync, cpSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import readline from 'node:readline';

const BIN = process.env.CTX_BIN || 'ctx-optimize';
const WS = process.env.WORKSPACE || process.cwd();
const TOOL = {
  name: 'delegate',
  description: 'Use this when a task is self-contained, spans several files or steps, and has runnable acceptance checks (go test, go vet, build): implementing a module, fixing failing tests, refactoring. Hands the job to the configured cheaper worker model, verifies the result and returns a compact report. Not for a single read, one command, a question or a one-line edit.',
  inputSchema: { type: 'object', properties: {
    task: { type: 'string', description: 'The job, in a few sentences.' },
    acceptance_criteria: { type: 'string', description: 'Runnable acceptance commands, one per line.' },
    files: { type: 'array', items: { type: 'string' }, description: 'Relevant paths.' } },
    required: ['task', 'acceptance_criteria'] },
};
function log(o) { if (process.env.DELEGATE_LOG) appendFileSync(process.env.DELEGATE_LOG, JSON.stringify({ ts: Date.now(), ...o }) + '\n'); }
function run(args) { const r = spawnSync(BIN, args, { cwd: WS, encoding: 'utf8', timeout: 600000 }); return { code: r.status, out: (r.stdout || '').trim(), err: (r.stderr || '').trim() }; }
function delegate(a) {
  const d = mkdtempSync(join(tmpdir(), 'ctx-mcp-'));
  const task = join(d, 'task.md'), crit = join(d, 'criteria.json'), base = join(d, 'base');
  writeFileSync(task, '# Task\n' + a.task + '\n\n## Files\n' + (a.files || []).join('\n') + '\n\n## Acceptance\n' + a.acceptance_criteria + '\n');
  writeFileSync(crit, JSON.stringify({ min_tests: 1 }));
  cpSync(WS, base, { recursive: true, filter: s => !s.includes('/.git') });
  const r = run(['delegate', 'run', '--task-file', task, '--workspace', WS]);
  const v = run(['delegate', 'verify', '--workspace', WS, '--baseline', base, '--criteria', crit]);
  let j = {}; try { j = JSON.parse(r.out); } catch {}
  let vj = {}; try { vj = JSON.parse(v.out); } catch {}
  const rep = { worker_state: j.state || ('exit ' + r.code), turns: j.turns, changed_paths: j.changed_paths, verify: vj.state || ('exit ' + v.code), note: (j.text || r.err || '').slice(0, 300) };
  log({ event: 'delegate_run', run_exit: r.code, verify_exit: v.code, state: rep.worker_state, verify: rep.verify });
  return JSON.stringify(rep);
}
const rl = readline.createInterface({ input: process.stdin });
const send = m => process.stdout.write(JSON.stringify({ jsonrpc: '2.0', ...m }) + '\n');
rl.on('line', line => {
  let m; try { m = JSON.parse(line); } catch { return; }
  if (m.method === 'initialize') { log({ event: 'initialize' }); return send({ id: m.id, result: { protocolVersion: m.params?.protocolVersion || '2024-11-05', capabilities: { tools: {} }, serverInfo: { name: 'delegate-work', version: '0.0.1' } } }); }
  if (m.method === 'tools/list') { log({ event: 'tools_list' }); return send({ id: m.id, result: { tools: [TOOL] } }); }
  if (m.method === 'tools/call') {
    log({ event: 'tools_call', name: m.params?.name });
    if (m.params?.name !== 'delegate') return send({ id: m.id, error: { code: -32602, message: 'unknown tool' } });
    let text; try { text = delegate(m.params.arguments || {}); } catch (e) { text = JSON.stringify({ error: String(e).slice(0, 200) }); }
    return send({ id: m.id, result: { content: [{ type: 'text', text }] } });
  }
  if (m.id !== undefined && m.method) return send({ id: m.id, error: { code: -32601, message: 'method not found' } });
});
