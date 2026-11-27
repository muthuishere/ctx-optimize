#!/usr/bin/env python3
"""Print the matrix from results.ndjson: host x arrival x technique -> final dims, restored."""
import sys, json
rows = [json.loads(l) for l in open(sys.argv[1])]
print("| host | arrival | technique | original | final dims the host stored | original restored | event order |")
print("|---|---|---|---|---|---|---|")
def squash(evs):  # collapse repeated Pre/Post pairs the model loops through
    out=[]; i=0
    while i < len(evs):
        if evs[i].startswith("PreToolUse") and i+1 < len(evs) and evs[i+1].startswith("PostTool") and "(" not in evs[i]+evs[i+1]:
            n=0
            while i+1 < len(evs) and evs[i]=="PreToolUse" and evs[i+1]=="PostToolUse": n+=1; i+=2
            out.append("PreToolUse PostToolUse" + (" x%d" % n if n>1 else "")); continue
        out.append(evs[i]); i+=1
    return out
for r in rows:
    r["events"]=squash(r["events"])
    dims = ", ".join("%s:%s" % (d["where"], d["dims"]) for d in r["dims"]) or "none"
    print("| %s | %s | %s | %s | %s | %s | %s |" % (r["host"], r["arrival"], r["tech"], r.get("orig"), dims, r["restored"], " ".join(r["events"])))
