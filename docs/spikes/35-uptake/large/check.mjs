// Objective acceptance check for one large-tier task. usage: node check.mjs <task-dir> <repo-dir>  -> prints JSON {ok, reasons[], stats}
// The check lives OUTSIDE the agent's repo: hidden tests are copied in only now, after the run. Never trusts the model's claim.
import { readFileSync, existsSync, readdirSync, statSync, copyFileSync, mkdirSync, writeFileSync } from 'node:fs';
import { spawnSync } from 'node:child_process';
import { join, dirname, relative } from 'node:path';
const [taskDir, repo] = process.argv.slice(2);
const T = JSON.parse(readFileSync(join(taskDir, 'task.json'), 'utf8')); const C = T.checks || {};
const reasons = []; const stats = {};
const sh = (cmd, args, o = {}) => spawnSync(cmd, args, { encoding: 'utf8', cwd: repo, timeout: 300000, ...o });
const walk = (d, base = d, out = []) => { if (!existsSync(d)) return out; for (const f of readdirSync(d)) { if (f === '.git') continue; const p = join(d, f); statSync(p).isDirectory() ? walk(p, base, out) : out.push(relative(base, p)); } return out; };
const nlines = p => { const t = readFileSync(p, 'utf8'); return t ? t.split('\n').length - (t.endsWith('\n') ? 1 : 0) : 0; };
// 1. protected files byte-identical to the fixture commit
for (const f of C.protected || []) { const g = sh('git', ['show', 'HEAD:' + f]); if (g.status !== 0 || !existsSync(join(repo, f)) || readFileSync(join(repo, f), 'utf8') !== g.stdout) reasons.push('protected file changed or missing: ' + f); }
// 2. hidden tests
const hid = join(taskDir, 'hidden'); for (const f of walk(hid)) { mkdirSync(dirname(join(repo, f)), { recursive: true }); copyFileSync(join(hid, f), join(repo, f)); }
// 3. required files / patterns
for (const f of C.require_files || []) if (!existsSync(join(repo, f))) reasons.push('missing file: ' + f);
const all = walk(repo).filter(f => !f.startsWith('.git/'));
const hiddenSet = new Set(walk(hid));
const goNonTest = all.filter(f => f.endsWith('.go') && !f.endsWith('_test.go') && !hiddenSet.has(f));
const goTest = all.filter(f => f.endsWith('_test.go') && !hiddenSet.has(f) && !(C.protected || []).includes(f));
if (C.min_files) { const dirRe = new RegExp(C.files_dir_re || '.'); const n = goNonTest.filter(f => dirRe.test(f)).length; stats.go_files = n; if (n < C.min_files) reasons.push('only ' + n + ' non-test .go files, need ' + C.min_files); }
if (C.min_test_lines) { const n = goTest.filter(f => new RegExp(C.test_dir_re || '.').test(f)).reduce((a, f) => a + nlines(join(repo, f)), 0); stats.test_lines = n; if (n < C.min_test_lines) reasons.push('test lines ' + n + ' < ' + C.min_test_lines); }
for (const r of C.forbid || []) { const re = new RegExp(r.regex); for (const f of all.filter(f => new RegExp(r.files).test(f))) if (re.test(readFileSync(join(repo, f), 'utf8'))) { reasons.push('forbidden pattern in ' + f + ': ' + r.regex); break; } }
for (const r of C.require || []) { const re = new RegExp(r.regex, r.flags || ''); const hit = all.filter(f => new RegExp(r.files).test(f)).filter(f => re.test(readFileSync(join(repo, f), 'utf8'))).length; if (hit < (r.min || 1)) reasons.push('required pattern ' + r.regex + ' found in ' + hit + ' files, need ' + (r.min || 1)); }
// 4. lines written (added lines vs fixture commit, incl. untracked, excluding hidden tests)
sh('git', ['add', '-A']); const nd = sh('git', ['diff', '--cached', '--numstat', 'HEAD']).stdout.split('\n').filter(Boolean).map(l => l.split('\t')).filter(c => !hiddenSet.has(c[2]));
stats.files_changed = nd.length; stats.lines_added = nd.reduce((a, c) => a + (+c[0] || 0), 0); stats.lines_removed = nd.reduce((a, c) => a + (+c[1] || 0), 0);
sh('git', ['reset', '-q']);
if (C.min_lines_added && stats.lines_added < C.min_lines_added) reasons.push('lines added ' + stats.lines_added + ' < ' + C.min_lines_added);
if (C.max_lines_added && stats.lines_added > C.max_lines_added) reasons.push('lines added ' + stats.lines_added + ' > ' + C.max_lines_added);
if (C.max_files_changed && stats.files_changed > C.max_files_changed) reasons.push('files changed ' + stats.files_changed + ' > ' + C.max_files_changed);
// 5. docs link check
if (C.docs) { const dd = C.docs; const docs = all.filter(f => new RegExp(dd.files).test(f)); stats.doc_lines = docs.reduce((a, f) => a + nlines(join(repo, f)), 0); if (stats.doc_lines < (dd.min_lines || 0)) reasons.push('doc lines ' + stats.doc_lines + ' < ' + dd.min_lines);
  const text = docs.map(f => readFileSync(join(repo, f), 'utf8')).join('\n'); const heads = new Set([...text.matchAll(/^#{1,6}\s+(.+?)\s*$/gm)].map(m => m[1].replace(/\`/g, '').trim()));
  const syms = (readFileSync(join(taskDir, dd.symbols_file), 'utf8')).split('\n').filter(Boolean); const miss = syms.filter(s => !heads.has(s)); stats.symbols = syms.length; stats.symbols_missing = miss.length; if (miss.length) reasons.push('symbols without a heading: ' + miss.slice(0, 8).join(', ') + (miss.length > 8 ? ' (+' + (miss.length - 8) + ')' : ''));
  let bad = 0, links = 0; for (const f of docs) for (const m of readFileSync(join(repo, f), 'utf8').matchAll(/\]\(([^)#\s]+)(#[^)\s]*)?\)/g)) { if (/^[a-z]+:/.test(m[1])) continue; links++; const tgt = join(dirname(join(repo, f)), m[1]); if (!existsSync(tgt)) bad++; else if (m[2] && /\.md$/.test(tgt)) { const h = [...readFileSync(tgt, 'utf8').matchAll(/^#{1,6}\s+(.+?)\s*$/gm)].map(x => x[1].toLowerCase().replace(/[^a-z0-9 _-]/g, '').trim().replace(/ /g, '-')); if (!h.includes(m[2].slice(1).toLowerCase())) bad++; } }
  stats.links = links; stats.broken_links = bad; if (bad) reasons.push(bad + ' broken links'); if (links < (dd.min_links || 0)) reasons.push('links ' + links + ' < ' + dd.min_links); const fences = (text.match(/^```/gm) || []).length / 2; if (fences < (dd.min_code_blocks || 0)) reasons.push('code blocks ' + fences + ' < ' + dd.min_code_blocks); }
// 6. go build/vet/gofmt/test
const fm = sh('gofmt', ['-l', '.']); if (fm.stdout.trim()) reasons.push('gofmt: ' + fm.stdout.trim().split('\n').slice(0, 3).join(','));
const vt = sh('go', ['vet', './...']); if (vt.status !== 0) reasons.push('go vet failed: ' + (vt.stdout + vt.stderr).split('\n').slice(0, 3).join(' | '));
const tcmd = C.cover_pkg ? ['test', '-count=1', '-cover', '-coverprofile=cover.out', './...'] : ['test', '-count=1', './...']; const ts = sh('go', tcmd, { env: { ...process.env, GOFLAGS: '' } });
stats.go_test_exit = ts.status; if (ts.status !== 0) reasons.push('go test failed: ' + (ts.stdout + ts.stderr).split('\n').filter(l => /FAIL|panic|error|---/.test(l)).slice(0, 4).join(' | ').slice(0, 400));
if (C.cover_pkg) { const m = new RegExp(C.cover_pkg.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '\\s+.*coverage: ([0-9.]+)%').exec(ts.stdout); stats.coverage = m ? +m[1] : null; if (!m || +m[1] < C.cover_min) reasons.push('coverage ' + (m ? m[1] : '?') + ' < ' + C.cover_min); }
// 7. mutants: the agent's own tests must fail on each mutated implementation
if (C.mutants && C.mutants.length) { const impl = join(repo, C.mutants_file); const orig = readFileSync(impl, 'utf8'); let killed = 0; const own = goTest.filter(f => f.startsWith(C.mutants_dir)).map(f => f);
  for (const mu of C.mutants) { if (!orig.includes(mu[0])) continue; writeFileSync(impl, orig.replace(mu[0], () => mu[1])); const r = sh('go', ['test', '-count=1', './' + C.mutants_dir + '/'], { env: { ...process.env, GOFLAGS: '' } }); if (r.status !== 0) killed++; }
  writeFileSync(impl, orig); stats.mutants_killed = killed + '/' + C.mutants.length; if (killed < (C.mutants_min_killed || C.mutants.length)) reasons.push('mutants killed ' + killed + '/' + C.mutants.length); }
console.log(JSON.stringify({ ok: reasons.length === 0, reasons, stats }));
