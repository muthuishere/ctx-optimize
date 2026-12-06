#!/usr/bin/env python3
"""Token + cost accounting for one Claude Code cell, read from the host transcript on disk (never from prose).
Same accounting as e2e/source/run.sh: prompt tokens = input + cache creation + cache read, summed over every assistant message
(one usage block per message id; a streamed message is logged several times, the last copy wins).
Usage: measure.py <config-root> <session-id>   -> one tab-separated line:
  prompt_tokens out_tokens turns tool_result_bytes status cost_usd instr_seen model
List prices (USD per million tokens), https://platform.claude.com/docs/en/about-claude/pricing via the claude-api skill table cached 2026-11-03:
  Haiku 5.5  in 0.10  out 0.50  (prompts up to 100K; 0.50/2.50 beyond - no request here is near that)
  Sonnet 5.5 in 2.00  out 10.00 cache read 0.10 (published)
  cache write: 1.25x input for the 5-minute TTL, 2x input for the 1-hour TTL (standard multiples; Claude Code uses the 1-hour TTL).
  Haiku 5.5 cache read is not in the cached table: 0.05x input is ASSUMED (the ratio of Sonnet 5.5 and Opus 5.5). It moves a Haiku cell by well under a cent.
"""
import glob, json, os, sys

PRICES = {  # in, out, cache_read per MTok
    "haiku": (0.10, 0.50, 0.005),
    "sonnet": (2.00, 10.00, 0.10),
}

def main(root, sid):
    fs = glob.glob(os.path.join(root, "projects", "*", sid + ".jsonl"))
    if not fs:
        print("0\t0\t0\t0\tno-transcript\t0\t0\t-"); return
    msgs, rb, model, instr = {}, 0, "-", 0
    for n, l in enumerate(open(fs[0])):
        try: e = json.loads(l)
        except Exception: continue
        m = e.get("message") or {}
        if not msgs and "ctx-optimize" in l and e.get("type") not in ("assistant", "user"): instr = 1   # an instruction block / hook context naming ctx-optimize reached the model before turn 1
        if e.get("type") == "assistant" and m.get("id"):
            msgs[m["id"]] = m.get("usage") or {}
            model = m.get("model") or model
        if e.get("type") == "user" and isinstance(m.get("content"), list):
            for c in m["content"]:
                if isinstance(c, dict) and c.get("type") == "tool_result":
                    x = c.get("content"); rb += len(json.dumps(x)) if not isinstance(x, str) else len(x)
    fam = "haiku" if "haiku" in model else "sonnet" if "sonnet" in model else None
    tin = tout = 0; cost = 0.0
    for u in msgs.values():
        i, cw, cr, o = u.get("input_tokens", 0), u.get("cache_creation_input_tokens", 0), u.get("cache_read_input_tokens", 0), u.get("output_tokens", 0)
        tin += i + cw + cr; tout += o
        if fam:
            pi, po, pr = PRICES[fam]
            cc = u.get("cache_creation") or {}
            w1h = cc.get("ephemeral_1h_input_tokens", 0); w5 = cc.get("ephemeral_5m_input_tokens", 0)
            if w1h + w5 != cw: w1h, w5 = 0, cw   # no split reported: price it at the 5-minute rate
            cost += (i * pi + w5 * pi * 1.25 + w1h * pi * 2.0 + cr * pr + o * po) / 1e6
    print("%d\t%d\t%d\t%d\tok\t%.5f\t%d\t%s" % (tin, tout, len(msgs), rb, cost, instr, model))

main(sys.argv[1], sys.argv[2])
