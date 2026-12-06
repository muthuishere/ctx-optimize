#!/usr/bin/env python3
"""Observation + verdicts for e2e/switches/run.sh. Everything is read from files the host and the hooks wrote
(Claude transcript jsonl, Devin sessions.db, compress.ndjson, the artifact dir), never from what a model said.
  check.py observe <host> <session-id|case-dir> <store> <repo>   -> one JSON observation on stdout
  check.py eval <cell> <host> <obs.json>                         -> one JSON verdict line
  check.py report <verdicts.ndjson> <out.md> <meta.json>         -> table on stdout + md file; exit 1 on any FAIL/flaky"""
import sys, json, os, glob, sqlite3, importlib.util

HERE = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("dims", os.path.join(HERE, "..", "images", "dims.py"))
dims = importlib.util.module_from_spec(spec); spec.loader.exec_module(dims)
SEQ = "seq 1 20000"
MARK = "Original:"

def text_of(c):
    if isinstance(c, str): return c
    if isinstance(c, list): return "".join(b.get("text", "") for b in c if isinstance(b, dict))
    return ""

def claude_calls(sid):
    files = glob.glob(os.path.expanduser("~/.claude*/projects/*/%s.jsonl" % sid))
    uses, results, order = {}, {}, []
    for f in files[:1]:
        for l in open(f):
            j = json.loads(l); m = j.get("message")
            if not isinstance(m, dict) or not isinstance(m.get("content"), list): continue
            for b in m["content"]:
                if b.get("type") == "tool_use":
                    if b["id"] not in uses: order.append(b["id"])  # the transcript repeats an assistant block as it streams
                    uses[b["id"]] = (b["name"], b.get("input") or {})
                elif b.get("type") == "tool_result": results[b["tool_use_id"]] = text_of(b.get("content"))
    return [(uses[i][0], uses[i][1], results.get(i)) for i in order]

def devin_calls(cdir):
    db = sqlite3.connect("file:" + os.path.expanduser("~/.local/share/devin/cli/sessions.db") + "?mode=ro", uri=True)
    r = db.execute("select id from sessions where working_directory=? order by created_at desc limit 1", (os.path.realpath(cdir),)).fetchone()
    if not r: return []
    uses, results, order = {}, {}, []
    for nid, cm in db.execute("select node_id,chat_message from message_nodes where session_id=? order by node_id", (r[0],)):
        m = json.loads(cm)
        for tc in m.get("tool_calls") or []:
            if tc["id"] not in uses: order.append(tc["id"])
            uses[tc["id"]] = (tc["name"], tc.get("arguments") or {})
        if m.get("role") == "tool": results[m.get("tool_call_id")] = text_of(m.get("content"))
    return [(uses[i][0], uses[i][1], results.get(i)) for i in order]

def observe(host, key, store, repo):
    calls = claude_calls(key) if host == "claude" else devin_calls(key)
    out = []
    for name, inp, res in calls:
        tgt = inp.get("command") or inp.get("file_path") or inp.get("path") or ""
        out.append({"tool": name, "target": tgt[:200], "len": len(res or ""), "marker": MARK in (res or ""), "has_result": res is not None, "head": (res or "")[:100].replace("\n", " ")})
    rows = []
    p = os.path.join(store, "compress.ndjson")
    if os.path.exists(p):
        for l in open(p):
            e = json.loads(l)
            if e.get("kind") == "decision": rows.append({"tool": e.get("tool"), "outcome": e.get("outcome"), "reason": e.get("reason", ""), "host": e.get("host")})
    arts = [a for a in glob.glob(os.path.join(store, "artifacts", "*")) if os.path.isfile(a)]
    d = dims.claude(key) if host == "claude" else dims.devin(key)
    edges = sorted({max(int(x) for x in i["dims"].split("x")) for i in d if i.get("dims") and "x" in i["dims"] and "None" not in i["dims"]})
    return {"calls": out, "rows": rows, "artifacts": len(arts), "image_edges": edges}

