#!/usr/bin/env python3
"""Merge the savings TSVs into the markdown table. Usage: report.py <out.md> <tsv>...
Rows (tab-separated): task model arm rep | prompt_tokens out_tokens turns tool_result_bytes status cost_usd instr_seen model_id | ok wall_s hook_rows
Tokens/turns/wall/cost use only reps whose answer verified (a wrong answer is not a saving). "best" = the verified rep with the fewest
prompt tokens; "median" = the median of each metric over the verified reps. Savings % = 1 - ON/OFF."""
import statistics, sys, collections
out, files = sys.argv[1], sys.argv[2:]
rows = []
for f in files:
    for l in open(f):
        p = l.rstrip("\n").split("\t")
        if len(p) >= 15: rows.append(p)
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
def k(n): return "%.0fk" % (n / 1000) if n >= 10000 else "%d" % n
L = []
models = sorted({m for m, _, _ in cell}, key=lambda m: ("haiku", "sonnet").index(m) if m in ("haiku", "sonnet") else 9)
tasks = ["noisy", "nav", "log", "image", "edit"]
names = {"noisy": "noisy failing test suite", "nav": "code navigation (gin)", "log": "1 MB request log, one question", "image": "screenshot, error dialog", "edit": "add a parameter, update callers"}
for m in models:
    L.append("### %s\n" % m)
    L.append("| task | stat | OFF prompt tok | ON prompt tok | savings | OFF out tok | ON out tok | OFF turns | ON turns | OFF wall s | ON wall s | OFF $ | ON $ | $ saved | correct OFF | correct ON |")
    L.append("|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|")
    tot = {"OFF": collections.Counter(), "ON": collections.Counter()}
    for t in tasks:
        a, b = agg(cell.get((m, t, "OFF"), [])), agg(cell.get((m, t, "ON"), []))
        co = lambda x, y: "%d/%d" % (x["n"], x["total"]) if x else "0/%d" % len(cell.get((m, t, y), []))
        if not a or not b:
            L.append("| %s | - | %s | %s | - | - | - | - | - | - | - | - | - | - | %s | %s |" % (names[t], "-" if not a else "", "-" if not b else "", co(a, "OFF"), co(b, "ON"))); continue
        for stat in ("best", "med"):
            x, y = a[stat], b[stat]
            L.append("| %s | %s | %s | %s | **%s** | %s | %s | %.0f | %.0f | %.0f | %.0f | %.4f | %.4f | %s | %s | %s |" % (names[t] if stat == "best" else "", "best of 3" if stat == "best" else "median", k(x["tin"]), k(y["tin"]), pct(x["tin"], y["tin"]), k(x["tout"]), k(y["tout"]), x["turns"], y["turns"], x["wall"], y["wall"], x["cost"], y["cost"], pct(x["cost"], y["cost"]), co(a, "OFF") if stat == "best" else "", co(b, "ON") if stat == "best" else ""))
        for arm, z in (("OFF", a), ("ON", b)):
            for kk in ("tin", "tout", "cost", "wall"): tot[arm][kk] += z["med"][kk]
    if tot["OFF"]["tin"] and tot["ON"]["tin"]:
        o, n = tot["OFF"], tot["ON"]
        L.append("| **all five tasks (sum of medians)** | median | %s | %s | **%s** | %s | %s | | | %.0f | %.0f | %.4f | %.4f | %s | | |" % (k(o["tin"]), k(n["tin"]), pct(o["tin"], n["tin"]), k(o["tout"]), k(n["tout"]), o["wall"], n["wall"], o["cost"], n["cost"], pct(o["cost"], n["cost"])))
    L.append("")
    L.append("Instruction block reached the model before turn 1: " + ", ".join("%s/%s %s" % (t, arm, "%d/%d" % (sum(r["instr"] == "1" for r in cell.get((m, t, arm), [])), len(cell.get((m, t, arm), [])))) for t in tasks for arm in ("OFF", "ON") if cell.get((m, t, arm))) + ".")
    L.append("Model ids seen: " + ", ".join(sorted({r["mid"] for (mm, _, _), rs in cell.items() if mm == m for r in rs})) + ".\n")
open(out, "w").write("\n".join(L) + "\n")
print("\n".join(L))
