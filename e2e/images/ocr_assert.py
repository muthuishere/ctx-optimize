#!/usr/bin/env python3
"""ADR 56 OCR-card e2e verdict for one case. Reads the PRODUCT hook's own rows (compress.ndjson, numbers only), the host's stored image
dims (dims.py) and the agent's final answer, and compares them with what the case expects. Prints one JSON row; exit 0 = PASS.
  ocr_assert.py <host> <kind code|color|full> <store> <code> <answer-file> <dims-json> <baseline-dims>"""
import sys, json, os, re
from datetime import datetime
host, kind, store, code, ansf, dims, base = sys.argv[1:8]
answer = open(ansf).read() if os.path.exists(ansf) else ""
rows = []
p = os.path.join(store, "compress.ndjson")
if os.path.exists(p):
    rows = [json.loads(l) for l in open(p) if l.strip()]
img = [r for r in rows if r.get("kind") == "image"]
cards = [r for r in img if r.get("reason") == "card"]
variants = sorted(r.get("pct") for r in img if r.get("reason") == "variant")
fallbacks = [r.get("fallback") for r in img if r.get("fallback")]
dims = json.loads(dims or "[]")
stored = [d["dims"] for d in dims if d.get("dims")]
fails = []
# the card must be served exactly once: a second card row LATER is the loop the spec forbids. Rows inside one 2-second burst are ONE model turn:
# Devin answers "read the full-resolution version" with two PARALLEL reads of the same path (plain + image_size "full", seen 2026-12-03 in its own
# session db), and the hook cannot tell them from a re-read. That costs one extra ~270-token card, never a loop, so it is counted as one burst and shown.
def _ts(r):
    try: return datetime.fromisoformat(r["ts"]).timestamp()
    except Exception: return 0.0
stamps = sorted(_ts(r) for r in cards)
bursts = (1 + sum(1 for a, b in zip(stamps, stamps[1:]) if b - a > 2.0)) if stamps else 0
if bursts != 1: fails.append("card bursts = %d, card rows = %d (want exactly 1 burst)" % (bursts, len(cards)))
if fallbacks: fails.append("fell back to shrink: %s" % fallbacks)
if kind == "code":
    if "IMG-" + code not in answer: fails.append("answer lacks IMG-%s" % code)
    # Claude's default card is text-first: the pure-text question must cost 0 image reads (owner, 2026-12-04). Devin is reported, not failed:
    # it does not trust OCR text alone (spike + product e2e), so its pixel read on this case is a known cost the table shows.
    if host in ("claude", "windows-claude") and variants: fails.append("read pixels on a pure-text question (variants read: %s)" % variants)
elif kind == "color":
    if "red" not in answer.lower(): fails.append("answer lacks 'red'")
    if not variants: fails.append("no variant was read for a colour question")
elif kind == "full":
    if "IMG-" + code not in answer: fails.append("answer lacks IMG-%s" % code)
    if 100 not in variants: fails.append("the full copy was never read (variants read: %s)" % variants)
    # base = the smallest width that still counts as full resolution: Claude stores the 1920 original, Devin caps what it stores
    # itself (1344 and 1568 wide seen on different runs), so the check is "at least the host's cap", never exact
    if base and not any(int(d.split("x")[0]) >= int(base) for d in stored): fails.append("host stored %s, want a width >= %s" % (stored, base))
print(json.dumps({"host": host, "case": kind, "pass": not fails, "fails": fails, "card_rows": len(cards), "card_bursts": bursts, "variants_read": variants,
                  "stored_dims": stored, "ocr_lines": [r.get("ocr_lines") for r in cards], "rec_pct": [r.get("rec_pct") for r in cards],
                  "engine": [r.get("engine") for r in cards], "ms": [r.get("ms") for r in cards],
                  "card_tokens_est": [r.get("tokens_after") for r in cards], "tries": int(os.environ.get("TRIES", "1"))}))
sys.exit(1 if fails else 0)