SHELL = {"claude": "Bash", "devin": "exec"}

def first(calls, pred):
    for c in calls:
        if pred(c): return c

def shell_rows(o, host):
    return [r for r in o["rows"] if r["tool"] == SHELL[host]]

def verdict_cell(cell, host, o):
    """-> (expected, observed, ok)"""
    out_on, img_on = {"A": (0, 0), "ON": (1, 1), "B": (1, 0), "C": (0, 1), "D": (0, 0), "E1": (1, 1), "E2": (0, 0), "E3": (1, 1),
                      "H1": (0, 0), "H2": (1, 1), "H3": (0, 0), "T": (0, 1), "U": (1, 0),
                      "S1": (0, 0), "S2": (1, 1)}[cell]
    sh = first(o["calls"], lambda c: c["tool"] == SHELL[host] and c["target"].strip() == SEQ)
    sr = shell_rows(o, host); nshell = sum(1 for c in o["calls"] if c["tool"] == SHELL[host])
    comp = sum(1 for r in sr if r["outcome"] == "compressed"); dis = sum(1 for r in sr if r["reason"] == "disabled")
    big = first(o["calls"], lambda c: c["target"].endswith("big.txt") and c["tool"].lower() == "read")
    edges = o["image_edges"]; long_edge = max(edges) if edges else None
    bits_e, bits_o, ok = [], [], True
    if sh is None:
        return ("a %s call of '%s'" % (SHELL[host], SEQ), "model never ran it; calls=%s" % [c["tool"] for c in o["calls"]], False)
    if out_on:
        bits_e.append("seq compressed (marker, artifact, compressed row, 0 disabled)")
        good = sh["marker"] and o["artifacts"] >= 1 and comp >= 1 and dis == 0
        if cell == "U":  # audit off (default): compression happened, and not one row was written
            bits_e[-1] = "seq compressed (marker, artifact) and compress.ndjson has 0 rows (audit off)"
            good = sh["marker"] and o["artifacts"] >= 1 and len(o["rows"]) == 0
    else:
        bits_e.append("seq unchanged (no marker, no artifact, 0 compressed, one disabled row per shell call)")
        good = (not sh["marker"]) and sh["len"] > 1500 and o["artifacts"] == 0 and comp == 0
        # H1: nothing installed, so no hook ran at all (no rows); everywhere else one disabled row per shell call
        # T: switched ON but the repo's raised thresholds let it through: a pass-through row that is NOT "disabled"
        if cell == "T": good = good and dis == 0 and len(sr) >= 1
        else: good = good and ((len(o["rows"]) == 0) if cell == "H1" else (dis >= nshell and nshell >= 1))
    bits_o.append("seq head=%r marker=%s len=%d artifacts=%d compressed=%d disabled=%d (shell calls %d)" % (sh["head"][:50], sh["marker"], sh["len"], o["artifacts"], comp, dis, nshell))
    ok &= good
    if big is not None:
        gb = big["marker"] if out_on else not big["marker"]
        bits_e.append("big read %s" % ("compressed" if out_on else "unchanged")); bits_o.append("read marker=%s" % big["marker"]); ok &= gb
    else:
        bits_o.append("read big.txt not called (not asserted)")
    # on: our shrink = 1024. off: whatever the host does itself (Claude keeps 1920, Devin caps at 1344), anything above 1024
    bits_e.append("image long edge %s" % ("1024" if img_on else "> 1024 (host's own)")); bits_o.append("image edges=%s" % edges)
    ok &= (long_edge == 1024) if img_on else (long_edge is not None and long_edge > 1024)
    return ("; ".join(bits_e), "; ".join(bits_o), bool(ok))

