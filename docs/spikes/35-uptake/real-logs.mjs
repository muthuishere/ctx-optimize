// Mine a Claude Code transcript tree and a Devin sessions.db for OUTPUT-token structure. Read-only. No data in this file.
// usage: node real-logs.mjs <claude-projects-dir> <devin-sessions.db> <public.json> [private.json]
// public.json = aggregates only (safe to commit). private.json = per-session detail (ids, project dir names) -> keep local.
import { readFileSync, writeFileSync } from 'node:fs';
import { execSync } from 'node:child_process';
const [CLAUDE, DEVIN, PUB, PRIV] = process.argv.slice(2);
import { price, PRICE as TPRICE, heredocKind } from './tokens.mjs';
// Prices: tokens.mjs (Claude pricing docs page, fetched 2026-11-29). pr() = [input, 5m cache write, cache read, output] per token; 1h write via price()[2].
const PRICE = TPRICE;
const pr = m => { const p = price(m); return [p[0], p[1], p[3], p[4]]; };
const HAIKU_OUT = price('claude-haiku-5-5')[4];
const CPT = { text: 2.8, write: 2.25, tool: 2.4 }; // chars per output token, measured on single-block messages of the real history
const pct = (a, p) => { if (!a.length) return 0; const s = [...a].sort((x, y) => x - y); return s[Math.min(s.length - 1, Math.floor(p * s.length))]; };
const dist = a => ({ n: a.length, p50: pct(a, .5), p90: pct(a, .9), p99: pct(a, .99), max: a.reduce((x, y) => y > x ? y : x, 0), mean: a.length ? Math.round(a.reduce((x, y) => x + y, 0) / a.length) : 0 });
const CATS = ['write_new', 'edit', 'notebook_edit', 'bash_heredoc_write', 'bash_interpreter_stdin', 'bash_message_heredoc', 'bash_other', 'subagent_prompt', 'thinking', 'text', 'other_tool'];
const SINCE = process.argv[6] || ''; const toolTok = {}; const gseen = new Set(); let dupIds = 0, mismatch = 0, mismatchN = 0;
const lines = s => s ? s.split('\n').length : 0;
const ext = p => { const m = /\.([A-Za-z0-9]+)$/.exec(p || ''); return m ? m[1].toLowerCase() : ''; };
function ftype(p, size) {
  const b = (p || '').toLowerCase(), e = ext(b);
  if (/(_test\.|\.test\.|\.spec\.|\/tests?\/|\/test_|^test_|__tests__)/.test(b)) return 'test';
  if (['md', 'mdx', 'rst', 'txt', 'adoc'].includes(e)) return 'docs';
  if (['csv', 'ndjson', 'jsonl', 'tsv', 'parquet', 'svg'].includes(e) || (e === 'json' && size > 20000)) return 'data';
  if (['json', 'yaml', 'yml', 'toml', 'ini', 'env', 'cfg', 'conf', 'lock', 'xml', 'plist', 'gitignore'].includes(e) || /(^|\/)(dockerfile|makefile|taskfile)/.test(b)) return 'config';
  if (['html', 'css', 'scss'].includes(e)) return 'markup_style';
  return e ? 'code' : 'other';
}
function weekOf(ts) { const d = new Date(ts); if (isNaN(d)) return 'unknown'; const t = new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate())); const day = (t.getUTCDay() + 6) % 7; t.setUTCDate(t.getUTCDate() - day); return t.toISOString().slice(0, 10); }

