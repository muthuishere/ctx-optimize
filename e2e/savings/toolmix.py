#!/usr/bin/env python3
"""What did the lead actually DO in each cell? Reads the lead transcripts of one run (found by the run's work-dir tag, e.g. ctxo-sav.zkFZBq,
which is in the project directory name of every cell workspace) and prints, per cell: tool-call counts, how many Bash calls ran the ctx-optimize
CLI, how many Agent/Task (worker) dispatches, and with --cmds the first 230 characters of every tool input.
Usage: toolmix.py <config-root> <work-dir-tag> [--cmds]      (the tag: the last path part of the run's "work" dir, with . kept as - )"""
import collections, glob, json, os, sys
root, tag, cmds = sys.argv[1], sys.argv[2].replace(".", "-"), "--cmds" in sys.argv
for d in sorted(glob.glob(os.path.join(root, "projects", "*" + tag + "*"))):
    cell = os.path.basename(d).split("-ws-")[-1]
    for f in glob.glob(d + "/*.jsonl"):
        c, ctxo, lines = collections.Counter(), 0, []
        for l in open(f):
            try: e = json.loads(l)
            except Exception: continue
            m = e.get("message") or {}
            if e.get("type") == "assistant" and isinstance(m.get("content"), list):
                for x in m["content"]:
                    if isinstance(x, dict) and x.get("type") == "tool_use":
                        c[x["name"]] += 1
                        if x["name"] == "Bash" and "ctx-optimize" in json.dumps(x.get("input")): ctxo += 1
                        lines.append("    %s %s" % (x["name"], json.dumps(x["input"])[:230]))
        disp = c.get("Agent", 0) + c.get("Task", 0)
        print("%s\ttools=%s\tctx-optimize-bash=%d\tworker-dispatches=%d" % (cell, json.dumps(dict(c), sort_keys=True), ctxo, disp))
        if cmds: print("\n".join(lines))
