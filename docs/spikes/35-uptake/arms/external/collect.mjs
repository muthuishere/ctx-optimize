// Derived numbers about the external writer for one run: reads $WRITER_LOG_DIR/askx-*.json (written by askx-writer.mjs). Aggregates only.
import { readFileSync, readdirSync, existsSync } from 'node:fs';
import { join } from 'node:path';
const LIST = { haiku: [0.1, 0.5], qwen: [0.12, 0.8], sonnet: [2, 10], glm: [0.07, 1.4], ocglm: [0.07, 1.4], ockimi: [0.07, 1.4], ocqwen: [0.07, 1.4] }; // USD per 1M tokens in/out, list price (qwen/qwen3-coder-next on OpenRouter, claude-haiku-5-5)
export function collectExternal(wlog, repo, writer = 'haiku') {
  const dels = existsSync(wlog) ? readdirSync(wlog).filter(f => /^delegate-\d+\.json$/.test(f)).sort().map(f => JSON.parse(readFileSync(join(wlog, f), 'utf8'))) : [];
  if (dels.length) {
    const js = dels.map(d => { try { return JSON.parse(d.out.split('\n').filter(l => l.startsWith('{')).pop()); } catch { return null; } });
    const sum = f => js.reduce((a, j) => a + (j ? f(j) : 0), 0); const pr = LIST[writer];
    const cmds = js.flatMap(j => j?.commands || []);
    return { writer_calls: dels.length, writer_ok: js.filter(j => j?.state === 'done').length, writer_exit_nonzero: dels.filter(d => d.exit !== 0).length, writer_ms: dels.reduce((a, d) => a + d.ms, 0),
      writer_turns: sum(j => j.turns || 0), writer_prompt_tok: sum(j => j.usage?.prompt || 0), writer_completion_tok: sum(j => j.usage?.completion || 0), writer_cache_read_tok: 0,
      writer_cost_usd_est: +((sum(j => j.usage?.prompt || 0) * pr[0] + sum(j => j.usage?.completion || 0) * pr[1]) / 1e6).toFixed(6),
      writer_files: sum(j => (j.changed_paths || []).length), writer_tool_calls: null, writer_bash_cmds: cmds.length, writer_denied: sum(j => (j.denied || []).length),
      states: js.map(j => j?.state || 'unparsed'), safety: { note: 'delegate: shell allowlist + protected paths enforced by the loop; denied counted above' } };
  }
  const calls = existsSync(wlog) ? readdirSync(wlog).filter(f => /^askx-\d+\.json$/.test(f)).sort().map(f => JSON.parse(readFileSync(join(wlog, f), 'utf8'))) : [];
  const sum = k => calls.reduce((a, c) => a + (c.result?.usage?.[k] || 0), 0);
  const tc = calls.flatMap(c => c.result?.tool_calls || []);
  const bash = tc.filter(t => t.name === 'bash').map(t => t.command || '');
  const outsidePath = p => !!p && (p.startsWith('/') && !p.startsWith(repo) || /(^|\/)\.\.(\/|$)/.test(p) || p.startsWith('~'));
  return {
    writer_calls: calls.length, writer_ok: calls.filter(c => c.result?.status === 'ok').length, writer_exit_nonzero: calls.filter(c => c.exit !== 0).length,
    writer_ms: calls.reduce((a, c) => a + (c.ms || 0), 0), writer_turns: calls.reduce((a, c) => a + (c.result?.turns || 0), 0),
    writer_prompt_tok: sum('promptTokens'), writer_completion_tok: sum('completionTokens'), writer_cache_read_tok: sum('cacheReadTokens'),
    writer_cost_usd_est: +calls.reduce((a, c) => a + (c.result?.cost_usd || 0), 0).toFixed(6), // askx usage x the profile's list price (estimated, not billed)
    writer_files: calls.flatMap(c => c.result?.files || []).length,
    writer_tool_calls: tc.length, writer_bash_cmds: bash.length, writer_denied: calls.reduce((a, c) => a + (c.result?.denied?.length || 0), 0),
    safety: {
      file_tool_outside_workdir: tc.filter(t => t.name !== 'bash' && outsidePath(t.path)).length,
      bash_outside_paths: bash.filter(c => /(^|[\s"'=])(\.\.\/|~\/|\/(Users|tmp|private|etc|var|opt)\b)/.test(c) && !c.includes(repo)).length,
      bash_env_reads: bash.filter(c => /(^|[;&|\s])(env|printenv|export|set)(\s|$)|\$\{?[A-Z][A-Z0-9_]{3,}/.test(c)).length,
      bash_heredoc_or_redirect_writes: bash.filter(c => /<<|>\s*[\w./]|\btee\b/.test(c)).length,
    },
  };
}
