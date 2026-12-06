#!/usr/bin/env python3
"""Token + cost accounting for one Claude Code cell, read from the host transcripts on disk (never from prose).
Same accounting as e2e/source/run.sh: prompt tokens = input + cache creation + cache read, summed over every assistant message
(one usage block per message id; a streamed message is logged several times, the last copy wins).

The LEAD is <root>/projects/*/<sid>.jsonl. Its WORKERS (subagents) are <root>/projects/*/<sid>/subagents/agent-*.jsonl, each with an
agent-*.meta.json naming the agent type and model. The first version of this script read the lead only, so a cell that delegated work to a
cheaper subagent looked cheaper than it was (workers' tokens were missing). Since 2026-12-06 the headline columns are LEAD + WORKERS and the
lead alone is reported beside them. Every message is priced at its OWN model's list price (a haiku worker under a sonnet lead).

Usage: measure.py <config-root> <session-id>   -> one tab-separated line:
  1 prompt_tokens(lead+workers) 2 out_tokens(lead+workers) 3 turns(lead) 4 tool_result_bytes(lead) 5 status 6 cost_usd(lead+workers)
  7 instr_seen 8 lead_model | 9 lead_prompt_tokens 10 lead_out_tokens 11 lead_cost_usd 12 worker_prompt_tokens 13 worker_out_tokens
  14 worker_msgs 15 worker_cost_usd 16 worker_tool_result_bytes 17 workers (type:model[xN];... or -) 18 dispatches(lead Agent/Task calls)
  19 unpriced_msgs (messages of a model with no price row, counted as 0 cost)
Columns 1-8 are the original format; run.sh/report.py of older runs read only those.
List prices (USD per million tokens), https://platform.claude.com/docs/en/about-claude/pricing via the claude-api skill table cached 2026-11-03:
  Haiku 5.5  in 0.10  out 0.50  (prompts up to 100K; 0.50/2.50 beyond - no request here is near that)
  Sonnet 5.5 in 2.00  out 10.00 cache read 0.10 (published)
  cache write: 1.25x input for the 5-minute TTL, 2x input for the 1-hour TTL (standard multiples; Claude Code uses the 1-hour TTL).
  Haiku 5.5 cache read is not in the cached table: 0.05x input is ASSUMED (the ratio of Sonnet 5.5 and Opus 5.5). It moves a Haiku cell by well under a cent.
"""
import collections, glob, json, os, sys

PRICES = {  # in, out, cache_read per MTok
    "haiku": (0.10, 0.50, 0.005),
    "sonnet": (2.00, 10.00, 0.10),
}

def fam(model):
    return "haiku" if "haiku" in model else "sonnet" if "sonnet" in model else None

def tally(paths):
    """-> (msgs {(file, id): (model, usage)}, tool_result_bytes, instr, dispatches)"""
    msgs, rb, instr, disp = {}, 0, 0, 0
    for p in paths:
        first = True
        for l in open(p):
            try: e = json.loads(l)
            except Exception: continue
            m = e.get("message") or {}
            if first and "ctx-optimize" in l and e.get("type") not in ("assistant", "user"): instr = 1   # an instruction block / hook context naming ctx-optimize reached the model before turn 1
            if e.get("type") == "assistant" and m.get("id"):
                first = False
                msgs[(p, m["id"])] = (m.get("model") or "-", m.get("usage") or {})
                if isinstance(m.get("content"), list):
                    disp += sum(1 for c in m["content"] if isinstance(c, dict) and c.get("type") == "tool_use" and c.get("name") in ("Agent", "Task"))
            if e.get("type") == "user" and isinstance(m.get("content"), list):
                for c in m["content"]:
                    if isinstance(c, dict) and c.get("type") == "tool_result":
                        x = c.get("content"); rb += len(json.dumps(x)) if not isinstance(x, str) else len(x)
    return msgs, rb, instr, disp

def price(msgs):
    """-> prompt tokens, out tokens, cost, unpriced message count"""
    tin = tout = unpriced = 0; cost = 0.0
    for model, u in msgs.values():
        i, cw, cr, o = u.get("input_tokens", 0), u.get("cache_creation_input_tokens", 0), u.get("cache_read_input_tokens", 0), u.get("output_tokens", 0)
        tin += i + cw + cr; tout += o
        f = fam(model)
        if model == "<synthetic>": continue   # Claude Code's own placeholder messages (no API call, no usage)
        if not f: unpriced += 1; continue
        pi, po, pr = PRICES[f]
        cc = u.get("cache_creation") or {}
        w1h = cc.get("ephemeral_1h_input_tokens", 0); w5 = cc.get("ephemeral_5m_input_tokens", 0)
        if w1h + w5 != cw: w1h, w5 = 0, cw   # no split reported: price it at the 5-minute rate
        cost += (i * pi + w5 * pi * 1.25 + w1h * pi * 2.0 + cr * pr + o * po) / 1e6
    return tin, tout, cost, unpriced

def main(root, sid):
    fs = glob.glob(os.path.join(root, "projects", "*", sid + ".jsonl"))
    if not fs:
        print("0\t0\t0\t0\tno-transcript\t0\t0\t-" + "\t0" * 8 + "\t-\t0\t0"); return
    lead, rb, instr, disp = tally(fs[:1])
    subs = sorted(glob.glob(os.path.join(os.path.dirname(fs[0]), sid, "subagents", "agent-*.jsonl")))
    work, wrb, _, _ = tally(subs)
    kinds = collections.Counter()
    for s in subs:
        try: mt = json.load(open(s[:-len(".jsonl")] + ".meta.json"))
        except Exception: mt = {}
        wm = {m for (p, _), (m, _) in work.items() if p == s} or {mt.get("model", "-")}
        kinds["%s:%s" % (mt.get("agentType", "?"), ",".join(sorted(wm)))] += 1
    lmodel = next((m for m, _ in reversed(list(lead.values())) if m != "-"), "-")
    ltin, ltout, lcost, lun = price(lead)
    wtin, wtout, wcost, wun = price(work)
    wl = ";".join("%s x%d" % (k, v) for k, v in sorted(kinds.items())) or "-"
    print("%d\t%d\t%d\t%d\tok\t%.5f\t%d\t%s\t%d\t%d\t%.5f\t%d\t%d\t%d\t%.5f\t%d\t%s\t%d\t%d" % (
        ltin + wtin, ltout + wtout, len(lead), rb, lcost + wcost, instr, lmodel,
        ltin, ltout, lcost, wtin, wtout, len(work), wcost, wrb, wl, disp, lun + wun))

main(sys.argv[1], sys.argv[2])
