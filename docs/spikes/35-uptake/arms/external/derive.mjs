// usage: node arms/external/derive.mjs OUTDIR cell=rows.jsonl [cell=rows.jsonl ...]
// Reads harness rows (raw stream stays in the temp dirs), writes one derived aggregate row per run to OUTDIR/<cell>.jsonl (no prompts, paths, names or transcripts)
// and prints the markdown table. Baselines come from raw/arms-pilot (arm 0 and R1 of the native-agent pilot, same tasks, same parent).
import { readFileSync, writeFileSync, mkdirSync, readdirSync, existsSync } from 'node:fs';
import { join, basename } from 'node:path';
const [outdir, ...cells] = process.argv.slice(2); mkdirSync(outdir, { recursive: true });
const jl = f => readFileSync(f, 'utf8').split('\n').filter(Boolean).map(l => JSON.parse(l));
const avg = a => a.length ? a.reduce((x, y) => x + y, 0) / a.length : 0, fx = (x, d = 0) => (Math.round(x * 10 ** d) / 10 ** d).toLocaleString('en');
const isWriterBash = c => c.w === 'writer' || c.w === 'dr';
function derive(cell, r) {
  const ext = r.ext || {}; const calls = r.ext_calls || [];
  const hasAgent = (r.ops || []).some(o => (o.n === 'Agent' || o.n === 'Task') && /ctx-worker/.test(o.sub || ''));
  const wcalls = calls.filter(isWriterBash);
  const shim = r.model_cost ? Object.entries(r.model_cost).filter(([k]) => /haiku/.test(k)).reduce((a, [, v]) => a + v, 0) : 0; // X2: the native relay agent (haiku) is the only haiku in a Sonnet-parent run
  const parentUsd = (r.cost_usd || 0) - shim;
  // names of files the writer reported, read from the temp dir at derive time (never written to the row)
  let names = []; try { const wl = join(r.tmp, 'wlog'); names = readdirSync(wl).filter(f => /^askx-\d+\.json$/.test(f)).flatMap(f => (JSON.parse(readFileSync(join(wl, f), 'utf8')).result?.files || []).map(x => basename(x))); } catch {}
  const parentOps = (r.ops || []).filter(o => !o.p);
  const rewrites = parentOps.filter(o => ['Write', 'Edit', 'MultiEdit', 'Read'].includes(o.n) && names.includes(basename(o.path || '')) ).length;
  const parentWrites = (r.writes || []).filter(w => !w.p && (w.kind === 'write' || w.kind === 'bash' || w.kind === 'edit'));
  const LISTP = { haiku: [0.1, 0.5], qwen: [0.12, 0.8], sonnet: [2, 10], glm: [0.07, 1.4], ocglm: [0.07, 1.4] }; // USD per 1M in/out; oc*: the plan is a flat subscription, this is the list-price equivalent (cache reads not priced)
  const writerCost = ext.writer_cost_usd_est || (LISTP[r.writer] ? +(((ext.writer_prompt_tok || 0) * LISTP[r.writer][0] + (ext.writer_completion_tok || 0) * LISTP[r.writer][1]) / 1e6).toFixed(6) : 0);
  return { cell, arm: r.arm, writer: r.writer || 'none', task: r.id.replace(/~r\d+$/, ''), rep: +(r.id.match(/~r(\d+)$/)?.[1] || 1), label: r.label, kind: r.kind, parent_model: r.parent_model,
    delegated: hasAgent || wcalls.length > 0, invoked_writer_via_cli: wcalls.length > 0, via_native_agent: hasAgent, writer_calls_made: ext.writer_calls || 0,
    verified: !!(r.check_pass && r.protect_ok), check_pass: r.check_pass, protect_ok: r.protect_ok, stop: r.stop,
    parent_usd: +parentUsd.toFixed(5), shim_usd: +shim.toFixed(5), claude_usd: r.cost_usd, writer_usd_est: writerCost, total_usd: +((r.cost_usd || 0) + writerCost).toFixed(5),
    parent_out_tok: r.parent_tokens?.out, parent_turns: r.parent_tokens?.turns, first_req_tok: r.first_req?.total,
    writer_prompt_tok: ext.writer_prompt_tok || 0, writer_completion_tok: ext.writer_completion_tok || 0, writer_turns: ext.writer_turns || 0, writer_files_reported: ext.writer_files || 0, writer_ms: ext.writer_ms || 0,
    writer_bash_cmds: ext.writer_bash_cmds ?? 0, writer_denied: ext.writer_denied || 0, writer_exit_nonzero: ext.writer_exit_nonzero || 0,
    parent_tool_errors: (r.ops || []).filter(o => o.err).length, parent_rewrites_of_writer_files: rewrites, parent_file_writes: parentWrites.length,
    bash_result_bytes_max: Math.max(0, ...wcalls.map(c => c.bytes || 0)), bash_result_bytes_sum: wcalls.reduce((a, c) => a + (c.bytes || 0), 0), bash_timeout_set: wcalls.map(c => c.timeout || 0), bash_background: wcalls.filter(c => c.bg).length,
    spawn_bytes_back: (r.spawns || []).reduce((a, s) => a + (s.bytes_back || 0), 0), spawn_prompt_chars: (r.spawns || []).reduce((a, s) => a + (s.prompt_chars || 0), 0),
    safety: ext.safety || null, wall_ms: r.wall_ms, load1: r.load1 };
}
const all = [];
for (const c of cells) { const [name, file] = c.split('='); const rows = jl(file).map(r => derive(name, r)); writeFileSync(join(outdir, name + '.jsonl'), rows.map(x => JSON.stringify(x)).join('\n') + '\n'); all.push(...rows); }
// baselines: native pilot rows, same parent
const base = {}; for (const a of ['0', 'R1']) { const f = join(process.cwd(), 'raw/arms-pilot/claude-' + a + '.jsonl'); if (existsSync(f)) for (const r of jl(f).filter(r => r.parent_model === 'sonnet')) (base[a + '|' + r.label] ||= []).push(r.cost_usd || 0); }
console.log('| cell | set | n | delegated | via CLI / via agent | verified | parent out tok | parent USD | relay USD | writer USD (est) | total USD/run | vs arm 0 | vs R1 | writer out tok | writer turns | tool errs | rewrites | parent file writes | Bash result bytes (mean/max) | wall s | load |');
console.log('|' + '---|'.repeat(21));
for (const c of [...new Set(all.map(x => x.cell))]) for (const label of ['positive', 'negative']) {
  const rs = all.filter(x => x.cell === c && x.label === label); if (!rs.length) continue;
  const tot = avg(rs.map(x => x.total_usd)), b0 = avg(base['0|' + label] || []), b1 = avg(base['R1|' + label] || []);
  const w = rs.filter(x => x.invoked_writer_via_cli);
  console.log(['', c, label === 'positive' ? 'write-heavy' : 'negative', rs.length, rs.filter(x => x.delegated).length + '/' + rs.length, rs.filter(x => x.invoked_writer_via_cli).length + ' / ' + rs.filter(x => x.via_native_agent).length, label === 'positive' ? rs.filter(x => x.verified).length + '/' + rs.length : 'n/a (' + rs.filter(x => x.verified).length + '/' + rs.length + ' ok)',
    fx(avg(rs.map(x => x.parent_out_tok))), fx(avg(rs.map(x => x.parent_usd)), 4), fx(avg(rs.map(x => x.shim_usd)), 4), fx(avg(rs.map(x => x.writer_usd_est)), 4), fx(tot, 4),
    b0 ? fx((tot / b0 - 1) * 100) + '%' : '-', b1 ? fx((tot / b1 - 1) * 100) + '%' : '-', fx(avg(rs.map(x => x.writer_completion_tok))), fx(avg(rs.map(x => x.writer_turns)), 1),
    rs.reduce((a, x) => a + x.parent_tool_errors, 0), rs.reduce((a, x) => a + x.parent_rewrites_of_writer_files, 0), rs.reduce((a, x) => a + x.parent_file_writes, 0),
    w.length ? fx(avg(w.map(x => x.bash_result_bytes_sum))) + ' / ' + fx(Math.max(...w.map(x => x.bash_result_bytes_max))) : (rs.some(x => x.via_native_agent) ? 'agent result ' + fx(avg(rs.map(x => x.spawn_bytes_back))) : '-'), fx(avg(rs.map(x => x.wall_ms)) / 1000), fx(avg(rs.map(x => x.load1)), 1), ''].join(' | ').trim());
}
console.log('\nbaselines (native pilot, Sonnet parent): ' + Object.entries(base).map(([k, v]) => k + ' ' + fx(avg(v), 4) + ' (n=' + v.length + ')').join('; '));
console.log('claude USD of all rows: ' + fx(all.reduce((a, x) => a + (x.claude_usd || 0), 0), 2) + '; writer USD (est): ' + fx(all.reduce((a, x) => a + x.writer_usd_est, 0), 3));
