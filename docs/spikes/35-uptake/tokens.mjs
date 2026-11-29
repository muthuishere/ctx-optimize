// Shared token accounting for #35 (Claude stream-json). No data here.
// WHY: in stream-json the `assistant` events carry a usage snapshot taken at message START (output_tokens is a few tokens),
// and one event is emitted per content block. The FINAL per-message usage only arrives in the `message_delta` stream_event
// (needs --include-partial-messages) and includes output_tokens_details.thinking_tokens. Summing those equals result.usage.
// USD per MTok from the Claude pricing docs page (about-claude/pricing), fetched 2026-11-29: [input, 5m write, 1h write, cache read, output].
export const PRICE = {
  'claude-haiku-5-5': [0.1, 0.125, 0.2, 0.01, 0.5], // <=100k-prompt tier
  'claude-sonnet-5-5': [2, 2.5, 4, 0.1, 10], 'claude-sonnet-5': [2, 2.5, 4, 0.2, 10], 'claude-sonnet-4-6': [3, 3.75, 6, 0.3, 15],
  'claude-opus-5-5': [4, 5, 8, 0.2, 20], 'claude-opus-5': [5, 6.25, 10, 0.5, 25], 'claude-opus-4-8': [5, 6.25, 10, 0.5, 25],
  'claude-fable-5-2': [8, 10, 16, 0.2, 40], 'claude-fable-5-1': [10, 12.5, 20, 0.25, 50], 'claude-fable-5': [10, 12.5, 20, 1, 50],
};
export const price = (m, promptTokens = 0) => (m === 'claude-haiku-5-5' && promptTokens > 100000 ? [0.5, 0.625, 1, 0.05, 2.5] : (PRICE[m] || [0, 0, 0, 0, 0])).map(x => x * 1e-6); // haiku 5.5 has a >100k-prompt tier
// chars per output token measured on 18k single-text and 474 single-Write messages of real history (median 2.8 and 2.25)
const CPT = { text: 2.8, write: 2.25, tool: 2.4 };
export const CATS = ['write_new', 'edit', 'bash_heredoc_write', 'bash_other', 'subagent_prompt', 'thinking', 'text', 'other_tool'];
const lines = s => (s ? s.split('\n').length : 0);
const ext = p => { const m = /\.([A-Za-z0-9]+)$/.exec(p || ''); return m ? m[1].toLowerCase() : ''; };
export function heredocKind(cmd) {
  const c = cmd || '';
  if (!/<<-?\s*['"]?\w+['"]?/.test(c)) return /(\bcat|\btee|\bprintf|\becho)\b[^|\n]*>>?\s*[\w./~$"'-]+/.test(c) && c.length > 600 ? 'file' : null;
  if (/(\bcat|\btee)\b[^\n<]*>>?\s*[\w./~$"'{}-]+\s*<<|<<[^\n]*\n[\s\S]*$/.test(c) && /(\bcat\b|\btee\b)[^\n]*(>>?|\btee\b)[^\n]*<<|(\bcat\b|\btee\b)\s*<<[^\n]*>>?\s*\S+/.test(c)) return 'file';
  if (/\b(python3?|node|ruby|perl|sh|bash|zsh|psql|sqlite3|go run|deno|bun)\b[^\n]*<<|<<[^\n]*\|\s*(python|node)/.test(c)) return 'interpreter';
  if (/git\s+commit|gh\s+(pr|issue)|-m\s+"\$\(cat/.test(c)) return 'message';
  return 'other_heredoc';
}
// returns the row fields derived from one claude stream-json output
export function parseClaudeStream(out) {
  const ev = out.split('\n').filter(Boolean).map(l => { try { return JSON.parse(l); } catch { return null; } }).filter(Boolean);
  const init = ev.find(e => e.type === 'system' && e.subtype === 'init') || {};
  const result = ev.find(e => e.type === 'result') || {};
  const msgs = new Map(); const order = []; const cur = {}; // cur[parentKey] = id of the message currently streaming
  const get = (id, parent, model) => { let m = msgs.get(id); if (!m) { m = { id, parent: parent || null, model, final: null, blocks: [], seen: new Set(), idx: order.length }; msgs.set(id, m); order.push(m); } return m; };
  for (const e of ev) {
    const pk = e.parent_tool_use_id || '';
    if (e.type === 'stream_event') {
      const s = e.event;
      if (s.type === 'message_start') { cur[pk] = s.message.id; get(s.message.id, e.parent_tool_use_id, s.message.model).start = s.message.usage; }
      else if (s.type === 'message_delta' && cur[pk]) get(cur[pk], e.parent_tool_use_id).final = s.usage;
    } else if (e.type === 'assistant') {
      const m = get(e.message.id, e.parent_tool_use_id, e.message.model); m.model = e.message.model || m.model; m.snap = e.message.usage;
      for (const c of e.message.content || []) { const key = c.id || c.type + ':' + (c.text || c.thinking || '').length; if (m.seen.has(key)) continue; m.seen.add(key); m.blocks.push(c); }
    }
  }
  const tools = []; for (const m of order) for (const c of m.blocks) if (c.type === 'tool_use') tools.push({ id: c.id, name: c.name, input: c.input, parent: m.parent, seq: tools.length });
  for (const e of ev) if (e.type === 'user' && Array.isArray(e.message?.content)) for (const c of e.message.content) if (c.type === 'tool_result') { const t = tools.find(x => x.id === c.tool_use_id); if (t) { t.error = !!c.is_error; t.bytes = JSON.stringify(c.content ?? '').length; } }
  const partial = order.every(m => m.final); // false when run without --include-partial-messages: falls back to stale snapshots
  const per = []; const total = { out: 0, think: 0, in: 0, cw5: 0, cw1: 0, cr: 0 }; const cost = { out: 0, in: 0, cw: 0, cr: 0 };
  const catTok = Object.fromEntries(CATS.map(c => [c, 0])); const writes = []; const parentIdx = order.filter(m => !m.parent);
  for (const m of order) {
    const u = m.final || m.snap || {}; const outT = u.output_tokens || 0, th = u.output_tokens_details?.thinking_tokens || 0;
    const cc = u.iterations?.[0]?.cache_creation || {}; const cw5 = cc.ephemeral_5m_input_tokens ?? (cc.ephemeral_1h_input_tokens === undefined ? u.cache_creation_input_tokens || 0 : 0), cw1 = cc.ephemeral_1h_input_tokens || 0;
    const inT = u.input_tokens || 0, cr = u.cache_read_input_tokens || 0; const p = price(m.model, inT + cw5 + cw1 + cr);
    const c = { out: outT * p[4], in: inT * p[0], cw: cw5 * p[1] + cw1 * p[2], cr: cr * p[3] };
    for (const k in cost) cost[k] += c[k]; total.out += outT; total.think += th; total.in += inT; total.cw5 += cw5; total.cw1 += cw1; total.cr += cr;
    // non-thinking tokens are apportioned over text/tool_use blocks by calibrated size/chars-per-token weights; thinking is exact
    const est = []; for (const b of m.blocks) {
      if (b.type === 'thinking' || b.type === 'redacted_thinking') continue;
      if (b.type === 'text') est.push({ cat: 'text', e: (b.text || '').length / CPT.text });
      else if (b.type === 'tool_use') { const inp = b.input || {}; const sz = JSON.stringify(inp).length; let cat = 'other_tool', info = null, cpt = CPT.tool;
        if (b.name === 'Write') { cat = 'write_new'; cpt = CPT.write; info = { kind: 'write', path: inp.file_path, body: inp.content || '' }; }
        else if (b.name === 'Edit' || b.name === 'MultiEdit') { cat = 'edit'; cpt = CPT.write; info = { kind: 'edit', path: inp.file_path, body: b.name === 'Edit' ? (inp.new_string || '') : (inp.edits || []).map(x => x.new_string || '').join('\n') }; }
        else if (b.name === 'Bash') { const k = heredocKind(inp.command); if (k === 'file') { cat = 'bash_heredoc_write'; cpt = CPT.write; info = { kind: 'bash', path: '', body: inp.command || '' }; } else cat = 'bash_other'; }
        else if (b.name === 'Agent' || b.name === 'Task') cat = 'subagent_prompt';
        est.push({ cat, e: sz / cpt + 8, info }); }
      else est.push({ cat: 'other_tool', e: JSON.stringify(b).length / CPT.tool });
    }
    const nonThink = Math.max(0, outT - th), tot = est.reduce((a, x) => a + x.e, 0);
    catTok.thinking += th;
    const later = m.parent ? 0 : parentIdx.length - parentIdx.indexOf(m) - 1;
    for (const x of est) { const tk = tot ? nonThink * x.e / tot : 0; catTok[x.cat] += tk;
      if (x.info) writes.push({ kind: x.info.kind, ext: ext(x.info.path), lines: lines(x.info.body), bytes: x.info.body.length, tok: Math.round(tk), later, p: m.parent ? 1 : 0, reread_usd: +(tk * later * p[3]).toFixed(8), write_usd: +(tk * p[4]).toFixed(8) }); }
    per.push({ parent: m.parent ? 1 : 0, model: m.model, out: outT, think: th, in: inT, cw5, cw1, cr, stale_out: m.snap?.output_tokens ?? null });
  }
  const ru = result.usage || {}; const mu = Object.values(result.modelUsage || {});
  const resOut = mu.length ? mu.reduce((a, x) => a + (x.outputTokens || 0), 0) : ru.output_tokens ?? null;
  const resCost = result.total_cost_usd ?? null; const sumCost = cost.out + cost.in + cost.cw + cost.cr;
  const u = x => (x.in || 0) + (x.cw5 || 0) + (x.cw1 || 0) + (x.cr || 0);
  const par = per.filter(x => !x.parent);
  const first = par[0] || {};
  const byModel = {}; for (const x of per) { const k = (x.parent ? 'child:' : 'parent:') + x.model; const b = byModel[k] ||= { prompt: 0, out: 0, msgs: 0 }; b.prompt += u(x); b.out += x.out; b.msgs++; }
  const isDel = t => /delegate run/.test(JSON.stringify(t.input)) && t.name === 'Bash';
  const sub = tools.some(t => t.parent);
  return {
    model: init.model, init_tools: (init.tools || []).length, init_agents: init.agents, init_skills: init.skills, init_mcp: init.mcp_servers,
    first_req: { total: u(first), fresh: first.in || 0, cache_create: (first.cw5 || 0) + (first.cw1 || 0), cache_read: first.cr || 0 },
    parent_tokens: { prompt: par.reduce((a, x) => a + u(x), 0), out: par.reduce((a, x) => a + x.out, 0), turns: par.length },
    tok: { partial_events: partial, out: total.out, thinking: total.think, fresh_in: total.in, cache_write_5m: total.cw5, cache_write_1h: total.cw1, cache_read: total.cr, by_category: Object.fromEntries(Object.entries(catTok).map(([k, v]) => [k, Math.round(v)])) },
    cost_split_usd: { output: +cost.out.toFixed(6), fresh_in: +cost.in.toFixed(6), cache_write: +cost.cw.toFixed(6), cache_read: +cost.cr.toFixed(6), sum: +sumCost.toFixed(6) },
    reconcile: { result_output_tokens: resOut, summed_output_tokens: total.out, output_err: resOut ? +((total.out - resOut) / resOut).toFixed(5) : null, result_cost_usd: resCost, summed_cost_usd: +sumCost.toFixed(6), cost_err: resCost ? +((sumCost - resCost) / resCost).toFixed(5) : null, stale_assistant_event_output_sum: per.reduce((a, x) => a + (x.stale_out || 0), 0) },
    writes, cost_usd: resCost, duration_ms: result.duration_ms ?? null, num_turns: result.num_turns ?? null, stop: result.subtype,
    tools: tools.map(t => ({ n: t.name, p: t.parent ? 1 : 0, e: t.error ? 1 : 0, a: t.name === 'Agent' || t.name === 'Task' ? t.input?.subagent_type : undefined })),
    // per-call detail for the arms pilot: who touched which path, how many lines, background spawns, error flags
    ops: tools.filter(t => ['Write', 'Edit', 'MultiEdit', 'Read', 'Agent', 'Task'].includes(t.name) || t.error).map(t => ({ n: t.name, p: t.parent ? 1 : 0, path: t.input?.file_path, lines: t.name === 'Write' ? lines(t.input?.content) : undefined, bg: t.input?.run_in_background ? 1 : 0, err: t.error ? 1 : 0, sub: t.input?.subagent_type })),
    agent_called: tools.some(t => (t.name === 'Agent' || t.name === 'Task') && /ctx-worker/.test(t.input?.subagent_type || '')),
    skill_called: tools.some(t => t.name === 'Skill'),
    delegate_run: tools.some(isDel), delegate_run_in_child: tools.some(t => isDel(t) && t.parent), delegate_verify: tools.some(t => t.name === 'Bash' && /delegate verify/.test(JSON.stringify(t.input))),
    subagent_used: sub, by_model: byModel,
    model_cost: Object.fromEntries(Object.entries(result.modelUsage || {}).map(([k, v]) => [k, v.costUSD])),
    ext_calls: tools.filter(t => t.name === 'Bash' && /askx-writer|delegate (run|verify)/.test(JSON.stringify(t.input))).map(t => ({ p: t.parent ? 1 : 0, e: t.error ? 1 : 0, bytes: t.bytes, timeout: t.input?.timeout, bg: t.input?.run_in_background ? 1 : 0, w: /askx-writer/.test(JSON.stringify(t.input)) ? 'writer' : /delegate run/.test(JSON.stringify(t.input)) ? 'dr' : 'dv' })),
    spawns: tools.filter(t => t.name === 'Agent' || t.name === 'Task').map(t => ({ type: t.input?.subagent_type, model: t.input?.model, bytes_back: t.bytes, prompt_chars: (t.input?.prompt || '').length })),
  };
}

// Devin ATIF export: every agent step has metrics {prompt_tokens, completion_tokens, cached_tokens}. completion_tokens per step
// is split over reasoning_content / message / tool-call arguments by serialized size (apportioned; the export gives one total per step).
export function parseDevinTokens(exp) {
  const steps = (exp.steps || []).filter(s => s.source === 'agent' && s.metrics);
  const catTok = Object.fromEntries(CATS.map(c => [c, 0])); const writes = []; let out = 0, prompt = 0, cached = 0;
  steps.forEach((s, i) => {
    const o = s.metrics.completion_tokens || 0; out += o; prompt += s.metrics.prompt_tokens || 0; cached += s.metrics.cached_tokens || 0;
    const est = []; if (s.reasoning_content) est.push({ cat: 'thinking', e: s.reasoning_content.length }); if (s.message) est.push({ cat: 'text', e: s.message.length });
    for (const c of s.tool_calls || []) { const a = c.arguments || {}; const sz = JSON.stringify(a).length + (c.function_name || '').length; let cat = 'other_tool', info = null; const n = c.function_name;
      if (n === 'write') { cat = 'write_new'; info = { kind: 'write', path: a.file_path || a.path, body: a.content || '' }; }
      else if (n === 'edit') { cat = 'edit'; info = { kind: 'edit', path: a.file_path || a.path, body: a.new_string || a.new_str || a.replacement || '' }; }
      else if (n === 'exec') { const k = heredocKind(String(a.command || a.cmd || '')); if (k === 'file') { cat = 'bash_heredoc_write'; info = { kind: 'bash', path: '', body: String(a.command || a.cmd) }; } else cat = 'bash_other'; }
      else if (n === 'run_subagent') cat = 'subagent_prompt';
      est.push({ cat, e: sz, info }); }
    const tot = est.reduce((a, x) => a + x.e, 0);
    for (const x of est) { const tk = tot ? o * x.e / tot : 0; catTok[x.cat] += tk; if (x.info) writes.push({ kind: x.info.kind, ext: ext(x.info.path), lines: lines(x.info.body), bytes: x.info.body.length, tok: Math.round(tk), later: steps.length - i - 1 }); }
  });
  const fm = exp.final_metrics || {};
  return { tok: { out, thinking: Math.round(catTok.thinking), fresh_in: prompt - cached, cache_read: cached, by_category: Object.fromEntries(Object.entries(catTok).map(([k, v]) => [k, Math.round(v)])) },
    reconcile: { final_metrics_completion: fm.total_completion_tokens ?? null, summed_step_completion: out, output_err: fm.total_completion_tokens ? +((out - fm.total_completion_tokens) / fm.total_completion_tokens).toFixed(5) : null, final_metrics_prompt: fm.total_prompt_tokens ?? null, summed_step_prompt: prompt }, writes };
}