// ---------- Claude ----------
const files = execSync(`find -L ${JSON.stringify(CLAUDE)} -name '*.jsonl'`, { maxBuffer: 1 << 30 }).toString().trim().split('\n');
const msgs = []; // {sid,proj,model,side,ts,out,in,cw,cr,cats:{},writes:[{kind,lines,bytes,type,tokEst,later}] ,nblocks, files}
const sessions = new Map(); const fileFirst = new Map();
for (const f of files) {
  let t; try { t = readFileSync(f, 'utf8'); } catch { continue; }
  const proj = f.slice(CLAUDE.length).split('/').filter(Boolean)[0] || '';
  const byId = new Map(); const order = []; let firstPrompt = null; const nl0 = t.indexOf('\n');
  for (const l of t.split('\n')) {
    if (!l) continue; let j; try { j = JSON.parse(l); } catch { continue; }
    if (j.type === 'user' && firstPrompt === null && typeof j.message?.content === 'string') firstPrompt = j.message.content.slice(0, 400);
    if (j.type !== 'assistant' || !j.message?.id) continue;
    const m = j.message; let r = byId.get(m.id);
    if (!r) { r = { id: m.id, sid: j.sessionId || f, proj, model: m.model, side: !!j.isSidechain, ts: j.timestamp, u: {}, blocks: [], seen: new Set(), idx: order.length }; byId.set(m.id, r); order.push(r); }
    const u = m.usage || {};
    for (const k of ['output_tokens', 'input_tokens', 'cache_creation_input_tokens', 'cache_read_input_tokens']) r.u[k] = Math.max(r.u[k] || 0, u[k] || 0);
    if (u.cache_creation) { r.u.w5 = Math.max(r.u.w5 || 0, u.cache_creation.ephemeral_5m_input_tokens || 0); r.u.w1 = Math.max(r.u.w1 || 0, u.cache_creation.ephemeral_1h_input_tokens || 0); }
    for (const c of m.content || []) { const key = c.id || (c.type + ':' + (c.text || c.thinking || '').length + ':' + (c.signature || '').length); if (r.seen.has(key)) continue; r.seen.add(key); r.blocks.push(c); }
  }
  // per-file ordered list gives "later requests" for re-read estimate
  const n = order.length;
  order.forEach((r, i) => {
    const out = r.u.output_tokens || 0; if (!r.model || r.model === '<synthetic>') return; if (gseen.has(r.id)) { dupIds++; return; } gseen.add(r.id);
    const cats = Object.fromEntries(CATS.map(c => [c, 0])); const sz = []; let tot = 0; const writes = [];
    for (const c of r.blocks) {
      let cat, size, info = null, toolName = null;
      if (c.type === 'thinking') { cat = 'thinking'; size = (c.thinking || '').length ? c.thinking.length / 3.0 : (c.signature || '').length / 6.5; }
      else if (c.type === 'redacted_thinking') { cat = 'thinking'; size = (c.data || '').length / 6.5; }
      else if (c.type === 'text') { cat = 'text'; size = (c.text || '').length / CPT.text; }
      else if (c.type === 'tool_use') {
        const inp = c.input || {}; size = (JSON.stringify(inp).length) / CPT.tool + 8; toolName = c.name;
        if (c.name === 'Write') { cat = 'write_new'; size = size - 8; size = JSON.stringify(inp).length / CPT.write + 8; info = { kind: 'write', path: inp.file_path, body: inp.content || '' }; }
        else if (c.name === 'Edit') { cat = 'edit'; size = JSON.stringify(inp).length / CPT.write + 8; info = { kind: 'edit', path: inp.file_path, body: inp.new_string || '' }; }
        else if (c.name === 'MultiEdit') { cat = 'edit'; size = JSON.stringify(inp).length / CPT.write + 8; info = { kind: 'edit', path: inp.file_path, body: (inp.edits || []).map(e => e.new_string || '').join('\n') }; }
        else if (c.name === 'NotebookEdit') cat = 'notebook_edit';
        else if (c.name === 'Bash') { const cmd = inp.command || ''; const hk = heredocKind(cmd); if (hk === 'file') { cat = 'bash_heredoc_write'; size = JSON.stringify(inp).length / CPT.write + 8; info = { kind: 'bash', path: '', body: cmd }; } else if (hk === 'interpreter') cat = 'bash_interpreter_stdin'; else if (hk === 'message') cat = 'bash_message_heredoc'; else cat = 'bash_other'; }
        else if (c.name === 'Agent' || c.name === 'Task') cat = 'subagent_prompt';
        else cat = 'other_tool';
      } else { cat = 'other_tool'; size = JSON.stringify(c).length; }
      sz.push({ cat, size: size || 0, info, toolName }); tot += size || 0;
    }
    if (tot > 0 && out >= 50) { mismatchN++; const rt = out / tot; if (rt > 3 || rt < 1 / 3) mismatch++; }
    if (tot > 0) for (const s of sz) { const tk = out * s.size / tot; cats[s.cat] += tk; if (s.cat === 'other_tool' || s.cat === 'bash_other') toolTok[s.toolName || s.cat] = (toolTok[s.toolName || s.cat] || 0) + tk; if (s.info) writes.push({ kind: s.info.kind, lines: lines(s.info.body), bytes: s.info.body.length, type: s.info.kind === 'bash' ? 'bash' : ftype(s.info.path, s.info.body.length), tok: tk, later: n - i - 1, path: s.info.path || '' }); }
    else if (out) cats.other_tool += out;
    const sid = r.sid;
    msgs.push({ sid, proj, model: r.model, side: r.side, ts: r.ts, out, inp: r.u.input_tokens || 0, cw5: r.u.w5 ?? (r.u.cache_creation_input_tokens || 0), cw1: r.u.w1 || 0, cr: r.u.cache_read_input_tokens || 0, cats, writes, nwr: writes.filter(w => w.kind !== 'bash').length, fileKey: f });
  });
  fileFirst.set(f, firstPrompt);
  if (order.length) for (const r of order) { const s = sessions.get(r.sid) || { proj, first: firstPrompt, n: 0 }; s.n++; if (firstPrompt && !s.first) s.first = firstPrompt; sessions.set(r.sid, s); }
}
if (SINCE) { let k = 0; for (const m of msgs) if (m.ts >= SINCE) msgs[k++] = m; msgs.length = k; }
function cost(m) { const p = pr(m.model), p1 = price(m.model)[2]; return { in: m.inp * p[0], cw: m.cw5 * p[1] + m.cw1 * p1, cr: m.cr * p[2], out: m.out * p[3] }; }
const A = { host: 'claude', window_since: SINCE || 'all history', duplicate_message_ids_dropped_across_files: dupIds, messages_whose_estimated_block_tokens_differ_from_logged_output_by_over_3x: +(mismatch / (mismatchN || 1)).toFixed(4), price_table_usd_per_mtok_input_w5m_w1h_read_output: Object.fromEntries(Object.entries(PRICE)), messages: msgs.length, sessions: sessions.size, files: files.length };
// (a) distributions
const byModel = {}; for (const m of msgs) (byModel[m.model] ||= []).push(m);
A.a_per_message_output = { all: dist(msgs.map(m => m.out)), by_model: Object.fromEntries(Object.entries(byModel).map(([k, v]) => [k, dist(v.map(m => m.out))])), main_thread: dist(msgs.filter(m => !m.side).map(m => m.out)), sidechain: dist(msgs.filter(m => m.side).map(m => m.out)) };
const sess = {}; for (const m of msgs) { const s = sess[m.sid] ||= { out: 0, models: {} }; s.out += m.out; s.models[m.model] = (s.models[m.model] || 0) + m.out; }
const sessModel = {}; for (const s of Object.values(sess)) { const top = Object.entries(s.models).sort((a, b) => b[1] - a[1])[0][0]; (sessModel[top] ||= []).push(s.out); }
A.a_per_session_output = { all: dist(Object.values(sess).map(s => s.out)), by_dominant_model: Object.fromEntries(Object.entries(sessModel).map(([k, v]) => [k, dist(v)])) };
A.a_threshold_counts = Object.fromEntries([500, 1000, 2000, 4000, 8000, 16000].map(t => [t, { messages: msgs.filter(m => m.out >= t).length, share_of_all_output_tokens: +(msgs.filter(m => m.out >= t).reduce((a, m) => a + m.out, 0) / msgs.reduce((a, m) => a + m.out, 0)).toFixed(4) }]));
// (b) top 1%
const sorted = [...msgs].sort((a, b) => b.out - a.out); const top = sorted.slice(0, Math.ceil(msgs.length * .01));
const catSum = ms => { const o = Object.fromEntries(CATS.map(c => [c, 0])); for (const m of ms) for (const c of CATS) o[c] += m.cats[c]; return o; };
const share = o => { const t = Object.values(o).reduce((a, b) => a + b, 0) || 1; return Object.fromEntries(Object.entries(o).map(([k, v]) => [k, +(v / t).toFixed(4)])); };
A.b_top1pct = { n: top.length, min_out: top.at(-1)?.out, share_of_all_output_tokens: +(top.reduce((a, m) => a + m.out, 0) / msgs.reduce((a, m) => a + m.out, 0)).toFixed(4), category_share: share(catSum(top)), single_dominant_category: Object.fromEntries(CATS.map(c => [c, +(top.filter(m => m.cats[c] / (m.out || 1) > .5).length / top.length).toFixed(4)])) };
const top5 = msgs.filter(m => m.out >= 4000); A.b_msgs_ge_4000 = { n: top5.length, category_share: share(catSum(top5)) };
// (c) totals by category and cost
const tot = catSum(msgs); A.c_total_output_tokens = { all: Math.round(msgs.reduce((a, m) => a + m.out, 0)), by_category: Object.fromEntries(Object.entries(tot).map(([k, v]) => [k, Math.round(v)])), share: share(tot) };
let C = { in: 0, cw: 0, cr: 0, out: 0 }; const catCost = Object.fromEntries(CATS.map(c => [c, 0]));
for (const m of msgs) { const c = cost(m); for (const k in C) C[k] += c[k]; const p = pr(m.model)[3]; for (const k of CATS) catCost[k] += m.cats[k] * p; }
const totalCost = C.in + C.cw + C.cr + C.out;
A.c_cost_usd = { total: +totalCost.toFixed(2), output: +C.out.toFixed(2), fresh_input: +C.in.toFixed(2), cache_write: +C.cw.toFixed(2), cache_read: +C.cr.toFixed(2), output_share_of_total: +(C.out / totalCost).toFixed(4), cache_read_share_of_total: +(C.cr / totalCost).toFixed(4), by_category_output_usd: Object.fromEntries(Object.entries(catCost).map(([k, v]) => [k, +v.toFixed(2)])), by_category_share_of_output_cost: share(catCost), by_category_share_of_total_cost: Object.fromEntries(Object.entries(catCost).map(([k, v]) => [k, +(v / totalCost).toFixed(4)])) };
// per model cost
A.c_by_model = Object.fromEntries(Object.entries(byModel).map(([k, v]) => { const c = { in: 0, cw: 0, cr: 0, out: 0 }; for (const m of v) { const x = cost(m); for (const q in c) c[q] += x[q]; } const t = c.in + c.cw + c.cr + c.out; return [k, { msgs: v.length, out_tokens: v.reduce((a, m) => a + m.out, 0), total_usd: +t.toFixed(2), output_share: t ? +(c.out / t).toFixed(3) : 0 }]; }));
// (d) Write/Edit sizes
const W = msgs.flatMap(m => m.writes.filter(w => w.kind !== 'bash').map(w => ({ ...w, model: m.model, side: m.side })));
A.d_write_edit = { calls: W.length, write_calls: W.filter(w => w.kind === 'write').length, edit_calls: W.filter(w => w.kind === 'edit').length,
  write_lines: dist(W.filter(w => w.kind === 'write').map(w => w.lines)), write_bytes: dist(W.filter(w => w.kind === 'write').map(w => w.bytes)), edit_lines: dist(W.filter(w => w.kind === 'edit').map(w => w.lines)), edit_bytes: dist(W.filter(w => w.kind === 'edit').map(w => w.bytes)),
  files_per_message_among_writing_messages: dist(msgs.filter(m => m.nwr).map(m => m.nwr)),
  by_file_type: Object.fromEntries(['code', 'test', 'docs', 'config', 'data', 'markup_style', 'other'].map(k => { const s = W.filter(w => w.type === k); return [k, { calls: s.length, out_tokens: Math.round(s.reduce((a, w) => a + w.tok, 0)), median_lines: pct(s.map(w => w.lines), .5) }]; })) };
