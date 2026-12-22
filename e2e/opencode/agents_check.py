#!/usr/bin/env python3
"""DATA_DIR WORKER_MODEL MARKER: one PASS/FAIL line per managed role, read from opencode's session DB."""
import glob, json, sqlite3, sys

data, worker, marker = sys.argv[1:4]
provider, _, model = worker.partition("/")
roles = ["ctx-scout", "ctx-builder", "ctx-researcher", "ctx-verifier"]
seen = {}
for db in glob.glob(data + "/*.db"):
    con = sqlite3.connect("file:%s?mode=ro" % db, uri=True)
    con.row_factory = sqlite3.Row
    for s in con.execute("select * from session_v2 where parent_id is not null"):
        msgs = [r["data"] for r in con.execute("select data from session_message where session_id=? order by seq", (s["id"],))]
        agent = s["agent"] if "agent" in s.keys() else ""
        seen.setdefault(agent, []).append((str(s["model"] if "model" in s.keys() else ""), "\n".join(msgs)))
for r in roles:
    runs = seen.get(r, [])
    if not runs:
        print("FAIL %s: no child session (agents seen: %s)" % (r, sorted(seen)))
        continue
    m, text = runs[0]
    if model in m and provider in m:
        print("PASS %s ran on the worker model %s" % (r, worker))
    else:
        print("FAIL %s ran on %s, not %s" % (r, m, worker))
    print(("PASS %s read the file" if marker in text else "FAIL %s never saw the file content") % r)
    if r == "ctx-scout":
        for line in text.split("\n"):
            for c in (json.loads(line).get("content") or []):
                if isinstance(c, dict) and c.get("type") == "tool" and c.get("name") == "shell":
                    st = c.get("state") or {}
                    ran = st.get("status") == "completed" and "ctx-optimize search" in json.dumps(st.get("input"))
                    print("%s ctx-scout shell command %s" % ("PASS" if ran else "FAIL", "ran" if ran else "did not run: %s %s %s" % (json.dumps(st.get("input"))[:200], st.get("status"), json.dumps(st.get("error"))[:200])))
