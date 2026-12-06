#!/usr/bin/env python3
"""Merge the savings TSVs into the markdown table. Usage: report.py <out.md> <tsv>...
Rows (tab-separated): task model arm rep | prompt_tokens out_tokens turns tool_result_bytes status cost_usd instr_seen model_id | ok wall_s hook_rows
Tokens/turns/wall/cost use only reps whose answer verified (a wrong answer is not a saving). "best" = the verified rep with the fewest
prompt tokens; "median" = the median of each metric over the verified reps. Savings % = 1 - ON/OFF."""
import statistics, sys, collections
out, files = sys.argv[1], sys.argv[2:]
import re
rows, infra = [], collections.Counter()
for f in files:
    bad = set()   # cells whose host process died (non-zero exit: e.g. the free-tier quota error) or never started: infrastructure, not a result
    lf = f[:-4] + ".log"
    try:
        for l in open(lf):
            m = re.match(r"^- (\w+)/\w+/(\w+)/rep(\d+): .* exit=(\S+)", l)
            if m and m.group(4) != "0": bad.add((m.group(1), m.group(2), m.group(3)))
    except OSError: pass
    for l in open(f):
        p = l.rstrip("\n").split("\t")
        if len(p) < 15: continue
        if p[8] in ("no-transcript", "no-pane") or (p[0], p[2], p[3]) in bad: infra[(p[1], p[0], p[2])] += 1; continue
        rows.append(p)
cell = collections.defaultdict(list)
for p in rows:
    cell[(p[1], p[0], p[2])].append(dict(rep=int(p[3]), tin=int(p[4]), tout=int(p[5]), turns=int(p[6]), rb=int(p[7]), st=p[8], cost=float(p[9]), instr=p[10], mid=p[11], ok=p[12] == "yes", wall=int(p[13]), hook=int(p[14])))
def agg(rs):
    good = [r for r in rs if r["ok"] and r["st"] == "ok" and r["tin"] > 0]
    if not good: return None
    b = min(good, key=lambda r: r["tin"])
    med = lambda k: statistics.median(r[k] for r in good)
    return dict(n=len(good), total=len(rs), best={k: b[k] for k in ("tin", "tout", "turns", "wall", "cost", "rb")}, med={k: med(k) for k in ("tin", "tout", "turns", "wall", "cost", "rb")}, instr=sum(r["instr"] == "1" for r in rs), hook=sum(r["hook"] for r in rs), ids=sorted({r["mid"] for r in rs}))
def pct(off, on): return "n/a" if not off else "%+.0f%%" % (100 * (off - on) / off)
def usd(v, free): return "n/a" if free else "%.4f" % v
def k(n): return "%.0fk" % (n / 1000) if n >= 10000 else "%d" % n
L = []
models = sorted({m for m, _, _ in cell}, key=lambda m: ("haiku", "sonnet", "opencode").index(m) if m in ("haiku", "sonnet", "opencode") else 9)
tasks = ["noisy", "nav", "log", "image", "edit"]
names = {"noisy": "noisy failing test suite", "nav": "code navigation (gin)", "log": "1 MB request log, one question", "image": "screenshot, error dialog", "edit": "add a parameter, update callers"}
for m in models:
    L.append("### %s\n" % m)
    L.append("| task | stat | OFF prompt tok | ON prompt tok | savings | OFF out tok | ON out tok | OFF turns | ON turns | OFF wall s | ON wall s | OFF $ | ON $ | $ saved | correct OFF | correct ON |")
    L.append("|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|")
    tot = {"OFF": collections.Counter(), "ON": collections.Counter()}; ntasks = 0
    free = all(r["cost"] == 0 for (mm, _, _), rs in cell.items() if mm == m for r in rs)   # a free model has no list price: $ columns read n/a
    for t in tasks:
        a, b = agg(cell.get((m, t, "OFF"), [])), agg(cell.get((m, t, "ON"), []))
        co = lambda x, y: "%d/%d" % (x["n"], x["total"]) if x else "0/%d" % len(cell.get((m, t, y), []))
        if not a or not b:
            L.append("| %s | - | %s | %s | - | - | - | - | - | - | - | - | - | - | %s | %s |" % (names[t], "-" if not a else "", "-" if not b else "", co(a, "OFF"), co(b, "ON"))); continue
        for stat in ("best", "med"):
            x, y = a[stat], b[stat]
            L.append("| %s | %s | %s | %s | **%s** | %s | %s | %.0f | %.0f | %.0f | %.0f | %s | %s | %s | %s | %s |" % (names[t] if stat == "best" else "", "best verified" if stat == "best" else "median", k(x["tin"]), k(y["tin"]), pct(x["tin"], y["tin"]), k(x["tout"]), k(y["tout"]), x["turns"], y["turns"], x["wall"], y["wall"], usd(x["cost"], free), usd(y["cost"], free), "n/a" if free else pct(x["cost"], y["cost"]), co(a, "OFF") if stat == "best" else "", co(b, "ON") if stat == "best" else ""))
        ntasks += 1
        for arm, z in (("OFF", a), ("ON", b)):
            for kk in ("tin", "tout", "cost", "wall"): tot[arm][kk] += z["med"][kk]
    if tot["OFF"]["tin"] and tot["ON"]["tin"]:
        o, n = tot["OFF"], tot["ON"]
        L.append("| **sum of medians over the %d tasks with data in both arms** | median | %s | %s | **%s** | %s | %s | | | %.0f | %.0f | %s | %s | %s | | |" % (ntasks, k(o["tin"]), k(n["tin"]), pct(o["tin"], n["tin"]), k(o["tout"]), k(n["tout"]), o["wall"], n["wall"], usd(o["cost"], free), usd(n["cost"], free), "n/a" if free else pct(o["cost"], n["cost"])))
    L.append("")
    L.append("Instruction block reached the model before turn 1: " + ", ".join("%s/%s %s" % (t, arm, "%d/%d" % (sum(r["instr"] == "1" for r in cell.get((m, t, arm), [])), len(cell.get((m, t, arm), [])))) for t in tasks for arm in ("OFF", "ON") if cell.get((m, t, arm))) + ".")
    nf = sum(v for (mm, _, _), v in infra.items() if mm == m)
    if nf: L.append("Cells dropped as infrastructure failures (host process exited non-zero, e.g. the free-tier quota error, or never started; not a model or ctx-optimize result): %d, not counted in any column or in the correct counts." % nf)
    L.append("Model ids seen: " + ", ".join(sorted({r["mid"] for (mm, _, _), rs in cell.items() if mm == m for r in rs})) + ".\n")
open(out, "w").write("\n".join(L) + "\n")
print("\n".join(L))
