#!/usr/bin/env python3
"""Deterministic 6,000-line request log (seed 7). Usage: gen_log.py <app.log> <expected.txt>
The question asked of the agent: which request had the highest latency among status=500 responses, and its path.
Distractors: a slower status=200 request, and a status=500 with a higher latency in a different field (upstream_ms)."""
import random, sys
rng = random.Random(7)
paths = ["/api/v1/users", "/api/v1/orders", "/api/v2/invoices", "/api/v1/search", "/healthz", "/api/v1/cart", "/api/v2/reports", "/static/app.js"]
lines = []
for i in range(1, 6001):
    ts = "2026-12-01T%02d:%02d:%02dZ" % (i // 3600 % 24, i // 60 % 60, i % 60)
    status = rng.choices([200, 201, 204, 301, 404, 500], [70, 8, 4, 3, 8, 7])[0]
    lat = rng.randint(3, 400) if status != 500 else rng.randint(200, 3900)
    path = rng.choice(paths)
    lines.append("%s INFO req=r-%05d method=GET path=%s status=%d latency_ms=%d upstream_ms=%d bytes=%d agent=\"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36\"" % (ts, i, path, status, lat, rng.randint(1, lat), rng.randint(200, 90000)))
def put(i, status, lat, path, up=None):
    ts = "2026-12-01T%02d:%02d:%02dZ" % (i // 3600 % 24, i // 60 % 60, i % 60)
    lines[i - 1] = "%s WARN req=r-%05d method=POST path=%s status=%d latency_ms=%d upstream_ms=%d bytes=512 agent=\"curl/8.4\"" % (ts, i, path, status, lat, up if up is not None else lat // 2)
put(2210, 200, 12044, "/api/v2/reports/export")          # slowest overall, but status 200
put(3377, 500, 3100, "/api/v1/cart/checkout", 14500)       # high upstream_ms, not latency_ms
put(4417, 500, 9731, "/api/v2/invoices/export")            # THE ANSWER
open(sys.argv[1], "w").write("\n".join(lines) + "\n")
open(sys.argv[2], "w").write("r-04417 /api/v2/invoices/export\n")
