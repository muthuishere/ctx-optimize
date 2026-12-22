#!/usr/bin/env python3
"""Peak RSS / CPU / wall of `ctx-optimize add`, A/B across binaries, plus a
store identity check (macOS: /usr/bin/time -l).

  measure.py --corpora DIR --work TMP base=/path/ctx-a new=/path/ctx-b \
             [--only go-gin,ts-hono] [--runs 7] [--cold-compile]

Each corpus is used from a copy under TMP; HOME, XDG, the store and the wazero
compile cache are pinned there. Binaries are interleaved run by run so load
drift hits both. RSS is the WORST run, CPU and wall the best. Files that carry
timestamps (*.stamp, source.json) are left out of the identity comparison;
the FIRST binary is the reference.
"""
import argparse, hashlib, os, re, shutil, subprocess, sys

ap = argparse.ArgumentParser()
ap.add_argument("bins", nargs="+")
ap.add_argument("--corpora", required=True)
ap.add_argument("--work", required=True)
ap.add_argument("--only", default="go-gin,ts-hono,csharp-newtonsoft,go-kubernetes")
ap.add_argument("--runs", type=int, default=3)
ap.add_argument("--cold-compile", action="store_true", help="empty the wazero cache before every run")
a = ap.parse_args()
work = os.path.abspath(a.work)
bins = dict(b.split("=", 1) for b in a.bins)

env = {k: v for k, v in os.environ.items() if not k.startswith(("CTX_", "CLAUDE_"))}
env.update(HOME=work + "/home", XDG_CONFIG_HOME=work + "/xdg", XDG_CACHE_HOME=work + "/cache",
           CLAUDE_CONFIG_DIR=work + "/claude", CTX_OPTIMIZE_CACHE_DIR=work + "/wazero",
           CTX_OPTIMIZE_GLOBAL_ENV=work + "/none.env")


def add(binary, corpus, store):
    shutil.rmtree(store, ignore_errors=True)
    if a.cold_compile:
        shutil.rmtree(work + "/wazero", ignore_errors=True)
    p = subprocess.run(["/usr/bin/time", "-l", os.path.abspath(binary), "add", "."], cwd=corpus,
                       env=dict(env, CTX_OPTIMIZE_STORE=store), capture_output=True, text=True)
    if p.returncode:
        sys.exit(p.stderr[-2000:])
    wall, user, system = map(float, re.search(r"([\d.]+) real\s+([\d.]+) user\s+([\d.]+) sys", p.stderr).groups())
    rss = int(re.search(r"(\d+)\s+maximum resident", p.stderr).group(1))
    return rss / 1048576, user + system, wall


def hashes(store):
    out = {}
    for d, _, files in os.walk(store):
        for f in files:
            if f.endswith(".stamp") or f == "source.json":
                continue
            p = os.path.join(d, f)
            with open(p, "rb") as fh:
                out[os.path.relpath(p, store)] = hashlib.sha256(fh.read()).hexdigest()
    return out


different = False
for name in a.only.split(","):
    corpus = f"{work}/corpora/{name}"
    if not os.path.isdir(corpus):
        shutil.copytree(os.path.join(a.corpora, name), corpus, symlinks=True)
    runs = {k: [] for k in bins}
    for _ in range(a.runs):
        for k, b in bins.items():
            runs[k].append(add(b, corpus, f"{work}/stores/{k}/{name}"))
    ref = hashes(f"{work}/stores/{next(iter(bins))}/{name}")
    for k, rs in runs.items():
        same = hashes(f"{work}/stores/{k}/{name}") == ref
        different |= not same
        print(f"{name:20} {k:8} rss {max(r[0] for r in rs):6.0f} MB  cpu {min(r[1] for r in rs):6.2f}s  "
              f"wall {min(r[2] for r in rs):6.2f}s  files {len(ref)}  identical {same}  load {os.getloadavg()[0]:.1f}", flush=True)
sys.exit(1 if different else 0)