// shapes of write-heavy sessions
const perSess = new Map(); for (const m of msgs) { if (!m.nwr && !m.writes.length) continue; const s = perSess.get(m.fileKey) || { proj: m.proj, tok: 0, writeNew: 0, edits: 0, files: new Set(), types: {}, lines: 0, out: 0, msgs: 0 }; for (const w of m.writes) { if (w.kind === 'bash') { s.tok += w.tok; continue; } s.tok += w.tok; s.lines += w.lines; s.files.add(w.path); s.types[w.type] = (s.types[w.type] || 0) + w.lines; if (w.kind === 'write') s.writeNew++; else s.edits++; } perSess.set(m.fileKey, s); s.side = m.side; }
for (const m of msgs) { const s = perSess.get(m.fileKey); if (s) { s.out += m.out; s.msgs++; } }
const KW = { migration: /migrat|rename|replace all|across the (repo|codebase)|upgrade/i, tests: /\btests?\b|coverage|spec\b/i, docs: /\bdocs?\b|readme|documentation/i, scaffold: /scaffold|from scratch|new (project|service|app)|bootstrap|build (a|an|the) /i, refactor: /refactor|restructure|split|extract/i };
function shape(s, first) { const T = s.types, tl = Object.values(T).reduce((a, b) => a + b, 0) || 1; const kw = Object.keys(KW).filter(k => first && KW[k].test(first));
  if ((T.test || 0) / tl > .5) return 'tests'; if ((T.docs || 0) / tl > .5) return 'docs'; if (s.edits >= 25 && s.files.size >= 10 && s.edits > 2 * s.writeNew) return kw.includes('refactor') ? 'refactor' : 'migration_or_refactor_edits';
  if (s.writeNew >= 6 && s.files.size >= 6) return 'scaffold_many_files'; if (s.writeNew >= 1 && s.edits > s.writeNew * 2) return 'implement_then_iterate'; if (s.writeNew >= 1) return 'few_new_files'; return s.tok > 0 && s.files.size === 0 ? 'bash_heredoc_only' : 'edit_only_small'; }
