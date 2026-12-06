#!/usr/bin/env python3
"""Merge the savings TSVs into the markdown table. Usage: report.py <out.md> <tsv>...
Rows (tab-separated): task model arm rep | prompt_tokens out_tokens turns tool_result_bytes status cost_usd instr_seen model_id | ok wall_s hook_rows
Tokens/turns/wall/cost use only reps whose answer verified (a wrong answer is not a saving). "best" = the verified rep with the fewest
prompt tokens; "median" = the median of each metric over the verified reps. Savings % = 1 - ON/OFF."""
import statistics, sys, collections, os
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
    d = dict(rep=int(p[3]), tin=int(p[4]), tout=int(p[5]), turns=int(p[6]), rb=int(p[7]), st=p[8], cost=float(p[9]), instr=p[10], mid=p[11], ok=p[12] == "yes", wall=int(p[13]), hook=int(p[14]))
    if len(p) >= 28:   # 2026-12-06 rows (measure.py with workers): lead split, worker tokens/cost/bytes, dispatched worker types, shunt denials
        d.update(ltin=int(p[15]), ltout=int(p[16]), lcost=float(p[17]), wtin=int(p[18]), wtout=int(p[19]), wmsgs=int(p[20]), wcost=float(p[21]), wrb=int(p[22]), workers=p[23], disp=int(p[24]), unpriced=int(p[25]), denied=int(p[26]), shunt=int(p[27]))
    cell[(p[1], p[0], p[2])].append(d)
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
# ---- detail section: only when the rows carry the worker columns (FULL runs) ----
detail = [(key, r) for key, rs in cell.items() for r in rs if "wtin" in r]
if detail:
    med = lambda v: statistics.median(v) if v else 0
    L.append("## Separate metrics: bytes, tokens, cost, wall (medians over verified reps; lead = the main session, workers = every subagent transcript)\n")
    for m in models:
        L.append("### %s\n" % m)
        L.append("| task | arm | n | lead tool-result bytes | worker tool-result bytes | lead prompt tok | worker prompt tok | lead out tok | worker out tok | lead turns | lead $ | worker $ | total $ | wall s | shunt denials (sum) | worker dispatches (sum) |")
        L.append("|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|")
        for t in tasks:
            for arm in ("OFF", "ON"):
                good = [r for r in cell.get((m, t, arm), []) if r["ok"] and r["st"] == "ok" and r["tin"] > 0 and "wtin" in r]
                if not good: continue
                g = lambda k: med([r[k] for r in good])
                L.append("| %s | %s | %d | %s | %s | %s | %s | %s | %s | %.0f | %.4f | %.4f | %.4f | %.0f | %d | %d |" % (names[t], arm, len(good), "{:,.0f}".format(g("rb")), "{:,.0f}".format(g("wrb")), k(g("ltin")), k(g("wtin")), k(g("ltout")), k(g("wtout")), g("turns"), g("lcost"), g("wcost"), g("cost"), g("wall"), sum(r["denied"] for r in good), sum(r["disp"] for r in good)))
        L.append("")
    L.append("## Every cell\n")
    L.append("| model | task | arm | rep | correct | prompt tok (lead+workers) | of which workers | out tok | lead turns | tool-result bytes (lead) | $ total | wall s | shunt denied | workers dispatched (type:model) | unpriced msgs |")
    L.append("|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|")
    for (m, t, arm), rs in sorted(cell.items(), key=lambda kv: (models.index(kv[0][0]), tasks.index(kv[0][1]), kv[0][2])):
        for r in sorted(rs, key=lambda r: r["rep"]):
            if "wtin" not in r: continue
            L.append("| %s | %s | %s | %d | %s | %d | %d | %d | %d | %d | %.4f | %d | %d | %s | %d |" % (m, t, arm, r["rep"], "yes" if r["ok"] else "**NO**", r["tin"], r["wtin"], r["tout"], r["turns"], r["rb"], r["cost"], r["wall"], r["denied"], r["workers"], r["unpriced"]))
    L.append("")
    L.append("## Losses (cells where ON cost more than OFF; median over verified reps)\n")
    for m in models:
        for t in tasks:
            a, b = agg(cell.get((m, t, "OFF"), [])), agg(cell.get((m, t, "ON"), []))
            if not a or not b: continue
            bad = [n for n, kk in (("prompt tokens", "tin"), ("cost", "cost"), ("wall time", "wall"), ("turns", "turns")) if b["med"][kk] > a["med"][kk]]
            if bad: L.append("- %s / %s: ON worse on %s (prompt tokens %s, cost %s, wall %s)" % (m, names[t], ", ".join(bad), pct(a["med"]["tin"], b["med"]["tin"]), pct(a["med"]["cost"], b["med"]["cost"]), pct(a["med"]["wall"], b["med"]["wall"])))
    L.append("")
if os.environ.get("REPORT_JSON"):   # chart data: one object per cell plus per-(model,task,arm) aggregates
    import json
    jd = {"cells": [dict(model=m, task=t, arm=arm, **r) for (m, t, arm), rs in sorted(cell.items()) for r in rs],
          "aggregates": [dict(model=m, task=t, arm=arm, n=a["n"], total=a["total"], best=a["best"], median=a["med"], ids=a["ids"]) for (m, t, arm), rs in sorted(cell.items()) for a in [agg(rs)] if a],
          "infra_dropped": {"%s/%s/%s" % k: v for k, v in infra.items()}}
    json.dump(jd, open(os.environ["REPORT_JSON"], "w"), indent=1, sort_keys=True)
open(out, "w").write("\n".join(L) + "\n")
print("\n".join(L))
