"""card.py GO_BINARY SPIKE WORK NAME=REPO... : same `card` output from Go and Blood for every sampled
name that is defined once, then the time for one lookup (runs alternate; median)."""
import json, os, random, shutil, statistics as st, subprocess, sys, time
from concurrent.futures import ThreadPoolExecutor
go, spike, work, *repos = sys.argv[1:]
DECL = {'function', 'method', 'class', 'type', 'interface', 'struct', 'enum', 'trait'}
env = {k: v for k, v in os.environ.items() if not k.startswith(('CTX_', 'CLAUDE', 'KLARK', 'ANTHROPIC'))}
env.update(HOME=work + '/home', USERPROFILE=work + '/home', CTX_OPTIMIZE_STORE=work + '/store', CTX_OPTIMIZE_NO_AUTO_INSTALL='1')
os.makedirs(env['HOME'], exist_ok=True)
run = lambda a, d: subprocess.run(a, cwd=d, env=env, capture_output=True)
print('load', os.getloadavg()[0] if hasattr(os, 'getloadavg') else '?')
for spec in repos:
    name, src = spec.split('=')
    repo = f'{work}/{name}'
    if not os.path.isdir(repo):
        if sys.platform == 'darwin': subprocess.run(['cp', '-cRp', src, repo], check=True)
        else: shutil.copytree(src, repo, symlinks=True)
        r = run([go, 'add', '.'], repo)
        assert r.returncode == 0, r.stderr[-500:]
    store = f'{work}/store/{name}'
    count = {}
    for l in open(store + '/graph/nodes.ndjson', encoding='utf-8'):
        n = json.loads(l)
        if n['kind'] in DECL: count[n['label']] = count.get(n['label'], 0) + 1
    names = sorted(k for k, v in count.items() if v == 1)
    random.seed(1)
    pick = random.sample(names, min(1500, len(names)))
    def one(k):
        g, b = run([go, 'card', k], repo), run([spike, 'card', store, repo, k], repo)
        if b.returncode == 3: return 'not covered', k
        if b'<redacted' in g.stdout: return 'masked by Go', k
        return ('same' if g.stdout == b.stdout and b.returncode == 0 else 'DIFFERENT'), k
    with ThreadPoolExecutor(8) as p: res = list(p.map(one, pick))
    tally = {}
    for r, k in res: tally.setdefault(r, []).append(k)
    ok = tally.get('same', [])[:40]
    t = {'go': [], 'blood': []}
    for k in ok:
        for w, a in (('go', [go, 'card', k]), ('blood', [spike, 'card', store, repo, k])):
            s = time.perf_counter(); run(a, repo); t[w].append((time.perf_counter() - s) * 1000)
    print(name, sum(1 for _ in open(store + '/graph/nodes.ndjson', encoding='utf-8')), 'nodes |', {k: len(v) for k, v in tally.items()},
          '| ms go %.1f blood %.1f' % (st.median(t['go']), st.median(t['blood'])), '|', tally.get('DIFFERENT', [])[:5], flush=True)