const shapes = {}; const heavy = [...perSess.entries()].sort((a, b) => b[1].tok - a[1].tok);
const heavyTop = heavy.slice(0, Math.ceil(heavy.length * .1));
for (const [sid, s] of heavyTop) { const k = shape(s, fileFirst.get(sid)); const o = shapes[k] ||= { sessions: 0, write_out_tokens: 0, lines: 0, files: 0 }; o.sessions++; o.write_out_tokens += Math.round(s.tok); o.lines += s.lines; o.files += s.files.size; }
const allShapes = {}; for (const [sid, s] of heavy) { const k = shape(s, fileFirst.get(sid)) + (s.side ? ' [subagent run]' : ' [main thread]'); const o = allShapes[k] ||= { runs: 0, write_out_tokens: 0, lines: [], files: [] }; o.runs++; o.write_out_tokens += Math.round(s.tok); o.lines.push(s.lines); o.files.push(s.files.size); }
for (const o of Object.values(allShapes)) { o.lines_p50 = pct(o.lines, .5); o.lines_p90 = pct(o.lines, .9); o.files_p50 = pct(o.files, .5); o.files_p90 = pct(o.files, .9); delete o.lines; delete o.files; }
A.d_all_write_runs_by_shape = { note: 'unit = one transcript file = one main-thread session or one subagent run', runs_with_writes: perSess.size, shapes: allShapes };
A.d_heavy_session_shapes = { unit: 'transcript file (main session or subagent run)', sessions_with_writes: perSess.size, heavy_set: 'top 10% of runs by Write/Edit/heredoc output tokens', n: heavyTop.length, shapes, median_files_per_heavy_session: pct(heavyTop.map(([, s]) => s.files.size), .5), median_write_lines_per_heavy_session: pct(heavyTop.map(([, s]) => s.lines), .5), median_share_of_session_output_that_is_writing: +pct(heavyTop.map(([, s]) => s.out ? s.tok / s.out : 0), .5).toFixed(3) };
// (e) sidechain share
const bigM = msgs.filter(m => m.out >= 2000);
A.e_sidechain = { all_msgs_share: +(msgs.filter(m => m.side).length / msgs.length).toFixed(4), output_token_share: +(msgs.filter(m => m.side).reduce((a, m) => a + m.out, 0) / msgs.reduce((a, m) => a + m.out, 0)).toFixed(4),
  top1pct_in_sidechain_share: +(top.filter(m => m.side).length / top.length).toFixed(4), msgs_ge_2000_in_sidechain_share: +(bigM.filter(m => m.side).length / bigM.length).toFixed(4),
  top1pct_by_model: Object.fromEntries(Object.entries(top.reduce((a, m) => ((a[m.model + (m.side ? ' (sidechain)' : ' (main)')] = (a[m.model + (m.side ? ' (sidechain)' : ' (main)')] || 0) + 1), a), {})).sort((a, b) => b[1] - a[1])),
  write_edit_out_tokens_sidechain_share: +(W.filter(w => w.side).reduce((a, w) => a + w.tok, 0) / (W.reduce((a, w) => a + w.tok, 0) || 1)).toFixed(4) };
