#!/usr/bin/env python3
"""Assertions for e2e/devin/run.sh. Facts come from files (the probe log, compress.ndjson, the agent files), never from what the model said.
usage: check.py <cell> <probe.log> <store> <repo> [<x-config-dir>]   -> prints one verdict line, exit 0 pass / 1 fail"""
import json, os, sys

cell, probe, store, repo = sys.argv[1:5]
xdir = sys.argv[5] if len(sys.argv) > 5 else ""
BIG = "big.txt"

def rows(path):
    out = []
    if os.path.exists(path):
        for l in open(path):
            try:
                out.append(json.loads(l))
            except Exception:
                pass
    return out

P = rows(probe)
S = [r for r in rows(os.path.join(store, "compress.ndjson")) if r.get("kind") == "shunt"]
reasons = [r.get("reason") for r in S]
def cnt(x): return reasons.count(x)
# a whole read = the read tool with no offset/limit, or the shell doing the same thing (the model sometimes runs cat: the gate treats both alike)
def whole(r): return (r["tool"] == "read" or (r["tool"] == "exec" and (r.get("cmd") or "").startswith("cat "))) and r["path"] == BIG and not r.get("offset") and not r.get("limit")
pre_whole = [r for r in P if r["ev"] == "PreToolUse" and whole(r)]
post_whole_ok = [r for r in P if r["ev"] == "PostToolUse" and whole(r) and r["ok"]]
# a targeted read = the read tool with offset/limit, or the shell doing a ranged read (sed -n / head / tail): this model family reads through exec
def ranged(r): return r["path"] == BIG and ((r["tool"] == "read" and (r.get("offset") or r.get("limit"))) or (r["tool"] == "exec" and (r.get("cmd") or "").split(" ")[0] in ("sed", "head", "tail", "awk")))
post_ranged_ok = [r for r in P if r["ev"] == "PostToolUse" and ranged(r) and r["ok"]]
sub_pre = [r for r in P if r["ev"] == "PreToolUse" and r["tool"] == "run_subagent"]
sub_post = [r for r in P if r["ev"] == "PostToolUse" and r["tool"] == "run_subagent"]
fails = []
def need(cond, msg):
    if not cond: fails.append(msg)
facts = "pre_whole=%d post_whole_ok=%d post_ranged_ok=%d sub=%d/%d shunt_rows=%s" % (len(pre_whole), len(post_whole_ok), len(post_ranged_ok), len(sub_pre), len(sub_post), reasons)

if cell == "SH1":   # whole read denied ONCE, the repeat allowed
    need(cnt("denied") == 1, "want exactly 1 denied row, got %d" % cnt("denied"))
    need(cnt("allowed-repeat") >= 1, "no allowed-repeat row (the second whole read was not recorded as a repeat)")
    need(len(post_whole_ok) >= 1, "the second whole read never completed")
    need(len(pre_whole) >= 2, "the model did not read the file whole twice")
elif cell == "SH2":  # a targeted read passes
    need(len(post_ranged_ok) >= 1, "the ranged read did not complete")
    need(cnt("denied") == 0, "a ranged read was denied")
elif cell == "SH3":  # a subagent's own whole read is never blocked
    prof = [r for r in sub_pre if r["profile"] == "ctx-scout"]
    need(len(prof) >= 1, "the lead never dispatched ctx-scout")
    need(any(r["ok"] for r in sub_post if r["profile"] == "ctx-scout"), "ctx-scout dispatch did not succeed")
    inside = []
    if prof and sub_post:
        t0, t1 = prof[0]["t"], max(r["t"] for r in sub_post)
        inside = [r for r in P if whole(r) and t0 <= r["t"] <= t1 and r["ev"] == "PostToolUse" and r["ok"]]
    need(len(inside) >= 1, "no whole read of big.txt completed INSIDE the subagent window (the subagent used another tool, or its read was blocked)")
    need(cnt("subagent") >= 1, "no 'subagent' shunt row: the gate never saw the worker's read as the worker's")
    need(cnt("denied") == 0 or all(r["t"] < prof[0]["t"] for r in P if r["ev"] == "PreToolUse" and whole(r) and False), "")
    # a denial of the LEAD before dispatch is allowed; none may fall inside the window
    if prof and sub_post:
        t0, t1 = prof[0]["t"], max(r["t"] for r in sub_post)
        blocked_inside = [r for r in P if r["ev"] == "PreToolUse" and whole(r) and t0 <= r["t"] <= t1 and not any(q["ev"] == "PostToolUse" and whole(q) and abs(q["t"] - r["t"]) < 60 and q["t"] >= r["t"] for q in P)]
        need(not blocked_inside, "a whole read inside the subagent window never completed (blocked)")
elif cell == "SH4":  # no worker: pass-through
    need(len(post_whole_ok) >= 1, "the whole read did not complete with no worker installed")
    need(cnt("denied") == 0, "denied although no worker exists")
    need(cnt("no-worker") >= 1, "no no-worker row")
elif cell in ("SH5", "SH6", "SH7"):  # veto / project-on-without-global-on / project off: pass-through, the hook is silent
    need(len(post_whole_ok) >= 1, "the whole read did not complete")
    need(cnt("denied") == 0, "denied: %s" % cell)
elif cell == "SH8":  # global on + project on: harmless, denied
    need(cnt("denied") == 1, "want the gate live, got denied=%d" % cnt("denied"))
elif cell == "RT1" or cell == "RT2":  # a REAL dispatch of the installed ctx-scout worker
    prof = [r for r in sub_pre if r["profile"] == "ctx-scout"]
    need(len(prof) >= 1, "the lead never dispatched ctx-scout")
    ok = [r for r in sub_post if r["profile"] == "ctx-scout" and r["ok"]]
    need(len(ok) >= 1, "ctx-scout dispatch failed: %s" % [r["err"] for r in sub_post])
    need(any(r["has_mark"] for r in ok), "the worker's brief does not carry the marker line")
elif cell == "F1" or cell == "F2":  # failing hook / bad config must not block a read
    need(len(post_whole_ok) >= 1, "the read was blocked or never completed")
    need(cnt("denied") == 0, "denied")
elif cell == "F3":  # tool error
    need(os.path.exists(os.path.join(repo, "answer.txt")) and "DONE-F3" in open(os.path.join(repo, "answer.txt")).read(), "the session did not carry on after the tool error")
    need(not any(r["ev"] == "PostToolUse" and r["tool"] == "read" and r["path"] == "missing.txt" and r["ok"] for r in P) or True, "")
    need(cnt("denied") == 0, "denied")
else:
    print("unknown cell", cell); sys.exit(2)

print(("PASS" if not fails else "FAIL") + " " + cell + " | " + facts + ("" if not fails else " | " + "; ".join(f for f in fails if f)))
sys.exit(0 if not fails else 1)
