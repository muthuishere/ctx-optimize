#!/usr/bin/env python3
"""Compare a new run's chart JSON (report.py with REPORT_JSON=...) with older runs' JSON, per model and task, medians of verified reps.
Usage: compare.py <new.json> <label>=<old.json> [<label>=<old.json> ...]   -> markdown on stdout
Columns: prompt tokens and $ saved by ON vs OFF (positive = ON cheaper), per source; a source is only comparable for the models it contains."""
import json, sys, collections
def load(p):
    d = json.load(open(p)); a = {}
    for x in d["aggregates"]: a[(x["model"], x["task"], x["arm"])] = x
    return a
srcs = [("NEW", load(sys.argv[1]))] + [(s.split("=", 1)[0], load(s.split("=", 1)[1])) for s in sys.argv[2:]]
model = sorted({k[0] for _, a in srcs[:1] for k in a})[0]
tasks = ["noisy", "nav", "log", "image", "edit"]
pct = lambda o, n: "n/a" if not o else "%+.0f%%" % (100 * (o - n) / o)
print("| task (%s, medians of verified reps) | %s |" % (model, " | ".join("%s: tokens / $ / wall" % s for s, _ in srcs)))
print("|---|%s|" % "|".join("---" for _ in srcs))
tot = {s: collections.Counter() for s, _ in srcs}
for t in tasks:
    row = []
    for s, a in srcs:
        o, n = a.get((model, t, "OFF")), a.get((model, t, "ON"))
        if not o or not n: row.append("-"); continue
        om, nm = o["median"], n["median"]
        row.append("%s / %s / %s" % (pct(om["tin"], nm["tin"]), pct(om["cost"], nm["cost"]), pct(om["wall"], nm["wall"])))
        for k in ("tin", "cost", "wall"): tot[s]["o" + k] += om[k]; tot[s]["n" + k] += nm[k]
    print("| %s | %s |" % (t, " | ".join(row)))
print("| **sum of the five medians** | %s |" % " | ".join("%s / %s / %s" % (pct(tot[s]["otin"], tot[s]["ntin"]), pct(tot[s]["ocost"], tot[s]["ncost"]), pct(tot[s]["owall"], tot[s]["nwall"])) if tot[s]["otin"] else "-" for s, _ in srcs))