// (f) upper bound
const first = msgs.map(m => m.ts).filter(Boolean).sort()[0], last = msgs.map(m => m.ts).filter(Boolean).sort().at(-1); const weeks = Math.max(1, (new Date(last) - new Date(first)) / 6048e5);
A.other_tool_and_bash_other_top_by_output_tokens = Object.entries(toolTok).sort((a, b) => b[1] - a[1]).slice(0, 12).map(([k, v]) => [k, Math.round(v)]);
A.history = { first_day: first?.slice(0, 10), last_day: last?.slice(0, 10), weeks: +weeks.toFixed(1) };
A.f_upper_bound = {};
for (const N of [50, 100, 200]) { let outSaved = 0, reread = 0, cwSaved = 0, nCalls = 0, toks = 0;
  for (const m of msgs) { const p = pr(m.model); if (!p[3]) continue; for (const w of m.writes) { if (w.lines <= N) continue; nCalls++; toks += w.tok; outSaved += w.tok * (p[3] - HAIKU_OUT); cwSaved += w.tok * p[1]; reread += w.tok * w.later * p[2]; } }
  A.f_upper_bound['lines_gt_' + N] = { calls: nCalls, out_tokens: Math.round(toks), output_cost_moved_total_usd: +outSaved.toFixed(2), reread_input_cost_total_usd: +reread.toFixed(2), first_write_cache_creation_usd: +cwSaved.toFixed(2), per_week_output_cost_moved_usd: +(outSaved / weeks).toFixed(2), per_week_reread_input_usd: +((reread + cwSaved) / weeks).toFixed(2), upper_bound_share_of_total_cost: +((outSaved + reread + cwSaved) / totalCost).toFixed(4),
    note: 'reread = tokens x later assistant requests in the same transcript x cache-read price of the parent model; an UPPER bound (ignores compaction, which drops them, and ignores that a delegating parent still holds a summary)' }; }
