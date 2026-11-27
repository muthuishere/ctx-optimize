#!/usr/bin/env python3
"""Minimal stdio MCP server for the compress-all-tools e2e (dev-only, stdlib).
Tools: mid_text (about 40 KB, inline on Claude), huge_text (about 450 KB: over Claude's
25k-token limit, so Claude hands the hook a pointer string), big_json (one-line JSON, about 120 KB)."""
import sys, json

def mid():
    return "\n".join("MID-ROW-%d sample row of text from the mid_text tool padding padding" % i for i in range(1, 701))

def huge():
    return "\n".join("HUGE-ROW-%d sample row of text from the huge_text tool padding padding padding padding" % i for i in range(1, 6001))

def bigjson():
    return json.dumps({"total": 1500, "items": [{"id": i, "name": "JSON-ITEM-%d" % i, "tags": ["a", "b"]} for i in range(1500)]}, separators=(",", ":"))

TOOLS = {"mid_text": mid, "huge_text": huge, "big_json": bigjson}

def send(o):
    sys.stdout.write(json.dumps(o) + "\n"); sys.stdout.flush()

for line in sys.stdin:
    try:
        m = json.loads(line)
    except Exception:
        continue
    mid_, method = m.get("id"), m.get("method")
    if method == "initialize":
        send({"jsonrpc": "2.0", "id": mid_, "result": {"protocolVersion": (m.get("params") or {}).get("protocolVersion", "2024-11-05"),
              "capabilities": {"tools": {}}, "serverInfo": {"name": "e2ebig", "version": "1"}}})
    elif method == "tools/list":
        send({"jsonrpc": "2.0", "id": mid_, "result": {"tools": [
            {"name": n, "description": "returns a large text for testing", "inputSchema": {"type": "object", "properties": {}}} for n in TOOLS]}})
    elif method == "tools/call":
        name = (m.get("params") or {}).get("name")
        send({"jsonrpc": "2.0", "id": mid_, "result": {"content": [{"type": "text", "text": TOOLS[name]()}]}} if name in TOOLS
             else {"jsonrpc": "2.0", "id": mid_, "error": {"code": -32602, "message": "unknown tool"}})
    elif mid_ is not None:
        send({"jsonrpc": "2.0", "id": mid_, "result": {}})
