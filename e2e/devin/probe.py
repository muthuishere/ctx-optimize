#!/usr/bin/env python3
"""Logging-only hook for e2e/devin: one NDJSON row per Devin tool event, never file content.
Env: PROBE_LOG (output file), PROBE_MARK (a marker: do the tool_response text and the task contain it?)."""
import json, os, sys, time
try:
    p = json.load(sys.stdin)
except Exception:
    sys.exit(0)
ti = p.get("tool_input") or {}
tr = p.get("tool_response")
out = tr.get("output") if isinstance(tr, dict) else None
mark = os.environ.get("PROBE_MARK", "")
row = {
    "t": time.time(), "ev": p.get("hook_event_name"), "tool": p.get("tool_name"), "sid": p.get("session_id"),
    "path": os.path.basename(str(ti.get("file_path") or ti.get("path") or (str(ti.get("command") or "").split() or [""])[-1].strip("'\"") if p.get("tool_name") == "exec" else ti.get("file_path") or ti.get("path") or "")), "offset": ti.get("offset"), "limit": ti.get("limit"),
    "cmd": (ti.get("command") or "")[:400] if p.get("tool_name") == "exec" else None,
    "profile": ti.get("profile"), "bg": bool(ti.get("is_background")),
    "ok": (tr.get("success") if isinstance(tr, dict) else None), "has_mark": bool(mark and isinstance(out, str) and mark in out),
    "err": (str(tr.get("error"))[:120] if isinstance(tr, dict) and tr.get("error") else None),
}
with open(os.environ.get("PROBE_LOG", "/dev/null"), "a") as f:
    f.write(json.dumps(row) + "\n")