// multi-file / large-file writing (owner focus): a run = transcript file; multi-file = >=3 distinct files written by Write/Edit in that run
const runFiles = new Map(); for (const m of msgs) for (const w of m.writes) if (w.kind !== 'bash') { const x = runFiles.get(m.fileKey) || new Set(); x.add(w.path); runFiles.set(m.fileKey, x); }
const multi = new Set([...runFiles].filter(([, v]) => v.size >= 3).map(([k]) => k));
let wAll = 0, wMulti = 0, wLarge = 0, wMultiCost = 0, wAllCost = 0, rrMulti = 0, nMultiCalls = 0, wBash = 0;
for (const m of msgs) { const p = pr(m.model), p1 = price(m.model)[2]; for (const w of m.writes) { wAll += w.tok; wAllCost += w.tok * p[3]; if (w.kind === 'bash') wBash += w.tok; if (w.lines >= 100) wLarge += w.tok; if (multi.has(m.fileKey)) { wMulti += w.tok; wMultiCost += w.tok * p[3]; rrMulti += w.tok * (p[1] + w.later * p[2]); nMultiCalls++; } } }
const totOut = msgs.reduce((a, m) => a + m.out, 0) || 1;
A.g_writing_focus = { note: 'write tokens = Write + Edit + heredoc-to-file output tokens (apportioned)', all_write_tokens: Math.round(wAll), write_share_of_output_tokens: +(wAll / totOut).toFixed(4), write_output_cost_usd: +wAllCost.toFixed(2), write_output_cost_share_of_output_cost: +(wAllCost / C.out).toFixed(4), write_output_cost_share_of_total_cost: +(wAllCost / totalCost).toFixed(4), heredoc_file_write_share_of_write_tokens: +(wBash / wAll).toFixed(4), large_file_writes_ge_100_lines_share_of_write_tokens: +(wLarge / wAll).toFixed(4),
  multi_file_runs: { runs_with_ge3_files: multi.size, of_runs_with_writes: runFiles.size, share_of_write_tokens: +(wMulti / wAll).toFixed(4), share_of_all_output_tokens: +(wMulti / totOut).toFixed(4), output_cost_usd: +wMultiCost.toFixed(2), share_of_total_cost: +(wMultiCost / totalCost).toFixed(4), reread_plus_first_write_input_usd_upper_bound: +rrMulti.toFixed(2), delegate_all_to_haiku_saves_output_usd: +(wMultiCost - (wMulti * HAIKU_OUT)).toFixed(2) } };