def verdict_flip(host, o):
    # a call the host itself failed (tool-failed row, short error text) is not a data point: the model retries it
    seqs = [c for c in o["calls"] if c["tool"] == SHELL[host] and c["target"].strip() == SEQ and (c["marker"] or c["len"] > 1500)]
    seq_rows = [r["outcome"] if r["outcome"] == "compressed" else r["reason"] or r["outcome"] for r in shell_rows(o, host)]
    seq_rows = [r for r in seq_rows if r in ("compressed", "disabled")]
    exp = "3 seq calls: marker yes/no/yes; shell rows compressed/disabled/compressed"
    obs = "seq markers=%s; shell rows=%s" % ([c["marker"] for c in seqs[:4]], seq_rows)
    ok = len(seqs) >= 3 and [c["marker"] for c in seqs[:3]] == [True, False, True] and seq_rows[:3] == ["compressed", "disabled", "compressed"]
    return (exp, obs, ok)

def cmd_eval(cell, host, path):
    o = json.load(open(path))
    e, ob, ok = verdict_flip(host, o) if cell == "F" else verdict_cell(cell, host, o)
    print(json.dumps({"cell": cell, "host": host, "expected": e, "observed": ob, "pass": ok}))

DESC = {"A": "nothing set (dark default)", "ON": "config input-compress on", "B": "input-compress text on only",
        "C": "input-compress image on only", "D": "input-compress on + all off", "E1": "global all off, project all on",
        "E2": "global all on, project all off", "E3": "project input-compress on only", "F": "text off then on mid-session",
        "T": "project lines/bytes raised: big result passes through, image still shrunk", "G": "output_delegation default / on / off (delegate run)", "H1": "fresh host, nothing installed",
        "H2": "after one config input-compress on (hooks installed by it)", "H3": "after config input-compress off", "U": "text on, audit at its default (off): compressed, no rows",
        "S1": "scope: global input-compress on, project input-compress off -> project off wins", "S2": "scope: global input-compress off (explicit), project on -> project on wins"}

def cmd_report(vpath, out, meta):
    meta = json.load(open(meta)); by = {}
    for l in open(vpath):
        v = json.loads(l); by.setdefault((v["cell"], v["host"]), []).append(v)
    lines = ["| cell | host | expected | observed | result |", "|---|---|---|---|---|"]; bad = 0; tally = {}
    order = sorted(by, key=lambda k: (k[0] != "G", k[1], k[0]))
    for (cell, host) in sorted(by, key=lambda k: (k[1], k[0])):
        vs = by[(cell, host)]; p = sum(1 for v in vs if v["pass"])
        res = "PASS %d/%d" % (p, len(vs)) if p == len(vs) else ("FLAKY %d/%d" % (p, len(vs)) if p else "FAIL 0/%d" % len(vs))
        if p != len(vs): bad += 1
        obs = " || ".join("run%d: %s" % (i + 1, v["observed"]) for i, v in enumerate(vs)) if p != len(vs) else vs[0]["observed"]
        lines.append("| %s %s | %s | %s | %s | %s |" % (cell, DESC.get(cell, ""), host, vs[0]["expected"], obs, res))
        t = tally.setdefault(host, [0, 0]); t[0] += p; t[1] += len(vs)
    hdr = ["# switches e2e %s" % meta.get("date", ""), "", "commit %s; claude %s; devin %s; klark %s" % (meta.get("commit"), meta.get("claude"), meta.get("devin"), meta.get("klark")), ""]
    tail = ["", "run passes: " + ", ".join("%s %d/%d" % (h, a, b) for h, (a, b) in sorted(tally.items())), "overall: %s" % ("FAIL (%d cells)" % bad if bad else "PASS")]
    body = "\n".join(hdr + lines + tail) + "\n"
    open(out, "w").write(body); print(body); sys.exit(1 if bad else 0)

if __name__ == "__main__":
    a = sys.argv[1:]
    if a[0] == "observe": print(json.dumps(observe(*a[1:5])))
    elif a[0] == "eval": cmd_eval(*a[1:4])
    elif a[0] == "report": cmd_report(*a[1:4])
