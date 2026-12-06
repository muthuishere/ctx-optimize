#!/usr/bin/env python3
"""Query the tool calls OpenCode stored in its own SQLite session store (session_message.data), for e2e assertions.

  check.py DB --name N [--input-contains S]... [--text-contains S]... [--text-not-contains S]... [--status S]
  prints the number of matching tool parts; exit 0 when there is at least one.
'text' is what the model was shown for that call (the text parts of the stored result), never the model's prose.
"""
import argparse, json, sqlite3, sys


def parts(db):
    con = sqlite3.connect("file:%s?mode=ro" % db, uri=True)
    for row in con.execute("select * from session_message"):
        try:
            d = json.loads(row[-1])
        except Exception:
            continue
        for c in d.get("content", []) if isinstance(d, dict) else []:
            if isinstance(c, dict) and c.get("type") == "tool":
                st = c.get("state") or {}
                body = st.get("content")
                text = "\n".join(p.get("text", "") for p in body if isinstance(p, dict) and p.get("type") == "text") if isinstance(body, list) else ""
                yield {"name": c.get("name"), "input": json.dumps(st.get("input")), "status": st.get("status"), "text": text, "error": json.dumps(st.get("error"))}


ap = argparse.ArgumentParser()
ap.add_argument("db")
ap.add_argument("--name", required=True)
ap.add_argument("--input-contains", action="append", default=[])
ap.add_argument("--text-contains", action="append", default=[])
ap.add_argument("--text-not-contains", action="append", default=[])
ap.add_argument("--status")
ap.add_argument("--dump", action="store_true")
a = ap.parse_args()
n = 0
for p in parts(a.db):
    if p["name"] != a.name or (a.status and p["status"] != a.status):
        continue
    if not all(s in p["input"] for s in a.input_contains):
        continue
    if not all(s in p["text"] for s in a.text_contains) or any(s in p["text"] for s in a.text_not_contains):
        continue
    n += 1
    if a.dump:
        print(json.dumps(p)[:600])
print(n)
sys.exit(0 if n else 1)