// weekly series
const wk = {}; for (const m of msgs) { const w = weekOf(m.ts); const o = wk[w] ||= { out: 0, big_ge_4000: 0, write_edit: 0 }; o.out += m.out; if (m.out >= 4000) o.big_ge_4000++; o.write_edit += m.cats.write_new + m.cats.edit + m.cats.bash_heredoc_write; }
A.weekly = Object.fromEntries(Object.entries(wk).sort().map(([k, v]) => [k, { out_tokens: Math.round(v.out), msgs_ge_4000: v.big_ge_4000, writing_share: +(v.write_edit / (v.out || 1)).toFixed(3) }]));
// thinking visibility sanity: chars per output token among messages with only text/thinking
const hid = msgs.filter(m => m.cats.thinking > 0); A.note_thinking = { messages_with_thinking_blocks: hid.length };

// ---------- Devin ----------
const q = sql => JSON.parse(execSync(`sqlite3 -readonly -json ${JSON.stringify(DEVIN)} ${JSON.stringify(sql)}`, { maxBuffer: 1 << 30 }).toString() || '[]');
const rows = q("select n.session_id sid, s.model model, s.working_directory wd, n.created_at ts, json_extract(n.chat_message,'$.metadata.metrics.output_tokens') out, json_extract(n.chat_message,'$.metadata.metrics.input_tokens') inp, length(coalesce(json_extract(n.chat_message,'$.content'),'')) tl, length(coalesce(json_extract(n.chat_message,'$.thinking'),'')) thl, json_extract(n.chat_message,'$.tool_calls') tcs from message_nodes n join sessions s on s.id=n.session_id where json_extract(n.chat_message,'$.role')='assistant'");
const dm = [];
for (const r of rows) { const out = r.out || 0; const cats = Object.fromEntries(CATS.map(c => [c, 0])); const sz = []; let tot = 0; const writes = [];
  if (r.thl) { sz.push({ cat: 'thinking', size: r.thl }); tot += r.thl; } if (r.tl) { sz.push({ cat: 'text', size: r.tl }); tot += r.tl; }
  let tcs = []; try { tcs = typeof r.tcs === 'string' ? JSON.parse(r.tcs) : (r.tcs || []); } catch {}
  for (const c of tcs || []) { const a = c.arguments || {}; const size = JSON.stringify(a).length + (c.name || '').length; let cat = 'other_tool', info = null;
    if (c.name === 'write') { cat = 'write_new'; info = { kind: 'write', path: a.file_path || a.path, body: a.content || '' }; } else if (c.name === 'edit') { cat = 'edit'; info = { kind: 'edit', path: a.file_path || a.path, body: a.new_string || a.new_str || a.replacement || JSON.stringify(a) }; }
    else if (c.name === 'exec') { const cmd = a.command || a.cmd || ''; if (heredocKind(String(cmd)) === 'file') { cat = 'bash_heredoc_write'; info = { kind: 'bash', path: '', body: String(cmd) }; } else cat = 'bash_other'; }
    else if (c.name === 'run_subagent') cat = 'subagent_prompt';
    sz.push({ cat, size, info }); tot += size; }
  if (tot > 0) for (const s of sz) { const tk = out * s.size / tot; cats[s.cat] += tk; if (s.info) writes.push({ kind: s.info.kind, lines: lines(s.info.body), bytes: s.info.body.length, type: s.info.kind === 'bash' ? 'bash' : ftype(s.info.path, s.info.body.length), tok: tk }); } else if (out) cats.other_tool += out;
  dm.push({ sid: r.sid, model: r.model || '(unknown)', out, cats, writes }); }
