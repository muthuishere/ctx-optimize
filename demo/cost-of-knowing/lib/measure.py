#!/usr/bin/env python3
"""Measurement helpers for demo/cost-of-knowing/run.sh. Standard library only. No model, no network.
Subcommands: baseline | hook | image | graph  (each appends a section to $OUT/results.json)."""
import json, os, re, subprocess, sys, time, hashlib, struct, math, statistics

OUT = os.environ.get("OUT", "."); ENVD = os.environ
RES = os.path.join(OUT, "results.json")

def load():
    return json.load(open(RES)) if os.path.exists(RES) else {}
def save(d):
    json.dump(d, open(RES, "w"), indent=1, sort_keys=True)
def stats(b):  # b: bytes
    return {"bytes": len(b), "lines": b.count(b"\n"), "est_tokens": len(b) // 4}
def run(cmd, inp=None, env=None, cwd=None):
    return subprocess.run(cmd, input=inp, capture_output=True, cwd=cwd, env=env)

def baseline(names):
    d = load(); rows = {}
    for n in names:
        rows[n] = stats(open(os.path.join(OUT, "baseline", n), "rb").read())
    d["baseline"] = {"basis": "est_tokens = bytes // 4, an ESTIMATE, not a tokenizer count", "files": rows}; save(d)

def mkpayload(kind, text, cwd):
    if kind == "Read":
        p = "gson/src/main/java/com/google/gson/Gson.java"
        resp = {"type": "text", "file": {"filePath": p, "content": text, "numLines": text.count("\n"), "startLine": 1, "totalLines": text.count("\n")}}; ti = {"file_path": p}
    elif kind == "Grep":
        resp = {"mode": "content", "content": text, "numLines": text.count("\n")}; ti = {"pattern": "toJson"}
    else:
        resp = {"stdout": text, "stderr": "", "interrupted": False, "isImage": False}; ti = {"command": "(demo command)"}
    return json.dumps({"hook_event_name": "PostToolUse", "tool_name": kind, "tool_input": ti, "tool_response": resp,
                       "session_id": "demo", "cwd": cwd, "transcript_path": ""}).encode()

def shown(kind, out):
    h = json.loads(out)["hookSpecificOutput"]["updatedToolOutput"]
    if kind == "Read": return h["file"]["content"]
    if kind in ("Grep",): return h["content"]
    if kind == "Bash": return h["stdout"] if isinstance(h, dict) else h
    return json.dumps(h)

def hook(pairs, corpus):
    """pairs: name:Kind. Runs the REAL hook (ctx-optimize hook post-tool) on a Claude-shaped payload, then recovers a line."""
    d = load(); rows = {}
    os.makedirs(os.path.join(OUT, "compress"), exist_ok=True)
    for pr in pairs:
        n, kind = pr.split(":")
        raw = open(os.path.join(OUT, "baseline", n), "rb").read()
        t0 = time.time()
        r = run(["ctx-optimize", "hook", "post-tool"], inp=mkpayload(kind, raw.decode("utf-8", "replace"), corpus))
        ms = (time.time() - t0) * 1000
        row = {"tool_shape": kind, "before": stats(raw), "hook_wall_ms": round(ms, 1), "hook_rc": r.returncode}
        if not r.stdout.strip():
            row["after"] = None; row["note"] = "hook passed through (no replacement): " + r.stderr.decode()[:200]
            rows[n] = row; continue
        open(os.path.join(OUT, "compress", n + ".hook.json"), "wb").write(r.stdout)
        text = shown(kind, r.stdout).encode()
        open(os.path.join(OUT, "compress", n + ".preview.txt"), "wb").write(text)
        row["after"] = stats(text)
        row["saved_bytes_pct"] = round(100 * (1 - len(text) / len(raw)), 1)
        lines = text.decode().split("\n")
        m = re.match(r"Original: (\S+)", lines[0])
        sv = re.search(r"read-lines (\S+) --from (\d+) --to (\d+)", "\n".join(lines[:3]))
        pr_lines = [l for l in lines[2:] if re.match(r"^\d+ \| ", l)]
        row["preview_lines_kept"] = len(pr_lines)
        row["preview_head"] = lines[:2]
        row["tail_kept"] = pr_lines[-1][:140] if pr_lines else None
        row["counts_line_present"] = any(re.search(r"\d+ (lines|omitted|more)", l) for l in lines)
        if m:
            art = m.group(1)
            row["artifact_identical_to_original"] = open(art, "rb").read() == raw
            # recover an exact original line from the middle that the preview does NOT show
            shown_nums = {int(l.split(" | ")[0]) for l in pr_lines}
            orig_lines = raw.decode("utf-8", "replace").split("\n")
            target = next((k for k in range(len(orig_lines) // 2, len(orig_lines)) if k + 1 not in shown_nums and orig_lines[k].strip()), None)
            if target is not None:
                rr = run(["ctx-optimize", "read-lines", art, "--from", str(target + 1), "--to", str(target + 1)])
                got = rr.stdout.decode().strip()
                row["recovery"] = {"line_no": target + 1, "original": orig_lines[target], "read_lines_output": got, "exact": orig_lines[target] in got}
        rows[n] = row
    d["text_compression"] = rows; save(d)

def png_dims(p):
    b = open(p, "rb").read(24)
    return struct.unpack(">II", b[16:24])
def est_tokens(w, h):  # internal/imgshrink/imgshrink.go EstTokens: ceil(w/28)*ceil(h/28)
    return ((w + 27) // 28) * ((h + 27) // 28)

def image(png, corpus):
    sha0 = hashlib.sha256(open(png, "rb").read()).hexdigest(); sz0 = os.path.getsize(png); w0, h0 = png_dims(png)
    payload = json.dumps({"hook_event_name": "PreToolUse", "tool_name": "Read", "tool_input": {"file_path": png}, "session_id": "demo", "cwd": corpus}).encode()
    r = run(["ctx-optimize", "hook", "pre-tool"], inp=payload)
    d = load(); row = {"original": {"file": png, "bytes": sz0, "w": w0, "h": h0, "est_tokens": est_tokens(w0, h0), "sha256": sha0}}
    if not r.stdout.strip():
        row["note"] = "hook passed through: " + r.stderr.decode()[:200]
    else:
        out = json.loads(r.stdout)["hookSpecificOutput"]
        newp = out["updatedInput"].get("file_path") or out["updatedInput"].get("path")
        w1, h1 = png_dims(newp) if newp.lower().endswith(".png") else (0, 0)
        row["shrunk"] = {"file": newp, "bytes": os.path.getsize(newp), "w": w1, "h": h1, "est_tokens": est_tokens(w1, h1), "under_store": newp.startswith(ENVD["CTX_OPTIMIZE_STORE"])}
        row["est_tokens_saved_pct"] = round(100 * (1 - est_tokens(w1, h1) / est_tokens(w0, h0)), 1)
    row["original_untouched"] = hashlib.sha256(open(png, "rb").read()).hexdigest() == sha0
    row["estimator"] = "ceil(w/28)*ceil(h/28), internal/imgshrink/imgshrink.go EstTokens; an estimate, not the provider's billed count"
    d["image"] = row; save(d)

def timed(cmd, cwd, n=3):
    ts, last = [], b""
    for _ in range(n):
        t0 = time.perf_counter(); r = run(cmd, cwd=cwd); ts.append((time.perf_counter() - t0) * 1000); last = r.stdout + (r.stderr if r.returncode else b"")
    return min(ts), last

def graph(corpus):
    d = load(); g = {"uptime": subprocess.run(["uptime"], capture_output=True, text=True).stdout.strip()}
    nodes = json.loads(run(["ctx-optimize", "nodes", "--kind", "method", "--json"], cwd=corpus).stdout)
    edges = json.loads(run(["ctx-optimize", "edges", "--relation", "calls", "--json"], cwd=corpus).stdout)
    simple = lambda lab: lab.split(".")[-1]
    by_name = {}
    for n in nodes: by_name.setdefault(simple(n["label"]), []).append(n)
    callers_of = {}
    for e in edges: callers_of.setdefault(e["target"], set()).add(e["source"].split("::")[0])
    srcs = [os.path.join(dp, f) for dp, _, fs in os.walk(corpus) for f in fs if f.endswith(".java") and ".ctxoptimize" not in dp]
    text = {s: open(s, errors="replace").read().split("\n") for s in srcs}
    decl = re.compile(r"^\s*(@\w+(\(.*\))?\s+)*((public|protected|private|static|final|abstract|synchronized|default|native)\s+)*(<[^>]+>\s+)?[\w<>\[\],.? ]+\s+%s\s*\(.*[{;]\s*$")
    def truth_files(name):
        pat = re.compile(r"(?<![\w])%s\s*\(" % re.escape(name)); dp = re.compile(decl.pattern % re.escape(name))
        fs = set()
        for s, ls in text.items():
            for l in ls:
                st = l.strip()
                if st.startswith(("*", "//", "/*")) or not pat.search(l): continue
                head = st.split(name)[0].strip().split(" ")[-1] if st.split(name)[0].strip() else ""
                if dp.match(l) and head not in ("return", "new", "throw", "else", "="): continue
                fs.add(os.path.relpath(s, corpus))
        return fs
    uniq = {n: v[0] for n, v in by_name.items() if len(v) == 1 and len(n) > 3 and n[0].islower()}
    tp = fp = fn = 0; per = []; miss_examples = []
    for name, nd in uniq.items():
        tr = truth_files(name)
        if not tr: continue
        gr = callers_of.get(nd["id"], set())
        t, g_ = tr, gr
        tp += len(t & g_); fp += len(g_ - t); fn += len(t - g_)
        per.append({"symbol": nd["label"], "truth_files": len(t), "graph_files": len(g_), "hit": len(t & g_), "missed": sorted(t - g_)[:3], "extra": sorted(g_ - t)[:3]})
    amb = [n for n, v in by_name.items() if len(v) > 1]
    amb_hit = sum(1 for n in amb if any(callers_of.get(x["id"]) for x in by_name[n]))
    g["correctness"] = {"method": "file-level callers. Ground truth = files whose code lines contain NAME( outside comments and outside the declaration line, for methods whose simple name is defined exactly once. Graph = source files of 'calls' edges into that method node. Heuristic ground truth: textual, not a compiler.",
                        "unique_name_methods_scored": len(per), "tp": tp, "fp": fp, "fn": fn,
                        "recall": round(tp / (tp + fn), 3) if tp + fn else None, "precision": round(tp / (tp + fp), 3) if tp + fp else None,
                        "methods_with_all_callers_found": sum(1 for p in per if p["hit"] == p["truth_files"]), "methods_with_a_miss": sum(1 for p in per if p["missed"]),
                        "overloaded_or_repeated_name_methods": len(amb), "of_which_graph_has_any_caller_edge": amb_hit,
                        "worst_misses": sorted([p for p in per if p["missed"]], key=lambda p: -(p["truth_files"] - p["hit"]))[:8]}
    # cost comparison on the 3 uniquely named methods with the most truth caller files
    top = sorted(per, key=lambda p: -p["truth_files"])[:3]
    qs = []
    for p in top:
        label = p["symbol"]; short = simple(label); nd = uniq[short]; rel = nd["source"]; loc = nd["location"]
        a, b = [int(x) for x in re.findall(r"\d+", loc)[:2]]
        row = {"symbol": label, "def": rel + ":" + loc}
        for verb in ("card", "change-plan", "affected"):
            ms, o = timed(["ctx-optimize", verb, label], corpus)
            open(os.path.join(OUT, "graph", "%s.%s.txt" % (label, verb)), "wb").write(o)
            row[verb] = {"best_of_3_ms": round(ms, 1), **stats(o)}
        ms, o = timed(["rg", "-n", r"\b%s\(" % short, "--glob", "*.java", "."], corpus)
        open(os.path.join(OUT, "graph", "%s.rg.txt" % label), "wb").write(o); row["grep_callers"] = {"best_of_3_ms": round(ms, 1), **stats(o)}
        whole = open(os.path.join(corpus, rel), "rb").read(); row["read_whole_def_file"] = stats(whole)
        sl = b"".join(text[os.path.join(corpus, rel)][i].encode() + b"\n" for i in range(a - 1, b)); row["read_def_slice_only"] = stats(sl)
        qs.append(row)
    g["queries"] = qs
    d["graph"] = g; save(d)

if __name__ == "__main__":
    c = sys.argv[1]
    if c == "payload":
        sys.stdout.write(mkpayload(sys.argv[2], open(sys.argv[3], errors="replace").read(), sys.argv[4]).decode()); sys.exit(0)
    if c == "shown":
        sys.stdout.write(shown(sys.argv[2], sys.stdin.read())); sys.exit(0)
    if c == "baseline": baseline(sys.argv[2:])
    elif c == "hook": hook(sys.argv[3:], sys.argv[2])
    elif c == "image": image(sys.argv[2], sys.argv[3])
    elif c == "graph": os.makedirs(os.path.join(OUT, "graph"), exist_ok=True); graph(sys.argv[2])
