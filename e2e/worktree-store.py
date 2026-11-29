#!/usr/bin/env python3
"""Observation + verdicts + report for e2e/worktree-store.sh. Everything is read from files the hosts wrote (Claude
transcript jsonl, Devin sessions.db) or from the CLI, never from a claim by a model.
  worktree-store.py rec <verdicts.ndjson> <id> <host> <1|0> <desc> <evidence>   append one assertion
  worktree-store.py observe <host> <session-id|case-dir>                      JSON: ctx calls, results, final answer
  worktree-store.py ask <host> <old|main> <obs.json> <verdicts.ndjson> <run>   verdicts for one question
  worktree-store.py report <verdicts.ndjson> <out.md> <meta.json>              table; exit 1 on any FAIL"""
import sys, json, os, re, glob, sqlite3, importlib.util

HERE = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("sw", os.path.join(HERE, "switches", "check.py"))
sw = importlib.util.module_from_spec(spec); spec.loader.exec_module(sw)
SHELL = {"claude": "Bash", "devin": "exec"}
CTX = re.compile(r"ctx-optimize\s+(query|card|nodes|edges|explain|path|affected|change-plan|hubs|status|fresh)\b")
WANT = {"old": ("computeInvoiceTax", "computeLineTax"), "main": ("computeLineTax", "computeInvoiceTax")}

def final_claude(sid):
    last = ""
    for f in glob.glob(os.path.expanduser("~/.claude*/projects/*/%s.jsonl" % sid))[:1]:
        for l in open(f):
            j = json.loads(l); m = j.get("message")
            if j.get("type") == "assistant" and isinstance(m, dict) and isinstance(m.get("content"), list):
                t = "".join(b.get("text", "") for b in m["content"] if b.get("type") == "text").strip()
                if t: last = t
    return last

def final_devin(cdir):
    db = sqlite3.connect("file:" + os.path.expanduser("~/.local/share/devin/cli/sessions.db") + "?mode=ro", uri=True)
    r = db.execute("select id from sessions where working_directory=? order by created_at desc limit 1", (os.path.realpath(cdir),)).fetchone()
    last = ""
    if r:
        for nid, cm in db.execute("select node_id,chat_message from message_nodes where session_id=? order by node_id", (r[0],)):
            m = json.loads(cm)
            if m.get("role") == "assistant":
                t = sw.text_of(m.get("content")).strip()
                if t: last = t
    return last

def observe(host, key):
    calls = sw.claude_calls(key) if host == "claude" else sw.devin_calls(key)
    out = []
    for name, inp, res in calls:
        tgt = inp.get("command") or inp.get("file_path") or inp.get("path") or ""
        out.append({"tool": name, "target": tgt[:300], "result": (res or "")[:1500], "has_result": res is not None})
    return {"calls": out, "final": final_claude(key) if host == "claude" else final_devin(key)}

def add(v, rec):
    open(v, "a").write(json.dumps(rec) + "\n")

def ask(host, where, obs_path, v, run):
    o = json.load(open(obs_path)); want, other = WANT[where]
    ctx = [c for c in o["calls"] if c["tool"] == SHELL[host] and CTX.search(c["target"]) and c["has_result"]]
    fin = o["final"]
    def q(id_, desc, ok, ev): add(v, {"id": id_, "host": host, "run": run, "desc": desc, "pass": bool(ok), "evidence": ev})
    q("ask-%s-ran" % where, "%s pane ran a ctx-optimize read command (from the transcript)" % where, bool(ctx),
      ("cmd=%r" % ctx[0]["target"][:140]) if ctx else "no ctx-optimize command among calls=%s" % [(c["tool"], c["target"][:60]) for c in o["calls"]])
    res = " ".join(c["result"] for c in ctx)
    q("ask-%s-graph" % where, "ctx-optimize output names %s and not %s" % (want, other), want in res and other not in res,
      "result head=%r" % res[:260].replace("\n", " | "))
    ok = want in fin and other not in fin and "tax.go" in fin and re.search(r"(?<![0-9])4(?![0-9])", fin) is not None
    q("ask-%s-answer" % where, "final answer names %s with billing/tax.go and line 4, never %s" % (want, other), ok, "answer=%r" % fin[:300].replace("\n", " | "))

def report(vpath, out, meta):
    meta = json.load(open(meta)); rows = [json.loads(l) for l in open(vpath)]
    ids = []
    for r in rows:
        k = (r["id"], r["host"], r.get("run", ""))
        if k not in ids: ids.append(k)
    lines = ["# worktree-store e2e %s" % meta["date"], "",
             "commit %s; %s; devin %s; klark %s; run %s" % (meta["commit"], meta["claude"], meta["devin"], meta["klark"], meta["run"]), "",
             "| id | host | assertion | result | evidence |", "|---|---|---|---|---|"]
    bad = 0
    for r in rows:
        if not r["pass"]: bad += 1
        lines.append("| %s | %s | %s | %s | %s |" % (r["id"], r["host"], r["desc"].replace("|", "/"), "PASS" if r["pass"] else "FAIL", ("%s" % r["evidence"]).replace("|", "/").replace("\n", " ")[:420]))
    lines += ["", "assertions: %d, failed: %d" % (len(rows), bad), "overall: %s" % ("PASS" if not bad and rows else "FAIL")]
    open(out, "w").write("\n".join(lines) + "\n"); print("\n".join(lines[-3:]))
    sys.exit(1 if bad or not rows else 0)

if __name__ == "__main__":
    a = sys.argv[1:]
    if a[0] == "rec": add(a[1], {"id": a[2], "host": a[3], "run": "", "desc": a[5], "pass": a[4] == "1", "evidence": a[6]})
    elif a[0] == "observe": print(json.dumps(observe(a[1], a[2])))
    elif a[0] == "ask": ask(a[1], a[2], a[3], a[4], a[5])
    elif a[0] == "report": report(a[1], a[2], a[3])