const dByModel = {}; for (const m of dm) (dByModel[m.model] ||= []).push(m);
const dTop = [...dm].sort((a, b) => b.out - a.out).slice(0, Math.ceil(dm.length * .01)); const dTot = catSum(dm);
const dsess = {}; for (const m of dm) dsess[m.sid] = (dsess[m.sid] || 0) + m.out;
const DW = dm.flatMap(m => m.writes.filter(w => w.kind !== 'bash'));
A.devin = { assistant_messages: dm.length, sessions: Object.keys(dsess).length, cost: 'free model (no USD)', a_per_message_output: { all: dist(dm.map(m => m.out)), by_model: Object.fromEntries(Object.entries(dByModel).map(([k, v]) => [k, dist(v.map(m => m.out))])) }, a_per_session_output: dist(Object.values(dsess)),
  b_top1pct: { n: dTop.length, min_out: dTop.at(-1)?.out, share_of_all_output_tokens: +(dTop.reduce((a, m) => a + m.out, 0) / (dm.reduce((a, m) => a + m.out, 0) || 1)).toFixed(4), category_share: share(catSum(dTop)) },
  c_total_output_tokens: { all: dm.reduce((a, m) => a + m.out, 0), by_category: Object.fromEntries(Object.entries(dTot).map(([k, v]) => [k, Math.round(v)])), share: share(dTot) },
  d_write_edit: { calls: DW.length, write_lines: dist(DW.filter(w => w.kind === 'write').map(w => w.lines)), edit_lines: dist(DW.filter(w => w.kind === 'edit').map(w => w.lines)), by_file_type: Object.fromEntries(['code', 'test', 'docs', 'config', 'data', 'markup_style', 'other'].map(k => { const s = DW.filter(w => w.type === k); return [k, { calls: s.length, out_tokens: Math.round(s.reduce((a, w) => a + w.tok, 0)) }]; })) },
  e_subagent_calls: dm.reduce((a, m) => a + (m.cats.subagent_prompt > 0 ? 1 : 0), 0) };
writeFileSync(PUB, JSON.stringify(A, null, 1));
if (PRIV) { const P = { top_write_heavy_runs: heavy.slice(0, 25).map(([sid, s]) => ({ file: sid.split('/').slice(-3).join('/'), project_dir: s.proj, subagent: !!s.side, write_out_tokens: Math.round(s.tok), files: s.files.size, write_lines: s.lines, writeNew: s.writeNew, edits: s.edits, shape: shape(s, fileFirst.get(sid)) })), top_sessions_by_output: Object.entries(sess).sort((a, b) => b[1].out - a[1].out).slice(0, 25).map(([sid, s]) => ({ sid, project_dir: sessions.get(sid)?.proj, out: s.out })) }; writeFileSync(PRIV, JSON.stringify(P, null, 1)); }
console.log('ok', msgs.length, 'msgs', sessions.size, 'sessions');
