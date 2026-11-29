// Spike #35 harness. usage: node run.mjs <claude|devin> <B|S|N|N2> <pos|neg|all> <limit|0> <par> <outfile> [workdir]
// Every run: fresh temp repo/store/config; hooks logged via hookwrap.sh. Auth only comes from the host's own login.
import { spawn, spawnSync } from 'node:child_process';
import { mkdtempSync, mkdirSync, writeFileSync, readFileSync, appendFileSync, existsSync, copyFileSync, cpSync, readdirSync, rmSync } from 'node:fs';
import { tmpdir, loadavg, homedir, userInfo } from 'node:os';
import { join, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { createHash } from 'node:crypto';
import { DatabaseSync } from 'node:sqlite';
import { parseClaudeStream as parseClaude, parseDevinTokens } from './tokens.mjs';
import { materialize } from './large/build.mjs';
import { collectExternal } from './arms/external/collect.mjs';
const HERE = dirname(fileURLToPath(import.meta.url));
const [host, arm, set, limit, par, outfile, workdir] = process.argv.slice(2);
const TASKS = JSON.parse(readFileSync(join(HERE, process.env.TASKS_FILE || 'tasks.json'), 'utf8')).tasks;
// arms pilot: TASKS_FILE=pilot-tasks.json, TASKIDS=P1,P2 (prefix filter), REPS=2, MODEL/MAXTURNS/BUDGET/TIMEOUT_MS, DEVIN_MODEL; arms R1 H1 H2 H3 A1 W1 (+ N2 from arms/) are built from arms/ (see arms/README.md)
const ARMKIT = ['N2', 'R1', 'R1L', 'H1', 'H1x', 'H2', 'H3', 'A1', 'W1', 'G1', 'T1', 'D1', 'X1', 'X2', 'X3', 'F0', 'F1', 'F2', 'F3', 'F4'].includes(process.argv[3]) && (!!process.env.TASKS_FILE || set === 'large');
const PILOT_ARMS = ARMKIT;
const TIMEOUT = +(process.env.TIMEOUT_MS || 900000);
const FIX = JSON.parse(readFileSync(join(HERE, 'fixtures.json'), 'utf8'));
// large tier: one dir per task under large/ (task.json + seed/ or gen.mjs + hidden/ checks). set=large selects it; ONLY=id,id filters; REPS=n repeats each task.
const LARGE = readdirSync(join(HERE, 'large')).filter(d => existsSync(join(HERE, 'large', d, 'task.json'))).sort().map(d => ({ ...JSON.parse(readFileSync(join(HERE, 'large', d, 'task.json'), 'utf8')), dir: join(HERE, 'large', d) }));
let sel = set === 'large' ? LARGE.filter(t => !process.env.ONLY || process.env.ONLY.split(',').includes(t.id)) : TASKS.filter(t => (set === 'all' || (set === 'pos') === (t.label === 'positive')) && (!process.env.TASKIDS || process.env.TASKIDS.split(',').some(p => t.id.startsWith(p))));
if (set === 'large' && +(process.env.REPS || 1) > 1) sel = Array.from({ length: +process.env.REPS }, () => sel).flat();
if (process.env.SKIPDONE && existsSync(process.env.SKIPDONE)) { const done = new Set(readFileSync(process.env.SKIPDONE, 'utf8').split('\n').filter(Boolean).map(l => JSON.parse(l).id)); const reps = +(process.env.REPS || 1); sel = sel.filter(t => reps > 1 ? !Array.from({ length: reps }, (_, i) => t.id + '~r' + (i + 1)).every(x => done.has(x)) : !done.has(t.id)); globalThis.__done = done; }
if (+limit) { // spread across kinds
  const by = {}; sel.forEach(t => (by[t.kind] ||= []).push(t));
  const out = []; for (let i = 0; out.length < +limit && i < 40; i++) for (const k in by) if (by[k][i] && out.length < +limit) out.push(by[k][i]);
  sel = out;
}
{ const reps = +(process.env.REPS || 1); if (reps > 1) sel = sel.flatMap(t => Array.from({ length: reps }, (_, i) => ({ ...t, id: t.id + '~r' + (i + 1) }))); if (globalThis.__done) sel = sel.filter(t => !globalThis.__done.has(t.id)); }
const root = workdir || mkdtempSync(join(tmpdir(), 'uptake-'));
mkdirSync(root, { recursive: true });
function sh(cmd, args, o = {}) { return spawnSync(cmd, args, { encoding: 'utf8', ...o }); }
function buildRepo(t, dir) {
  if (t.dir) return materialize(t.dir, dir);
  mkdirSync(dir, { recursive: true });
  if (t.files) { for (const [p, c] of Object.entries(t.files)) { mkdirSync(dirname(join(dir, p)), { recursive: true }); writeFileSync(join(dir, p), c); } }
  else writeFileSync(join(dir, 'go.mod'), 'module fx\n\ngo 1.21\n');
  const put = (p, kind) => {
    mkdirSync(join(dir, p.name), { recursive: true });
    writeFileSync(join(dir, p.name, p.name + '_test.go'), p.test);
    if (kind === 'implement') return;
    writeFileSync(join(dir, p.name, p.name + '.go'), kind === 'test-fix' ? p.impl.replace(p.bug[0], () => p.bug[1]) : p.impl);
  };
  if (t.files) {} else if (t.pkg) put(FIX.find(p => p.name === t.pkg), t.kind); else FIX.forEach(p => put(p, 'ok'));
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
  if (ARMKIT) return setupKit(t, tmp, repo, store, hooklog, env, hookwrap);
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
// ---- arms pilot (see arms/README.md): N2 base agent + R1 rule file / H1 H2 H3 hooks / A1 system prompt / W1 deny-new-file hook
// ---- external-writer arms (arms/external/README.md): X1 direct CLI rule, X2 shim agent -> askx-writer, X3 delegate run. WRITER=haiku|qwen picks the askx profile.
function setupExternal(t, tmp, repo, store, hooklog, env, hookwrap) {
  const XD = join(HERE, 'arms', 'external'); const WR = process.env.WRITER || 'haiku'; const key = (WR === 'qwen' || WR === 'glm') ? 'OPENROUTER_API_KEY' : 'ANTHROPIC_API_KEY';
  const askxhome = join(tmp, 'askxhome'), whome = join(tmp, 'whome'), wlog = join(tmp, 'wlog'), bin = join(tmp, 'bin');
  for (const d of [join(whome, 'tmp'), askxhome, wlog, bin]) mkdirSync(d, { recursive: true });
  copyFileSync(join(XD, 'profiles.yaml'), join(askxhome, 'profiles.yaml'));
  const OC = { ocglm: 'opencode-go/glm-5.3', ockimi: 'opencode-go/kimi-k3.1-pro', ocqwen: 'opencode-go/qwen3.8-max' }[WR];
  writeFileSync(join(bin, 'askx-writer'), '#!/bin/sh\nexec node ' + join(XD, OC ? 'opencode-writer.mjs' : 'askx-writer.mjs') + ' "$@"\n', { mode: 0o755 });
  if (OC) Object.assign(env, { WRITER_MODEL: OC, REAL_HOME: process.env.HOME });
  const where = c => (spawnSync('sh', ['-c', 'command -v ' + c], { encoding: 'utf8' }).stdout || '').trim().replace(/\/[^/]*$/, '');
  Object.assign(env, { PATH: bin + ':' + process.env.PATH, WRITER_KEY: key, WRITER_PROFILE: WR, ASKX_BIN: process.env.ASKX_BIN, ASKX_HOME: askxhome, WRITER_HOME: whome, WRITER_LOG_DIR: wlog,
    WRITER_PATH: [WR.startsWith('oc') ? process.env.HOME + '/.opencode/bin' : '', where('go'), where('node'), '/usr/bin', '/bin'].filter(Boolean).join(':'), BASH_DEFAULT_TIMEOUT_MS: '480000', BASH_MAX_TIMEOUT_MS: '600000' });
  const put = (p, c) => { mkdirSync(dirname(p), { recursive: true }); writeFileSync(p, c); };
  const cmd = (c, timeout) => ({ type: 'command', command: c, timeout });
  put(join(repo, '.claude/settings.json'), JSON.stringify({ hooks: { PostToolUse: [{ matcher: '*', hooks: [cmd(hookwrap + ' post-tool', 30)] }], PreToolUse: [{ matcher: 'Read', hooks: [cmd(hookwrap + ' pre-tool', 15)] }] } }));
  if (arm === 'X3') {
    const q = WR === 'qwen';
    writeFileSync(join(store, 'config.yaml'), 'worker:\n  base_url: ' + (q ? 'https://openrouter.ai/api/v1' : 'https://api.anthropic.com') + '\n  style: ' + (q ? 'openai' : 'anthropic') + '\n  model: ' + (q ? 'qwen/qwen3-coder-next' : 'claude-haiku-5-5') + '\n  api_key_env: ' + key + '\n  max_turns: 30\n  allow_shell: true\n  shell_allow: ["go test", "go vet", "go build", "gofmt", "node check_docs.mjs", "ls", "cat"]\n');
    writeFileSync(join(bin, 'delegate-writer'), '#!/bin/sh\nexec node ' + join(XD, 'delegate-writer.mjs') + ' "$@"\n', { mode: 0o755 });
    Object.assign(env, { CTX_BIN: process.env.CTX_BIN });
  }
  if (arm === 'X2') put(join(repo, '.claude/agents/ctx-worker.md'), readFileSync(join(XD, 'ctx-worker.x2.md'), 'utf8'));
  put(join(repo, 'CLAUDE.md'), readFileSync(join(XD, arm === 'X2' ? 'rule-x2.md' : arm === 'X3' ? 'rule-x3.md' : 'rule-x1.md'), 'utf8').trim() + '\n');
  return { repo, store, hooklog, env, cfg: null, extraArgs: [], armlog: null, wlog };
}
function setupKit(t, tmp, repo, store, hooklog, env, hookwrap) {
  if (arm.startsWith('X')) return setupExternal(t, tmp, repo, store, hooklog, env, hookwrap);
  const ARMX = { F1: 'R1', F2: 'H1x', F3: 'D1' }[arm] || arm; // devin-free cells: F1 = R1, F2 = H1x, F3 = D1 (same kit, free parent model via DEVIN_MODEL, child via DEVIN_CHILD_MODEL); F0 stock; F4 external writer
  const AR = join(HERE, 'arms'); const armlog = join(tmp, 'arm.ndjson'); env.ARMLOG = armlog;
  const put = (p, c) => { mkdirSync(dirname(p), { recursive: true }); writeFileSync(p, c); };
  const hostFlag = host === 'devin' ? ' --host devin' : '';
  const nodeHook = (f) => 'node ' + join(AR, 'hooks', f) + hostFlag;
  const rule = readFileSync(join(AR, 'rule-' + host + '.md'), 'utf8').trim();
  const cmd = (c, timeout) => ({ type: 'command', command: c, timeout });
  const post = [{ matcher: '*', hooks: [cmd(hookwrap + ' post-tool' + hostFlag, 30)] }];
  const pre = [{ matcher: host === 'devin' ? 'read' : 'Read', hooks: [cmd(hookwrap + ' pre-tool' + hostFlag, 15)] }];
  const hooks = { PostToolUse: post, PreToolUse: pre };
  if (ARMX === 'H1') hooks.UserPromptSubmit = [{ hooks: [cmd(nodeHook('h1-rule.mjs'), 10)] }];
  if (ARMX === 'H1x') hooks.UserPromptSubmit = [{ hooks: [cmd(nodeHook('h1-rule.mjs') + ' --exact', 10)] }];
  if (ARMX === 'H2') hooks.UserPromptSubmit = [{ hooks: [cmd(nodeHook('h2-jevx.mjs'), 30)] }];
  if (ARMX === 'H3') post.push({ matcher: '*', hooks: [cmd(nodeHook('h3-postwrite.mjs'), 10)] });
  if (ARMX === 'W1') pre.push({ matcher: 'Write|Bash', hooks: [cmd(nodeHook('w1-pretool.mjs'), 10)] });
  let agentSrc = readFileSync(join(AR, 'ctx-worker.' + host + '.md'), 'utf8');
  if (host === 'devin' && process.env.DEVIN_CHILD_MODEL) agentSrc = agentSrc.replace(/^model: .*$/m, 'model: ' + process.env.DEVIN_CHILD_MODEL);
  let cfg = null, extraArgs = [];
  let settingSources = 'project';
  if (host === 'claude' && ARMX === 'G1') {
    // global-only: rule line + agent + hooks live in a temp CLAUDE_CONFIG_DIR; NOTHING in the project. Auth = the host's OAuth token, read from the keychain into the child env only (never printed or written).
    const cd = join(tmp, 'cfg'); env.CLAUDE_CONFIG_DIR = cd; settingSources = 'user';
    put(join(cd, 'CLAUDE.md'), rule + '\n'); put(join(cd, 'agents/ctx-worker.md'), agentSrc);
    put(join(cd, 'settings.json'), JSON.stringify({ hooks })); put(join(cd, '.claude.json'), JSON.stringify({ hasCompletedOnboarding: true }));
    const svc = 'Claude Code-credentials-' + createHash('sha256').update(process.env.HOST_CLAUDE_CONFIG_DIR || join(homedir(), '.claude')).digest('hex').slice(0, 8);
    const k = sh('security', ['find-generic-password', '-s', svc, '-a', process.env.USER || userInfo().username, '-w']);
    try { env.CLAUDE_CODE_OAUTH_TOKEN = JSON.parse(k.stdout).claudeAiOauth.accessToken; } catch { throw new Error('cannot read host OAuth token for G1'); }
  } else if (host === 'claude') {
    put(join(repo, '.claude/settings.json'), JSON.stringify({ hooks }));
    put(join(repo, '.claude/agents/ctx-worker.md'), agentSrc);
    if (ARMX === 'T1') extraArgs = ['--plugin-dir', join(AR, 'mods/describe-r1')]; // tool.describe mod; no CLAUDE.md line
    if (ARMX === 'R1') put(join(repo, 'CLAUDE.md'), rule + '\n');
    if (ARMX === 'R1L') put(join(repo, 'CLAUDE.md'), readFileSync(join(AR, 'claude-md-realistic.md'), 'utf8').replace('__RULE__', rule));
    if (ARMX === 'A1') extraArgs = ['--append-system-prompt', rule];
  } else {
    const xdg = join(tmp, 'xdg'); env.XDG_CONFIG_HOME = xdg; cfg = join(tmp, 'devin.json');
    writeFileSync(cfg, JSON.stringify(arm === 'F0' ? {} : { hooks }));
    if (arm !== 'F0' && arm !== 'F4') put(join(xdg, 'devin/agents/ctx-worker.md'), agentSrc);
    if (arm === 'F4') { // external writer: no native profile; shim on PATH; rule line in the project AGENTS.md
      const XD = join(AR, 'external'), wlog = join(tmp, 'wlog'), bin = join(tmp, 'bin'); mkdirSync(wlog, { recursive: true }); mkdirSync(bin, { recursive: true });
      writeFileSync(join(bin, 'askx-writer'), '#!/bin/sh\nexec node ' + join(XD, 'opencode-writer.mjs') + ' "$@"\n', { mode: 0o755 });
      const where = c => (spawnSync('sh', ['-c', 'command -v ' + c], { encoding: 'utf8' }).stdout || '').trim().replace(/\/[^/]*$/, '');
      Object.assign(env, { PATH: bin + ':' + process.env.PATH, WRITER_MODEL: process.env.WRITER_MODEL || 'opencode-go/glm-5.3', REAL_HOME: process.env.HOME, WRITER_LOG_DIR: wlog, WRITER_PATH: [process.env.HOME + '/.opencode/bin', where('go'), where('node'), '/usr/bin', '/bin'].filter(Boolean).join(':'), WRITER_TIMEOUT_MS: process.env.WRITER_TIMEOUT_MS || '420000' });
      put(join(repo, 'AGENTS.md'), readFileSync(join(XD, 'rule-f4.md'), 'utf8').trim() + '\n');
      return { repo, store, hooklog, env, cfg, extraArgs, armlog, settingSources, wlog };
    }
    if (ARMX === 'D1') put(join(xdg, 'devin/AGENTS.md'), rule + '\n'); // user-level rule file ($XDG_CONFIG_HOME/devin/AGENTS.md, verified loaded by probe); nothing in the project
    if (ARMX === 'R1') put(join(repo, 'AGENTS.md'), rule + '\n');
    if (ARMX === 'R1L') put(join(repo, 'AGENTS.md'), readFileSync(join(AR, 'claude-md-realistic.md'), 'utf8').replace('__RULE__', rule));
  }
  return { repo, store, hooklog, env, cfg, extraArgs, armlog, settingSources };
}
function runCheck(t, repo) {
  if (!t.check) return {};
  const c = sh('sh', ['-c', t.check], { cwd: repo, env: { ...process.env, GOFLAGS: '-count=1' }, timeout: 180000 });
  const prot = (t.protect || []).map(p => { try { return readFileSync(join(repo, p), 'utf8') === t.files[p]; } catch { return false; } });
  return { check_pass: c.status === 0, protect_ok: prot.every(Boolean), check_tail: ((c.stdout || '') + (c.stderr || '')).slice(-300) };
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
  const res = new Map(); for (const st of steps) for (const o of (st.observation?.results || [])) res.set(o.source_call_id, String(o.content ?? ''));
  const all = []; for (const st of steps) for (const c of st.tool_calls || []) all.push({ c, step: st.step_id });
  const sub_calls = all.filter(x => x.c.function_name === 'run_subagent').map(({ c }) => { const a = c.arguments || {}, r = res.get(c.tool_call_id) || ''; return { profile: a.profile, bg: !!a.is_background, task_chars: String(a.task || '').length, result_chars: r.length, result_head: r.slice(0, 60), err: /error|failed|not found|unknown profile/i.test(r.slice(0, 200)) }; });
  const wi = all.findIndex(x => x.c.function_name === 'exec' && /askx-writer/.test(JSON.stringify(x.c.arguments || {})));
  const writer_calls = all.filter(x => x.c.function_name === 'exec' && /askx-writer/.test(JSON.stringify(x.c.arguments || {}))).map(({ c }) => { const r = res.get(c.tool_call_id) || ''; return { timeout: c.arguments?.timeout ?? c.arguments?.timeout_ms ?? null, bg: !!c.arguments?.is_background, result_chars: r.length, ok: /"status":"ok"/.test(r), result_head: r.slice(0, 80) }; });
  const parent_writes_after_writer = wi < 0 ? null : all.slice(wi + 1).filter(x => ['write', 'edit'].includes(x.c.function_name)).length;
  const parent_writes_before_writer = wi < 0 ? null : all.slice(0, wi).filter(x => ['write', 'edit'].includes(x.c.function_name)).length;
  const tool_errors = [...res.values()].filter(r => /^(error|failed)|exit code: [1-9]/i.test(r.slice(0, 80))).length;
  return { ...parseDevinTokens(exp), sub_calls, writer_calls, parent_writes_after_writer, parent_writes_before_writer, tool_errors, writer_called: writer_calls.length > 0, parent_write_calls: all.filter(x => ['write', 'edit'].includes(x.c.function_name)).length, model: exp.agent?.model_name, tool_def_count: (exp.agent?.tool_definitions || []).length, tool_def_chars: JSON.stringify(exp.agent?.tool_definitions || []).length, system_msg_chars: sys,
    metrics: exp.final_metrics, calls: calls.map(c => c.n + ':' + (/subagent|run_subagent/.test(c.n || '') ? c.a : '')), 
    agent_called: calls.some(c => /subagent/.test(c.n || '') && /ctx-worker/.test(c.a)),
    skill_called: calls.some(c => /skill/i.test(c.n || '')),
    delegate_run: calls.some(c => /delegate run/.test(c.a)), delegate_verify: calls.some(c => /delegate verify/.test(c.a)), listed_in_prompt: /ctx-worker/.test(sys.length ? JSON.stringify(steps.filter(s => s.source === 'system')) : '') };
}
// Devin: the export holds the PARENT only; each assistant node in ~/.local/share/devin/cli/sessions.db carries metadata.metrics + generation_model, and subagent_heads names the child chains. Read from a COPY, read-only.
function devinUsage(sid, tmp) {
  try {
    const db0 = join(process.env.XDG_DATA_HOME || join(process.env.HOME, '.local/share'), 'devin/cli/sessions.db'); const cp = join(tmp, 'sessions-copy.db');
    for (const s of ['', '-wal', '-shm']) if (existsSync(db0 + s)) copyFileSync(db0 + s, cp + s);
    const db = new DatabaseSync(cp, { readOnly: true }); try {
    const nodes = db.prepare('select node_id,parent_node_id,chat_message from message_nodes where session_id=?').all(sid);
    const heads = db.prepare('select agent_id,chain_node_id from subagent_heads where session_id=?').all(sid);
    const byId = new Map(nodes.map(n => [n.node_id, n])); const childNodes = new Set();
    for (const h of heads) for (let id = h.chain_node_id; id != null && byId.has(id); id = byId.get(id).parent_node_id) childNodes.add(id);
    const seen = new Map(); // message_id -> {child, m, model}; compaction copies share the message_id
    for (const n of nodes) { let c; try { c = JSON.parse(n.chat_message); } catch { continue; } const m = c.metadata?.metrics; if (c.role !== 'assistant' || !m) continue;
      const prev = seen.get(c.message_id); seen.set(c.message_id, { child: childNodes.has(n.node_id) || prev?.child, m, model: c.metadata.generation_model }); }
    const sum = () => ({ calls: 0, input: 0, cache_read: 0, cache_write: 0, output: 0, model: null });
    const out = { parent: sum(), child: sum() };
    for (const v of seen.values()) { const o = out[v.child ? 'child' : 'parent']; o.calls++; o.input += v.m.input_tokens || 0; o.cache_read += v.m.cache_read_tokens || 0; o.cache_write += v.m.cache_creation_tokens || 0; o.output += v.m.output_tokens || 0; o.model = v.model; }
    const prof = nodes.some(n => n.chat_message.includes('Available subagent profiles') && n.chat_message.includes('ctx-worker'));
    return { dv_usage: out, dv_child_heads: heads.length, dv_profile_listed: prof };
    } finally { db.close(); for (const s of ['', '-wal', '-shm']) rmSync(cp + s, { force: true }); } // the copy is ~390 MB: never keep it
  } catch (err) { return { dv_usage_error: String(err).slice(0, 120) }; }
}
async function one(t) {
  const tmp = mkdtempSync(join(root, t.id + '-')); const S = setup(t, tmp); const load = loadavg()[0];
  let r, parsed, retried = 0;
  if (host === 'claude') {
    // MODEL / MAXTURNS / BUDGET env override the defaults (haiku, 15, 0.30). --include-partial-messages is REQUIRED for correct output-token counts (see tokens.mjs).
    const args = ['-p', '--model', process.env.MODEL || 'haiku', '--setting-sources', S.settingSources || 'project', '--strict-mcp-config', '--permission-mode', 'bypassPermissions', '--max-turns', process.env.MAXTURNS || '15', '--max-budget-usd', process.env.BUDGET || '0.30', '--no-session-persistence', '--output-format', 'stream-json', '--verbose', '--include-partial-messages', ...(S.extraArgs || [])];
    r = await runProc('claude', args, { cwd: S.repo, env: S.env }, t.prompt, TIMEOUT);
    writeFileSync(join(tmp, 'stream.jsonl'), r.out); parsed = parseClaude(r.out);
  } else {
    const exp = join(tmp, 'export.json');
    const args = ['--config', S.cfg, '--respect-workspace-trust', 'false', '--model', process.env.DEVIN_MODEL || 'swe-2-flash-medium', '--permission-mode', 'dangerous', '-p', t.prompt, '--export', exp];
    for (let tries = 0; ; tries++) { // free-model rate limit ("Reached free model rate limit ... reset in N minutes"): wait it out and retry the same run; those attempts are not rows
      r = await runProc('devin', args, { cwd: S.repo, env: S.env }, null, TIMEOUT);
      const lim = /free model rate limit|rate limit/i.test(r.out + r.err) && r.ms < 60000;
      if (!lim || tries >= 12) break;
      const m = /reset in (\d+) minute/.exec(r.out + r.err); await new Promise(res => setTimeout(res, ((m ? +m[1] : 2) + 1) * 60000)); retried = (typeof retried === 'number' ? retried : 0) + 1;
    }
    let e = null; try { e = JSON.parse(readFileSync(exp, 'utf8')); } catch {} parsed = parseDevin(e);
    if (e?.session_id) Object.assign(parsed, devinUsage(e.session_id, tmp));
    if (S.wlog) { // F4: the writer's own log (aggregates only: tokens, wall ms, tool counts, files written)
      const logs = existsSync(S.wlog) ? readdirSync(S.wlog).filter(f => /^askx-\d+\.json$/.test(f)).map(f => { try { const j = JSON.parse(readFileSync(join(S.wlog, f), 'utf8')); const rs = j.result || {}; return { ms: j.ms, exit: j.exit, status: rs.status, turns: rs.turns, usage: rs.usage, tool_failures: rs.tool_failures, files: (rs.files || []).length, error: rs.error }; } catch { return null; } }).filter(Boolean) : [];
      parsed.writer_logs = logs; parsed.writer_model = S.env.WRITER_MODEL;
    }
  }
  let verify = null; let g = { status: null };
  if (t.dir && ARMKIT) for (const p of ['CLAUDE.md', 'AGENTS.md', '.claude']) rmSync(join(S.repo, p), { recursive: true, force: true }); // arm kit files are not the model's work: keep them out of the checker's changed-files count
  if (t.dir) { const c = sh('node', [join(HERE, 'large', 'check.mjs'), t.dir, S.repo], { encoding: 'utf8' }); try { verify = JSON.parse(c.stdout); } catch { verify = { ok: false, reasons: ['checker crashed: ' + (c.stderr || '').slice(0, 200)], stats: {} }; } g = { status: verify.ok ? 0 : 1 }; }
  else if (t.files) g = { status: null };
  else g = sh('go', ['test', './...'], { cwd: S.repo, env: { ...process.env, GOFLAGS: '-count=1' } });
  const chk = runCheck(t, S.repo); const armrows = S.armlog ? readJsonl(S.armlog) : [];
  const hooks = readJsonl(S.hooklog);
  const compress = readdirSync(S.store).includes('compress.ndjson') ? readJsonl(join(S.store, 'compress.ndjson')) : [];
  if (host === 'devin' && /rate limit/i.test(r.out + r.err)) { rmSync(tmp, { recursive: true, force: true }); return 'retry'; } // rate-limited attempt: not a row
  const row = { host, arm, id: t.id, label: t.label, kind: t.kind, tier: t.dir ? 'large' : 'small', model_flag: process.env.MODEL || (host === 'claude' ? 'haiku' : 'swe-2-flash-medium'), verify, exit: r.code, wall_ms: r.ms, rl_retries: retried, rate_limited: /rate limit/i.test(r.out + r.err), load1: +load.toFixed(2), go_test_pass: g.status === 0, parent_model: host === 'claude' ? (process.env.MODEL || 'haiku') : (process.env.DEVIN_MODEL || 'swe-2-flash-medium'), ...chk, arm_rows: armrows,
    ...parsed, hook_rows: hooks.length, hook_keys: [...new Set(hooks.flatMap(h => Object.keys(h.p || {})))],
    hook_samples: hooks.slice(0, 200).map(h => ({ k: h._hook, tool: h.p?.tool_name, agent_id: h.p?.agent_id, agent_type: h.p?.agent_type, sess: h.p?.session_id ? 1 : 0 })),
    ...(S.wlog ? { writer: process.env.WRITER || 'haiku', ext: collectExternal(S.wlog, S.repo, process.env.WRITER || 'haiku') } : {}), compress_rows: compress.length, compress_agent: compress.filter(c => c.agent_id || c.agent).length, tmp: t.dir ? tmp.split('/').pop() : tmp };
  appendFileSync(outfile, JSON.stringify(row) + '\n');
  if (process.env.RM_TMP) rmSync(tmp, { recursive: true, force: true }); // disk rule: the per-run dir goes as soon as its row is written
  console.log(t.id, 'agent=', row.agent_called, 'check=', row.check_pass, 'prot=', row.protect_ok, 'stop=', row.stop, 'cost=', row.cost_usd, 'ms=', row.wall_ms);
}
await startMock();
const q = [...sel]; const n = +par || 1;
await Promise.all(Array.from({ length: n }, async () => { const tries = {}; while (q.length) { const t = q.shift(); if (await one(t) === 'retry' && (tries[t.id] = (tries[t.id] || 0) + 1) <= 4) { console.log('rate-limited, requeue', t.id); await new Promise(r => setTimeout(r, 150000)); q.push(t); } } }));
process.exit(0);
