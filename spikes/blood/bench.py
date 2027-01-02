"""bench.py GO GONATIVE BLOOD PRODUCT WORK NAME=REPO... : parse a whole repo, 10 workers each. Runs alternate; medians.
PRODUCT is the shipped ctx-optimize: its full first build, to show how much of it is parsing."""
import os, shutil, statistics as st, subprocess, sys, time
here = os.path.dirname(os.path.abspath(__file__))
go, native, blood, product, work, *repos = sys.argv[1:]
env = {k: v for k, v in os.environ.items() if not k.startswith(('CTX_', 'CLAUDE', 'KLARK', 'ANTHROPIC'))}
env.update(WORKERS='10', BLOOD_THREADS='10', HOME=work + '/home', CTX_OPTIMIZE_NO_AUTO_INSTALL='1')
os.makedirs(env['HOME'], exist_ok=True)
def run(a, out, **kw):
    t = time.time()
    with open(out, 'wb') as f: p = subprocess.Popen(a, stdout=f, stderr=subprocess.DEVNULL, env=env, **kw)
    _, code, u = os.wait4(p.pid, 0)
    assert code == 0, a
    return time.time() - t, u.ru_utime + u.ru_stime, u.ru_maxrss / (1 << 20 if sys.platform == 'darwin' else 1 << 10)
for spec in repos:
    name, src = spec.split('=')
    lst, repo = f'{work}/{name}.txt', f'{work}/{name}'
    subprocess.run([sys.executable, here + '/list.py', lst, f'{work}/{name}-broken', src], check=True, stdout=subprocess.DEVNULL)
    if not os.path.isdir(repo): subprocess.run(['cp', '-cRp', src, repo], check=True)
    cmds = {'go': [go, lst], 'go native': [native, lst], 'blood': [blood, 'trees', lst]}
    res = {k: [] for k in [*cmds, 'product']}
    for i in range(6):
        for k in (list(cmds) if i % 2 else list(cmds)[::-1]):
            r = run(cmds[k], f'{work}/{name}-{k}.out')
            if i: res[k].append(r)
    for i in range(3):
        env['CTX_OPTIMIZE_STORE'] = f'{work}/store-{name}-{i}'
        res['product'].append(run([product, 'add', '.'], '/dev/null', cwd=repo))
    outs = {open(f'{work}/{name}-{k}.out', 'rb').read() for k in cmds}
    print(f'{name}: {sum(1 for _ in open(lst))} files, outputs', 'identical' if len(outs) == 1 else 'DIFFER', '| load %.1f' % os.getloadavg()[0])
    for k, v in res.items():
        print('  %-9s wall %6.2f s  cpu %6.2f s  memory %5d MB' % (k, *(st.median(x[j] for x in v) for j in range(3))))
    sys.stdout.flush()
