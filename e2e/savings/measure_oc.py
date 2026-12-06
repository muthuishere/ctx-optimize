#!/usr/bin/env python3
"""Token accounting for one OpenCode cell, read from OpenCode's OWN SQLite session store (never from prose).
Same accounting as measure.py: prompt tokens = input + cache write + cache read, summed over every assistant message (one per model step);
output = output + reasoning (reasoning tokens are billed as output). Cost: the model is a FREE one, OpenCode reports cost 0 and there is no
list price to cite, so cost is 0 and the report shows $ as n/a.
Usage: measure_oc.py <opencode.db>  -> one tab-separated line, the same columns as measure.py:
  prompt_tokens out_tokens turns tool_result_bytes status cost_usd instr_seen model
instr_seen = 1 when the instruction text naming ctx-optimize is in OpenCode's stored instructions or in the first user/system material.
"""
import json, os, sqlite3, sys

def main(db):
    if not os.path.exists(db):
        print("0\t0\t0\t0\tno-transcript\t0\t0\t-"); return
    con = sqlite3.connect("file:%s?mode=ro" % db, uri=True)
    tin = tout = turns = rb = 0; model = "-"; instr = 0
    for (data,) in con.execute("select data from session_message order by seq"):
        try: d = json.loads(data)
        except Exception: continue
        if not isinstance(d, dict): continue
        t = d.get("tokens")
        if isinstance(t, dict) and d.get("model"):
            c = t.get("cache") or {}
            tin += t.get("input", 0) + c.get("read", 0) + c.get("write", 0)
            tout += t.get("output", 0) + t.get("reasoning", 0)
            turns += 1
            m = d["model"]; model = "%s/%s" % (m.get("providerID", "?"), m.get("id", "?"))
        for c in d.get("content", []) if isinstance(d.get("content"), list) else []:
            if isinstance(c, dict) and c.get("type") == "tool":
                body = (c.get("state") or {}).get("content")
                if isinstance(body, list):
                    rb += sum(len(p.get("text", "")) for p in body if isinstance(p, dict) and p.get("type") == "text")
    for tbl, col in (("instruction_blob", "value"), ("instruction_entry", "value"), ("instruction_state", "initial_values")):
        try:
            for (v,) in con.execute("select %s from %s" % (col, tbl)):
                if v and "ctx-optimize" in v: instr = 1
        except Exception: pass
    if turns == 0:
        print("0\t0\t0\t%d\tno-transcript\t0\t%d\t%s" % (rb, instr, model)); return
    print("%d\t%d\t%d\t%d\tok\t0\t%d\t%s" % (tin, tout, turns, rb, instr, model))

main(sys.argv[1])
