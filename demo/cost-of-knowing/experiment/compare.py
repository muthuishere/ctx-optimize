#!/usr/bin/env python3
"""Build COMPARISON.md from raw/pairN/arm{A,B}.usage.json + grade.json. No guessing: absent data prints MISSING.
usage: compare.py [--task2 2,3] [--pilot 1] > COMPARISON.md"""
import json, os, sys, statistics, argparse
HERE = os.path.dirname(os.path.abspath(__file__))
ap = argparse.ArgumentParser(); ap.add_argument("--pilot", default="1"); ap.add_argument("--task2", default="2,3"); a = ap.parse_args()
M = "MISSING"

def get(p, arm):
    f = os.path.join(HERE, "raw", "pair%s" % p, "arm%s.usage.json" % arm)
    if not os.path.exists(f): return None
    r = json.load(open(f)); r["ctx_calls"] = ctx_calls(r.get("transcript"), r.get("label", "")); return r

import re
def ctx_calls(t, label=""):
    out = {"bash_mentioning_ctx_optimize": 0, "graph_verbs": 0, "outside_path_mentions": []}
    if not t or not os.path.exists(t): return out
    seen = set()
    for l in open(t, errors="replace"):
        try: d = json.loads(l)
        except Exception: continue
        if d.get("type") != "assistant": continue
        for b in (d.get("message") or {}).get("content") or []:
            if isinstance(b, dict) and b.get("type") == "tool_use" and b["id"] not in seen:
                seen.add(b["id"]); s = json.dumps(b.get("input", {}))
                own = re.sub(r"pair(\d+) arm(\w)", r"pair\1-arm\2", label)
                for m in re.findall(r"pair\d+-arm[AB]", s):
                    if m != own: out["outside_path_mentions"].append(m)
                for needle in ("ctxo-ab-exp/store", "ctxo-ab-exp/cfg", "ctxo-ab-exp/gson-origin", "demo-cost-of-knowing", "cost-of-knowing/experiment", "grader/Hidden"):
                    if needle in s: out["outside_path_mentions"].append(needle)
                if "ls /Users/muthuishere/ctxo-ab-exp" in s or "ctxo-ab-exp/ " in s or "ctxo-ab-exp\\\"" in s: out["outside_path_mentions"].append("listing of the experiment root")
                if "ctx-optimize" in s:
                    out["bash_mentioning_ctx_optimize"] += 1
                    if any(v in s for v in ("query", "card", "change-plan", "affected", " path ", "nodes", "edges", "read-lines")): out["graph_verbs"] += 1
    return out

def api_s(r):
    f = os.path.join(HERE, "raw", "pair%s" % r["label"].split()[0][4:], "arm%s.stream.jsonl" % r["label"].split()[1][3:])
    if not os.path.exists(f): return None
    for l in open(f, errors="replace"):
        try: d = json.loads(l)
        except Exception: continue
        if d.get("type") == "result": return d.get("duration_api_ms", 0) / 1000
    return None

def metrics(r):
    if not r: return None
    t = r["tokens"]; ps = r.get("prefix_split") if isinstance(r.get("prefix_split"), dict) else None
    return {"assistant msgs": r["turns_deduped_assistant_messages"], "tool calls": r["tool_calls_total"], "uncached input tok": t["input"], "output tok": t["output"],
            "cache-read tok": t["cache_read"], "cache-write tok": t["cache_write"],
            "tool-result bytes": sum(v["bytes"] for v in r["tool_result_bytes"].values()),
            "wall s": r["wall_seconds"], "API duration s (stream result)": api_s(r), "cost USD (computed)": r["cost"]["usd"] if r["cost"]["usd"] != M else None,
            "prefix tok (turn 1)": ps and ps["prefix_tokens_turn1"], "last-turn context tok": ps and ps["context_tokens_last_turn"],
            "prefix cost USD": ps and ps["prefix_usd"], "non-prefix cost USD (growth + output)": (r["cost"]["usd"] - ps["prefix_usd"]) if ps and r["cost"]["usd"] != M else None, "grader score": (r["grade"] or {}).get("score") if isinstance(r["grade"], dict) else None,
            "grader all_pass": (r["grade"] or {}).get("all_pass") if isinstance(r["grade"], dict) else None}

def pct(a_, b_):
    try:
        return "%+.0f%%" % (100 * (b_ - a_) / a_) if a_ else "n/a"
    except Exception: return M
fmt = lambda v: M if v is None else ("{:,.4g}".format(v) if isinstance(v, float) else str(v) if isinstance(v, (bool, str)) else "{:,}".format(v))

