#!/usr/bin/env python3
"""Session usage report for a Claude Code session, read from its own transcript jsonl AFTER or DURING the run, from outside.

Reads only. Nothing is injected into the session. Provider-recorded usage is summed as recorded (never estimated);
duplicated streamed lines of one assistant message (same message.id) are counted once (the line with the largest
output_tokens wins, the later line on a tie). Anything that is not in the transcript is printed as MISSING.

usage_report.py --transcript FILE | --session ID [--config-dir DIR] [--label L] [--grade grade.json] [--json OUT] [--md OUT] [--poll SECS]
"""
import argparse, glob, json, os, sys, time, datetime

HERE = os.path.dirname(os.path.abspath(__file__))
MISSING = "MISSING"


def find_transcript(session, config_dir):
    dirs = [config_dir] if config_dir else [os.environ.get("CLAUDE_CONFIG_DIR", ""), os.path.expanduser("~/.claude")]
    for d in [x for x in dirs if x]:
        hits = glob.glob(os.path.join(d, "projects", "*", session + ".jsonl"))
        if hits:
            return hits[0]
    return None


def parse_ts(s):
    try:
        return datetime.datetime.fromisoformat(s.replace("Z", "+00:00")).timestamp()
    except Exception:
        return None


def load(path):
    rows = []
    with open(path, errors="replace") as f:
        for line in f:
            try:
                rows.append(json.loads(line))
            except Exception:
                pass  # a half-written last line while polling
    return rows


def analyse(path, extra_paths=()):
    rows = []
    for p in (path, *extra_paths):
        rows += load(p)
    best, tool_ids, tool_counts, result_bytes, ts, models = {}, {}, {}, {}, [], {}
    uses = {}  # tool_use_id -> tool name, for attributing result bytes
    host_cost = None
    session_id = None
    for d in rows:
        t = d.get("type")
        if d.get("sessionId") and not session_id:
            session_id = d["sessionId"]
        if t == "cost-state":
            host_cost = d  # last one wins
        if t not in ("assistant", "user"):
            continue
        tsv = parse_ts(d.get("timestamp", ""))
        if tsv:
            ts.append(tsv)
        m = d.get("message") or {}
        content = m.get("content")
        if t == "assistant":
            mid = m.get("id")
            u = m.get("usage") or {}
            if mid and u:
                prev = best.get(mid)
                if prev is None or u.get("output_tokens", 0) >= prev["usage"].get("output_tokens", 0):
                    best[mid] = {"usage": u, "model": m.get("model")}
            if isinstance(content, list):
                for b in content:
                    if isinstance(b, dict) and b.get("type") == "tool_use" and b.get("id") not in tool_ids:
                        tool_ids[b["id"]] = b.get("name", "?")
                        tool_counts[b.get("name", "?")] = tool_counts.get(b.get("name", "?"), 0) + 1
        elif isinstance(content, list):
            for b in content:
                if isinstance(b, dict) and b.get("type") == "tool_result":
                    c = b.get("content")
                    n = len(c.encode()) if isinstance(c, str) else len(json.dumps(c).encode())
                    name = tool_ids.get(b.get("tool_use_id"), "?")
                    r = result_bytes.setdefault(name, {"results": 0, "bytes": 0, "empty_content_results": 0})
                    r["results"] += 1
                    if n == 0 and d.get("toolUseResult") is not None:
                        r["empty_content_results"] += 1  # this host variant keeps the body in toolUseResult; its size is not what the model saw
                    r["bytes"] += n
    best = {k: v for k, v in best.items() if v["model"] != "<synthetic>"}
    per_model = {}
    tot = {"input": 0, "output": 0, "cache_read": 0, "cache_write": 0, "cache_write_5m": 0, "cache_write_1h": 0}
    split_known = True
    for e in best.values():
        u = e["usage"]
        tot["input"] += u.get("input_tokens", 0); tot["output"] += u.get("output_tokens", 0)
        tot["cache_read"] += u.get("cache_read_input_tokens", 0)
        cw = u.get("cache_creation_input_tokens", 0); tot["cache_write"] += cw
        cc = u.get("cache_creation")
        if isinstance(cc, dict) and ("ephemeral_5m_input_tokens" in cc or "ephemeral_1h_input_tokens" in cc):
            tot["cache_write_5m"] += cc.get("ephemeral_5m_input_tokens", 0); tot["cache_write_1h"] += cc.get("ephemeral_1h_input_tokens", 0)
        else:
            split_known = False; tot["cache_write_5m"] += cw  # no split recorded: priced as 5m, flagged in the report
        mdl = e["model"] or "?"
        models[mdl] = models.get(mdl, 0) + 1
        pm = per_model.setdefault(mdl, {"input": 0, "output": 0, "cache_read": 0, "cache_write": 0})
        pm["input"] += u.get("input_tokens", 0); pm["output"] += u.get("output_tokens", 0)
        pm["cache_read"] += u.get("cache_read_input_tokens", 0); pm["cache_write"] += cw
    ts.sort()
    wall = (ts[-1] - ts[0]) if len(ts) >= 2 else None
    return {"session_id": session_id or MISSING, "turns_deduped_assistant_messages": len(best), "tokens": tot,
            "cache_write_split_recorded": split_known, "tool_calls": dict(sorted(tool_counts.items())),
            "tool_calls_total": sum(tool_counts.values()), "tool_result_bytes": dict(sorted(result_bytes.items())),
            "wall_seconds": wall, "first_ts": ts[0] if ts else None, "last_ts": ts[-1] if ts else None,
            "models": models, "tokens_per_model": per_model, "host_cost": host_cost, "raw_lines": len(rows)}


