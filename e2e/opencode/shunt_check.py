#!/usr/bin/env python3
"""DATA_DIR CELL METRICS: PASS/FAIL lines for one gate cell, read from opencode's session DB and compress.ndjson."""
import glob, json, sqlite3, sys

data, cell, metrics = sys.argv[1:4]
lead, child = [], []
for db in glob.glob(data + "/*.db"):
    con = sqlite3.connect("file:%s?mode=ro" % db, uri=True)
    for sid, parent, agent in con.execute("select id, parent_id, agent from session_v2"):
        for (d,) in con.execute("select data from session_message where session_id=? order by seq", (sid,)):
            for c in json.loads(d).get("content") or []:
                if isinstance(c, dict) and c.get("type") == "tool":
                    st = c.get("state") or {}
                    call = {"agent": agent, "name": c.get("name"), "input": st.get("input") or {}, "status": st.get("status"),
                            "blob": json.dumps(st.get("content")) + json.dumps(st.get("error"))}
                    (child if parent else lead).append(call)
rows = []
try:
    rows = [r for r in (json.loads(l) for l in open(metrics) if l.strip()) if r.get("kind") == "shunt"]
except OSError:
    pass


def check(ok, what, seen=""):
    print(("PASS " if ok else "FAIL ") + what + ("" if ok else " | " + str(seen)[:400]))


def whole(c):
    return c["name"] == "read" and str(c["input"].get("path", "")).endswith("big.txt") and not ({"offset", "limit"} & set(c["input"]))


denied = [c for c in lead if "ctx-optimize shunt" in c["blob"] and c["status"] == "error"]
brief = [(c["name"], c["input"], c["status"]) for c in lead + child]
opencode_rows = [r.get("reason") for r in rows if r.get("host") == "opencode"]
if cell == "gate":
    check(any(whole(c) for c in denied), "the lead's whole read was refused with the reason", brief)
    check(any(c["agent"] == "ctx-scout" and whole(c) and c["status"] == "completed" and "marker-5439" in c["blob"] for c in child),
          "ctx-scout read the whole file (subagent exempt)", brief)
    check(any(c["name"] == "read" and c["input"].get("offset") and c["status"] == "completed" for c in lead), "the lead's ranged read ran", brief)
    check("denied" in opencode_rows, "a shunt audit row with host=opencode", opencode_rows)
elif cell == "shell":
    check(any(c["name"] == "shell" for c in denied), "the lead's cat of the big file was refused", brief)
    check("denied" in opencode_rows, "a shunt audit row with host=opencode", opencode_rows)
elif cell == "workdir":
    check(any(c["input"].get("workdir") for c in denied), "a cat resolved from the call's workdir was refused", brief)
else:
    check(not denied, "nothing was refused", brief)
    check(any(whole(c) and c["status"] == "completed" for c in lead), "the whole read ran", brief)
    if cell == "noworker":
        check("no-worker" in opencode_rows, "the audit row says no-worker", opencode_rows)
