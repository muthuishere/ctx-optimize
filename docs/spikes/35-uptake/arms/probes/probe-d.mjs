// PROBE D runner: node probe-d.mjs <variant: control|rewrite|bgonly|deny> <run#> <outfile>   (Devin, free models only, temp XDG_CONFIG_HOME)
import { mkdtempSync, mkdirSync, writeFileSync, readFileSync, appendFileSync, existsSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os'; import { join, dirname } from 'node:path'; import { spawnSync } from 'node:child_process'; import { fileURLToPath } from 'node:url'; import { DatabaseSync } from 'node:sqlite';
const HERE = dirname(fileURLToPath(import.meta.url)); const [variant, run, outfile] = process.argv.slice(2);
const P = process.env.PARENT_MODEL || 'swe-2-1-medium', W = process.env.CHILD_MODEL || 'swe-2-flash-medium';
const tmp = mkdtempSync(join(tmpdir(), 'probed-')); const repo = join(tmp, 'repo'); const xdg = join(tmp, 'xdg'); mkdirSync(repo, { recursive: true });
const put = (p, c) => { mkdirSync(dirname(p), { recursive: true }); writeFileSync(p, c); };
const agent = (n, m) => put(join(xdg, 'devin/agents/' + n + '.md'), '---\nname: ' + n + '\ndescription: "Writes small files from a spec. Use when asked."\nmodel: ' + m + '\n---\n\nYou write the files you are asked to write, exactly as specified, then reply with one short line listing the paths.\n');
agent('probe-a', P); agent('probe-cheap', W);
const log = join(tmp, 'hook.ndjson'); const cfg = join(tmp, 'devin.json');
writeFileSync(cfg, JSON.stringify(variant === 'control' ? { hooks: { PreToolUse: [{ matcher: 'run_subagent', hooks: [{ type: 'command', command: 'node ' + join(HERE, 'hook-d.mjs') + ' log', timeout: 10 }] }] } } : { hooks: { PreToolUse: [{ matcher: 'run_subagent', hooks: [{ type: 'command', command: 'node ' + join(HERE, 'hook-d.mjs') + ' ' + variant, timeout: 10 }] }] } }));
spawnSync('git', ['init', '-q'], { cwd: repo });
const prompt = 'Use the probe-a subagent to create three small files in this directory: a.txt containing the word alpha, b.txt containing beta, c.txt containing gamma. When it is done, reply with DONE and the list of files.';
const exp = join(tmp, 'export.json'); const t0 = Date.now();
let r, tries = 0; do { if (tries) spawnSync('sleep', ['180']); r = spawnSync('devin', ['--config', cfg, '--respect-workspace-trust', 'false', '--model', P, '--permission-mode', 'dangerous', '-p', prompt, '--export', exp], { cwd: repo, env: { ...process.env, XDG_CONFIG_HOME: xdg, PROBE_LOG: log }, encoding: 'utf8', input: '', timeout: 480000 }); } while (/rate limit/i.test((r.stdout || '') + (r.stderr || '')) && ++tries < 10);
const row = { host: 'devin', variant, run: +run, exit: r.status, ms: Date.now() - t0, parent_model_flag: P, stderr_tail: /rate limit/i.test((r.stdout || '') + (r.stderr || '')) ? 'RATE LIMITED' : undefined };
row.hook = existsSync(log) ? readFileSync(log, 'utf8').split('\n').filter(Boolean).map(l => JSON.parse(l)) : [];
row.files = ['a.txt', 'b.txt', 'c.txt', 'result.txt'].filter(f => existsSync(join(repo, f))); row.result_txt = existsSync(join(repo, 'result.txt')) ? readFileSync(join(repo, 'result.txt'), 'utf8').slice(0, 80) : null;
let e = null; try { e = JSON.parse(readFileSync(exp, 'utf8')); } catch {}
if (e) {
  const res = new Map(); for (const s of e.steps) for (const o of (s.observation?.results || [])) res.set(o.source_call_id, String(o.content ?? ''));
  row.parent_calls = []; for (const s of e.steps) for (const c of s.tool_calls || []) row.parent_calls.push({ n: c.function_name, args: c.function_name === 'run_subagent' ? { profile: c.arguments.profile, is_background: c.arguments.is_background, task_tail: String(c.arguments.task || '').slice(-120), task_chars: String(c.arguments.task || '').length } : undefined, result_head: c.function_name === 'run_subagent' ? (res.get(c.tool_call_id) || '').slice(0, 400) : undefined });
  row.parent_final = e.steps.filter(s => s.source === 'agent' && s.message).slice(-1)[0]?.message?.slice(0, 300);
  try {
    const db = new DatabaseSync(join(process.env.XDG_DATA_HOME || join(process.env.HOME, '.local/share'), 'devin/cli/sessions.db'), { readOnly: true });
    const nodes = db.prepare('select node_id,parent_node_id,chat_message from message_nodes where session_id=?').all(e.session_id);
    const heads = db.prepare('select agent_id,chain_node_id from subagent_heads where session_id=?').all(e.session_id);
    const byId = new Map(nodes.map(n => [n.node_id, n])); row.children = [];
    for (const h of heads) { const chain = []; for (let id = h.chain_node_id; id != null && byId.has(id); id = byId.get(id).parent_node_id) chain.unshift(JSON.parse(byId.get(id).chat_message));
      const users = chain.filter(m => m.role === 'user'); const asst = chain.filter(m => m.role === 'assistant');
      const txt = m => typeof m.content === 'string' ? m.content : JSON.stringify(m.content);
      row.children.push({ agent_id: h.agent_id, models: [...new Set(asst.map(m => m.metadata?.generation_model).filter(Boolean))], n_assistant: asst.length, task_has_marker: users.some(m => /MARKER-7f3/.test(txt(m))), first_user_head: users[0] ? txt(users[0]).slice(0, 200) : null, profile_hint: chain.some(m => /probe-cheap/.test(txt(m))) ? 'probe-cheap' : chain.some(m => /probe-a/.test(txt(m))) ? 'probe-a' : null, out_tokens: asst.reduce((a, m) => a + (m.metadata?.metrics?.output_tokens || 0), 0) }); }
    const pm = nodes.map(n => JSON.parse(n.chat_message)).filter(m => m.role === 'assistant'); row.all_models_in_session = [...new Set(pm.map(m => m.metadata?.generation_model).filter(Boolean))];
    db.close();
  } catch (err) { row.db_error = String(err).slice(0, 150); }
}
appendFileSync(outfile, JSON.stringify(row) + '\n'); rmSync(tmp, { recursive: true, force: true });
console.log(variant, run, 'exit', r.status, 'files', row.files.join(','), 'children', (row.children || []).length);