def price_by_model(path, extra_paths, prices):
    rows = []
    for p in (path, *extra_paths):
        rows += load(p)
    best = {}
    for d in rows:
        if d.get("type") != "assistant":
            continue
        m = d.get("message") or {}; mid = m.get("id"); u = m.get("usage") or {}
        if m.get("model") == "<synthetic>":
            continue
        if mid and u and (mid not in best or u.get("output_tokens", 0) >= best[mid][0].get("output_tokens", 0)):
            best[mid] = (u, m.get("model"))
    out, total, ok = {}, 0.0, True
    for u, model in best.values():
        p = prices["models"].get(model)
        if not p:
            ok = False; out.setdefault(model, {"priced": False}); continue
        cc = u.get("cache_creation") if isinstance(u.get("cache_creation"), dict) else None
        w5 = cc.get("ephemeral_5m_input_tokens", 0) if cc else u.get("cache_creation_input_tokens", 0)
        w1 = cc.get("ephemeral_1h_input_tokens", 0) if cc else 0
        c = (u.get("input_tokens", 0) * p["input"] + u.get("output_tokens", 0) * p["output"] + u.get("cache_read_input_tokens", 0) * p["cache_read"]
             + w5 * p["cache_write_5m"] + w1 * p["cache_write_1h"]) / 1e6
        o = out.setdefault(model, {"priced": True, "usd": 0.0}); o["usd"] += c; total += c
    return {"label": "COMPUTED-FROM-ACTUAL-USAGE", "usd": round(total, 4) if ok else MISSING, "per_model": out,
            "price_source": prices["source"], "price_date": prices["fetched"]}


def prefix_split(path, prices):
    """Fixed prefix vs per-turn growth, main transcript only. Context of a turn = input + cache_read + cache_write tokens
    as recorded. Prefix P = context of the FIRST assistant message (system prompt, tools, CLAUDE.md, skills, task prompt).
    Prefix cost = P written once + P re-read on every later turn; everything else is growth + output. COMPUTED from recorded usage."""
    seen, ctx, model = {}, [], None
    for d in load(path):
        if d.get("type") != "assistant":
            continue
        m = d.get("message") or {}; u = m.get("usage") or {}
        if m.get("model") == "<synthetic>" or not m.get("id") or not u:
            continue
        if m["id"] not in seen:
            seen[m["id"]] = len(ctx); ctx.append(0)
        ctx[seen[m["id"]]] = u.get("input_tokens", 0) + u.get("cache_read_input_tokens", 0) + u.get("cache_creation_input_tokens", 0)
        model = m.get("model")
    p = prices["models"].get(model)
    if not ctx or not p:
        return MISSING
    P, n = ctx[0], len(ctx)
    prefix_usd = (P * p["cache_write_1h"] + (n - 1) * P * p["cache_read"]) / 1e6
    return {"label": "COMPUTED-FROM-ACTUAL-USAGE (prefix cost assumes the prefix was written at the 1h rate once, then read each later turn)",
            "turns": n, "prefix_tokens_turn1": P, "context_tokens_last_turn": ctx[-1], "context_growth_tokens": ctx[-1] - P,
            "context_per_turn": ctx, "prefix_usd": round(prefix_usd, 4)}