def pair_table(p):
    A, B = get(p, "A"), get(p, "B")
    if not A or not B: return ["(pair %s: not collected yet)" % p, ""], None, None
    ma, mb = metrics(A), metrics(B)
    L = ["| metric | A (OFF) | B (ON) | B vs A |", "|---|---:|---:|---:|"]
    for k in ma:
        va, vb = ma[k], mb[k]
        L.append("| %s | %s | %s | %s |" % (k, fmt(va), fmt(vb), pct(va, vb) if isinstance(va, (int, float)) and not isinstance(va, bool) and isinstance(vb, (int, float)) else ""))
    L += ["", "- models: A %s, B %s; session ids A %s, B %s" % (list(A["models"]), list(B["models"]), A["session_id"], B["session_id"]),
          "- B contamination/use check: A tool calls mentioning ctx-optimize: %d (must be 0); B tool calls mentioning ctx-optimize: %d, of which graph verbs: %d" % (A["ctx_calls"]["bash_mentioning_ctx_optimize"], B["ctx_calls"]["bash_mentioning_ctx_optimize"], B["ctx_calls"]["graph_verbs"]),
          "- isolation check (tool inputs that mention paths outside the arm's own worktree): A %s; B %s" % (sorted(set(A["ctx_calls"]["outside_path_mentions"])) or "none", sorted(set(B["ctx_calls"]["outside_path_mentions"])) or "none"),
          "- tool calls A: %s ; B: %s" % (A["tool_calls"], B["tool_calls"]), ""]
    return L, ma, mb

out = ["# COMPARISON: ctx-optimize OFF vs ON on gson (final report, 3 pairs)", "",
       "Rules: no savings claim without evidence; one pair is one sample per arm; token counts are provider usage as recorded in the agent's own transcript (deduped by message id); cost is COMPUTED-FROM-ACTUAL-USAGE with prices.json (source/date inside); anything not in the transcript is MISSING. See README.md for how OFF/ON is realised and what is NOT equalised.", "",
       "## Pilot: easy task 1 (pair %s), recorded, not evidence of savings" % a.pilot, "",
       "Task finished in under a minute with 6 to 10 Bash calls; flags without --tools (no Grep/Glob). The fixed prefix dominates cost.", ""]
L, _, _ = pair_table(a.pilot); out += L
out += ["## Hardened task 2", ""]
rows = {}
for p in a.task2.split(","):
    out += ["### Pair %s" % p, ""]; L, ma, mb = pair_table(p); out += L
    if ma: rows[p] = (ma, mb)
if len(rows) >= 2:
    out += ["### Across %d task-2 pairs (B vs A per pair, then mean and sample sd)" % len(rows), "", "| metric | " + " | ".join("pair %s" % p for p in rows) + " | mean | sd |", "|---|" + "---:|" * (len(rows) + 2)]
    for k in next(iter(rows.values()))[0]:
        vs = []
        for p, (ma, mb) in rows.items():
            x, y = ma[k], mb[k]
            vs.append(100 * (y - x) / x if isinstance(x, (int, float)) and not isinstance(x, bool) and isinstance(y, (int, float)) and x else None)
        ok = [v for v in vs if v is not None]
        if ok: out.append("| %s | %s | %+.0f%% | %s |" % (k, " | ".join(("%+.0f%%" % v) if v is not None else M for v in vs), statistics.mean(ok), ("%.0f" % statistics.stdev(ok)) if len(ok) > 1 else "n/a"))
    out.append("")
out += ["## Cost assumptions", "", "Sonnet 5.5 list prices from prices.json, 1h cache-write rate where the transcript records a 1h split. Host-reported cost (Claude Code's own line) is in each usage.md as a cross-check. The one-off graph build for arm B (about 2 s on this corpus, raw/pairN/armB-setup.log) is not in arm B's tokens or wall time.", "",
        "## Limitations (fill in with the verdict once the coordinator closes the experiment)", "",
        "- 2 to 3 pairs, one sample per arm per pair: not a statistically powered comparison. Model nondeterminism and the agent's own search path dominate.",
        "- One codebase (gson), one language (Java), one kind of task (feature across many files).",
        "- Not equalised: the owner's global CLAUDE.md and skills load in both arms; arm B has the pointer files; no filesystem sandbox between arms; arms run concurrently so API latency is shared.",
        "- No Maven on this machine: agents verify with a javac helper, the grader runs a javac harness, not the project's own test suite.",
        "- Correctness is the hidden grader's 24 behaviour + 4 convention checks (task 2), not a human review."]
v = os.path.join(HERE, "VERDICT.md")
if os.path.exists(v): out += ["", open(v).read()]
print("\n".join(out))
