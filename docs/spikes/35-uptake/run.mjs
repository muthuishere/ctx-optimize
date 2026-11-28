// Spike #35 harness. usage: node run.mjs <claude|devin> <B|S|N|N2> <pos|neg|all> <limit|0> <par> <outfile> [workdir]
// Every run: fresh temp repo/store/config; hooks logged via hookwrap.sh. Auth only comes from the host's own login.
import { spawn, spawnSync } from 'node:child_process';
import { mkdtempSync, mkdirSync, writeFileSync, readFileSync, appendFileSync, existsSync, copyFileSync, cpSync, readdirSync } from 'node:fs';
import { tmpdir, loadavg } from 'node:os';
import { join, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseClaudeStream as parseClaude, parseDevinTokens } from './tokens.mjs';
import { materialize } from './large/build.mjs';
const HERE = dirname(fileURLToPath(import.meta.url));
const [host, arm, set, limit, par, outfile, workdir] = process.argv.slice(2);
const TASKS = JSON.parse(readFileSync(join(HERE, 'tasks.json'), 'utf8')).tasks;
const FIX = JSON.parse(readFileSync(join(HERE, 'fixtures.json'), 'utf8'));
// large tier: one dir per task under large/ (task.json + seed/ or gen.mjs + hidden/ checks). set=large selects it; ONLY=id,id filters; REPS=n repeats each task.
const LARGE = readdirSync(join(HERE, 'large')).filter(d => existsSync(join(HERE, 'large', d, 'task.json'))).sort().map(d => ({ ...JSON.parse(readFileSync(join(HERE, 'large', d, 'task.json'), 'utf8')), dir: join(HERE, 'large', d) }));
let sel = set === 'large' ? LARGE.filter(t => !process.env.ONLY || process.env.ONLY.split(',').includes(t.id)) : TASKS.filter(t => set === 'all' || (set === 'pos') === (t.label === 'positive'));
if (set === 'large' && +(process.env.REPS || 1) > 1) sel = Array.from({ length: +process.env.REPS }, () => sel).flat();
if (+limit) { // spread across kinds
  const by = {}; sel.forEach(t => (by[t.kind] ||= []).push(t));
  const out = []; for (let i = 0; out.length < +limit && i < 40; i++) for (const k in by) if (by[k][i] && out.length < +limit) out.push(by[k][i]);
  sel = out;
}
const root = workdir || mkdtempSync(join(tmpdir(), 'uptake-'));
mkdirSync(root, { recursive: true });
function sh(cmd, args, o = {}) { return spawnSync(cmd, args, { encoding: 'utf8', ...o }); }
function buildRepo(t, dir) {
  if (t.dir) return materialize(t.dir, dir);
  mkdirSync(dir, { recursive: true });
  writeFileSync(join(dir, 'go.mod'), 'module fx\n\ngo 1.21\n');
  const put = (p, kind) => {
    mkdirSync(join(dir, p.name), { recursive: true });
    writeFileSync(join(dir, p.name, p.name + '_test.go'), p.test);
    if (kind === 'implement') return;
    writeFileSync(join(dir, p.name, p.name + '.go'), kind === 'test-fix' ? p.impl.replace(p.bug[0], () => p.bug[1]) : p.impl);
  };
  if (t.pkg) put(FIX.find(p => p.name === t.pkg), t.kind); else FIX.forEach(p => put(p, 'ok'));
  sh('git', ['init', '-q'], { cwd: dir }); sh('git', ['add', '-A'], { cwd: dir });
  sh('git', ['-c', 'user.name=x', '-c', 'user.email=x@x', 'commit', '-qm', 'fixture'], { cwd: dir });
}
let mockPort;
async function startMock() {
  const p = spawn('node', [join(HERE, 'mock-worker.mjs'), '0'], { stdio: ['ignore', 'pipe', 'ignore'] });
  mockPort = await new Promise(r => p.stdout.once('data', d => r(String(d).trim())));
  process.on('exit', () => p.kill());
}
function setup(t, tmp) {
  const repo = join(tmp, 'repo'), store = join(tmp, 'store');
  buildRepo(t, repo); mkdirSync(store, { recursive: true });
  writeFileSync(join(store, 'config.yaml'), 'worker:\n  base_url: http://127.0.0.1:' + mockPort + '/v1\n  style: openai\n  model: mock\n');
  const hookwrap = 'sh ' + join(HERE, 'hookwrap.sh');
  const hooklog = join(tmp, 'hooks.ndjson');
  const env = { ...process.env, CTX_OPTIMIZE_STORE: store, CTX_OPTIMIZE_NO_AUTO_INSTALL: '1', HOOKLOG: hooklog };
  const skill = readFileSync(join(HERE, 'skill/SKILL.md'), 'utf8');
  const agent = arm === 'ND' ? 'ctx-worker-delegating.md' : 'ctx-worker.' + host + '.' + arm + '.md';
  const isN = ['N1', 'N2', 'ND'].includes(arm);
  const put = (p, c) => { mkdirSync(dirname(p), { recursive: true }); writeFileSync(p, c); };
  if (arm === '0') return { repo, store, hooklog, env, cfg: host === 'devin' ? (writeFileSync(join(tmp, 'devin.json'), '{}'), join(tmp, 'devin.json')) : null };
  if (host === 'claude') {
    put(join(repo, '.claude/settings.json'), JSON.stringify({ hooks: {
      PostToolUse: [{ matcher: '*', hooks: [{ type: 'command', command: hookwrap + ' post-tool', timeout: 30 }] }],
      PreToolUse: [{ matcher: 'Read', hooks: [{ type: 'command', command: hookwrap + ' pre-tool', timeout: 15 }] }] } }));
    if (arm === 'S') put(join(repo, '.claude/skills/ctx-optimize-delegate/SKILL.md'), skill);
    if (isN) put(join(repo, '.claude/agents/ctx-worker.md'), readFileSync(join(HERE, 'agents', agent), 'utf8'));
    return { repo, store, hooklog, env, cfg: null };
  }
  const cfg = join(tmp, 'devin.json'); const xdg = join(tmp, 'xdg'); env.XDG_CONFIG_HOME = xdg; // user-level (global) placement
  writeFileSync(cfg, JSON.stringify({ hooks: {
    PostToolUse: [{ matcher: '*', hooks: [{ type: 'command', command: hookwrap + ' post-tool --host devin', timeout: 30 }] }],
    PreToolUse: [{ matcher: 'read', hooks: [{ type: 'command', command: hookwrap + ' pre-tool --host devin', timeout: 15 }] }] } }));
  if (arm === 'S') put(join(xdg, 'devin/skills/ctx-optimize-delegate/SKILL.md'), skill);
  if (isN) put(join(xdg, 'devin/agents/ctx-worker.md'), readFileSync(join(HERE, 'agents', agent), 'utf8'));
  return { repo, store, hooklog, env, cfg };
}
function runProc(cmd, args, o, input, ms) {
  return new Promise(res => {
    const t0 = Date.now(); const p = spawn(cmd, args, { ...o, stdio: ['pipe', 'pipe', 'pipe'] });
    let out = '', err = ''; p.stdout.on('data', d => out += d); p.stderr.on('data', d => err += d);
    const k = setTimeout(() => p.kill('SIGKILL'), ms);
    p.on('close', code => { clearTimeout(k); res({ code, out, err, ms: Date.now() - t0 }); });
    if (input) p.stdin.write(input); p.stdin.end();
  });
}
const readJsonl = f => existsSync(f) ? readFileSync(f, 'utf8').split('\n').filter(Boolean).map(l => { try { return JSON.parse(l); } catch { return null; } }).filter(Boolean) : [];
function parseDevin(exp) {
  if (!exp) return { export: false };
  const steps = exp.steps || [], text = JSON.stringify(steps);
  const calls = []; for (const s of steps) for (const c of s.tool_calls || []) calls.push({ n: c.function_name || c.name, a: JSON.stringify(c.arguments || c.args || {}).slice(0, 400), step: s.step_id });
  const sys = steps.filter(s => s.source === 'system').map(s => (s.message || '').length);
  return { ...parseDevinTokens(exp), model: exp.agent?.model_name, tool_def_count: (exp.agent?.tool_definitions || []).length, tool_def_chars: JSON.stringify(exp.agent?.tool_definitions || []).length, system_msg_chars: sys,
    metrics: exp.final_metrics, calls: calls.map(c => c.n + ':' + (/subagent|run_subagent/.test(c.n || '') ? c.a : '')), 
    agent_called: calls.some(c => /subagent/.test(c.n || '') && /ctx-worker/.test(c.a)),
    skill_called: calls.some(c => /skill/i.test(c.n || '')),
    delegate_run: calls.some(c => /delegate run/.test(c.a)), delegate_verify: calls.some(c => /delegate verify/.test(c.a)), listed_in_prompt: /ctx-worker/.test(sys.length ? JSON.stringify(steps.filter(s => s.source === 'system')) : '') };
}
async function one(t) {
  const tmp = mkdtempSync(join(root, t.id + '-')); const S = setup(t, tmp); const load = loadavg()[0];
  let r, parsed;
  if (host === 'claude') {
    // MODEL / MAXTURNS / BUDGET env override the defaults (haiku, 15, 0.30). --include-partial-messages is REQUIRED for correct output-token counts (see tokens.mjs).
    const args = ['-p', '--model', process.env.MODEL || 'haiku', '--setting-sources', 'project', '--strict-mcp-config', '--permission-mode', 'bypassPermissions', '--max-turns', process.env.MAXTURNS || '15', '--max-budget-usd', process.env.BUDGET || '0.30', '--no-session-persistence', '--output-format', 'stream-json', '--verbose', '--include-partial-messages'];
    r = await runProc('claude', args, { cwd: S.repo, env: S.env }, t.prompt, 900000);
    writeFileSync(join(tmp, 'stream.jsonl'), r.out); parsed = parseClaude(r.out);
  } else {
    const exp = join(tmp, 'export.json');
    const args = ['--config', S.cfg, '--respect-workspace-trust', 'false', '--model', 'swe-2-flash-medium', '--permission-mode', 'dangerous', '-p', t.prompt, '--export', exp];
    r = await runProc('devin', args, { cwd: S.repo, env: S.env }, null, 900000);
    let e = null; try { e = JSON.parse(readFileSync(exp, 'utf8')); } catch {} parsed = parseDevin(e);
  }
  let verify = null; let g = { status: null };
  if (t.dir) { const c = sh('node', [join(HERE, 'large', 'check.mjs'), t.dir, S.repo], { encoding: 'utf8' }); try { verify = JSON.parse(c.stdout); } catch { verify = { ok: false, reasons: ['checker crashed: ' + (c.stderr || '').slice(0, 200)], stats: {} }; } g = { status: verify.ok ? 0 : 1 }; }
  else g = sh('go', ['test', './...'], { cwd: S.repo, env: { ...process.env, GOFLAGS: '-count=1' } });
  const hooks = readJsonl(S.hooklog);
  const compress = readdirSync(S.store).includes('compress.ndjson') ? readJsonl(join(S.store, 'compress.ndjson')) : [];
  const row = { host, arm, id: t.id, label: t.label, kind: t.kind, tier: t.dir ? 'large' : 'small', model_flag: process.env.MODEL || (host === 'claude' ? 'haiku' : 'swe-2-flash-medium'), verify, exit: r.code, wall_ms: r.ms, load1: +load.toFixed(2), go_test_pass: g.status === 0,
    ...parsed, hook_rows: hooks.length, hook_keys: [...new Set(hooks.flatMap(h => Object.keys(h.p || {})))],
    hook_samples: hooks.slice(0, 200).map(h => ({ k: h._hook, tool: h.p?.tool_name, agent_id: h.p?.agent_id, agent_type: h.p?.agent_type, sess: h.p?.session_id ? 1 : 0 })),
    compress_rows: compress.length, compress_agent: compress.filter(c => c.agent_id || c.agent).length, tmp: t.dir ? tmp.split('/').pop() : tmp };
  appendFileSync(outfile, JSON.stringify(row) + '\n');
  console.log(t.id, 'del=', row.delegate_run, 'agent=', row.agent_called, 'pass=', row.go_test_pass, 'cost=', row.cost_usd, 'ms=', row.wall_ms);
}
await startMock();
const q = [...sel]; const n = +par || 1;
await Promise.all(Array.from({ length: n }, async () => { while (q.length) await one(q.shift()); }));
process.exit(0);