def report(args):
    path = args.transcript or (find_transcript(args.session, args.config_dir) if args.session else None)
    if not path or not os.path.exists(path):
        return {"error": "transcript not found", "session": args.session}
    sub = sorted(glob.glob(os.path.join(path[:-6], "subagents", "*.jsonl")))
    prices = json.load(open(args.prices))
    a = analyse(path, sub)
    r = {"label": args.label or MISSING, "transcript": path, "subagent_transcripts": len(sub), **a}
    r["cost"] = price_by_model(path, sub, prices)
    r["prefix_split"] = prefix_split(path, prices)
    hc = a.pop("host_cost", None); r.pop("host_cost", None)
    r["host_reported_cost_usd"] = {"label": "HOST-REPORTED (Claude Code cost-state line; a cross-check, not our computation)",
                                   "usd": hc.get("totalCostUSD") if hc else MISSING}
    if args.grade and os.path.exists(args.grade):
        g = json.load(open(args.grade))
        r["grade"] = {"all_pass": g.get("all_pass"), "score": g.get("score"), "score_max": g.get("score_max"),
                      "behaviour_pass": g.get("behaviour_pass"), "behaviour_fail": g.get("behaviour_fail")}
    else:
        r["grade"] = MISSING
    return r


def md(r):
    if "error" in r:
        return "ERROR: " + r["error"]
    t = r["tokens"]
    L = ["# Session usage: %s" % r["label"], "", "- session id: %s" % r["session_id"], "- transcript: %s (+%d subagent files)" % (r["transcript"], r["subagent_transcripts"]),
         "- model(s): %s" % ", ".join("%s (%d msgs)" % kv for kv in r["models"].items()),
         "- wall time: %s" % ("%.0f s" % r["wall_seconds"] if r["wall_seconds"] is not None else MISSING),
         "- assistant messages (deduped by id): %d" % r["turns_deduped_assistant_messages"], "",
         "| metric | value | basis |", "|---|---|---|",
         "| input tokens (uncached) | %d | provider usage as recorded |" % t["input"],
         "| output tokens | %d | provider usage as recorded |" % t["output"],
         "| cache-read tokens | %d | provider usage as recorded |" % t["cache_read"],
         "| cache-write tokens | %d (5m %d, 1h %d%s) | provider usage as recorded |" % (t["cache_write"], t["cache_write_5m"], t["cache_write_1h"], "" if r["cache_write_split_recorded"] else "; split not recorded, priced as 5m"),
         "| tool calls | %d | %s |" % (r["tool_calls_total"], ", ".join("%s %d" % kv for kv in r["tool_calls"].items()) or "none"),
         "| cost | %s | %s |" % (r["cost"]["usd"], r["cost"]["label"]),
         "| host-reported cost | %s | %s |" % (r["host_reported_cost_usd"]["usd"], "cross-check"),
         "| prefix vs growth | %s | context of turn 1 vs last turn |" % (("prefix %d tok, last-turn context %d tok (+%d), prefix cost %s USD" % (r["prefix_split"]["prefix_tokens_turn1"], r["prefix_split"]["context_tokens_last_turn"], r["prefix_split"]["context_growth_tokens"], r["prefix_split"]["prefix_usd"])) if isinstance(r["prefix_split"], dict) else MISSING),
         "| tests | %s | grading script |" % (json.dumps(r["grade"]) if isinstance(r["grade"], dict) else MISSING), "",
         "Tool result bytes returned to the model (bytes, not tokens): " + (", ".join("%s %d in %d results%s" % (k, v["bytes"], v["results"], " (%d with empty content: bytes MISSING)" % v["empty_content_results"] if v["empty_content_results"] else "") for k, v in r["tool_result_bytes"].items()) or MISSING),
         "", "Prices: %s, %s. " % (r["cost"]["price_source"], r["cost"]["price_date"])]
    return "\n".join(L) + "\n"


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--transcript"); ap.add_argument("--session"); ap.add_argument("--config-dir")
    ap.add_argument("--label"); ap.add_argument("--grade"); ap.add_argument("--json"); ap.add_argument("--md")
    ap.add_argument("--prices", default=os.path.join(HERE, "prices.json")); ap.add_argument("--poll", type=float, default=0)
    args = ap.parse_args()
    while True:
        r = report(args)
        if args.json:
            json.dump(r, open(args.json, "w"), indent=1, default=str)
        if args.md:
            open(args.md, "w").write(md(r))
        if args.poll:
            t = r.get("tokens")
            print(time.strftime("%H:%M:%S"), "msgs=%s out=%s cread=%s cwrite=%s tools=%s usd=%s" % (r.get("turns_deduped_assistant_messages"), t and t["output"], t and t["cache_read"], t and t["cache_write"], r.get("tool_calls_total"), r.get("cost", {}).get("usd")), flush=True)
            time.sleep(args.poll)
            continue
        print(md(r) if not args.json else "wrote " + args.json)
        return 1 if "error" in r else 0


if __name__ == "__main__":
    sys.exit(main())
