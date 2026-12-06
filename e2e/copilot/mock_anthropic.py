#!/usr/bin/env python3
"""Scripted fake Anthropic Messages API for agent-host E2E (stdlib only).
Turn logic: request with tools and no tool_result yet -> scripted tool_use; request whose last user msg has a tool_result -> final text.
Requests without tools (title/summary side calls) -> short text. Logs method, path, model, stream flag, and the tool_result
content the model would see. NEVER logs header values (a real token could be sent here)."""
import json, sys, os, time, base64, struct, re
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
LOG = sys.argv[2] if len(sys.argv) > 2 else "requests.ndjson"
SCRIPT = json.loads(os.environ.get("MOCK_SCRIPT", '{"tool":"Bash","input":{"command":"seq 1 20000","description":"print numbers"}}'))
n = 0
DELAY = int(os.environ.get("MOCK_DELAY_MS", "0"))
def dims(b64):
    """width,height of a base64 PNG or JPEG (0,0 when unknown); the image bytes themselves are never logged."""
    try:
        raw = base64.b64decode(b64)
        if raw[:8] == b"\x89PNG\r\n\x1a\n":
            return struct.unpack(">II", raw[16:24])
        if raw[:2] == b"\xff\xd8":
            i = 2
            while i + 9 < len(raw):
                if raw[i] != 0xFF:
                    i += 1; continue
                m = raw[i + 1]
                if m in (0xC0, 0xC1, 0xC2):
                    return struct.unpack(">HH", raw[i + 5:i + 9])[::-1]
                i += 2 + struct.unpack(">H", raw[i + 2:i + 4])[0]
    except Exception:
        pass
    return (0, 0)
def log(rec):
    with open(LOG, "a") as f: f.write(json.dumps(rec) + "\n")
class H(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def log_message(self, *a): pass
    def _json(self, code, obj):
        b = json.dumps(obj).encode(); self.send_response(code)
        self.send_header("content-type", "application/json"); self.send_header("content-length", str(len(b))); self.end_headers(); self.wfile.write(b)
    def do_GET(self):
        log({"method": "GET", "path": self.path, "header_names": sorted(k.lower() for k in self.headers.keys())})
        self._json(200, {"data": [], "has_more": False})
    def do_POST(self):
        global n; n += 1
        body = json.loads(self.rfile.read(int(self.headers.get("content-length", 0))) or b"{}")
        msgs = body.get("messages", []); last = msgs[-1] if msgs else {}
        content = last.get("content") if isinstance(last.get("content"), list) else []
        tres = [c for c in content if isinstance(c, dict) and c.get("type") == "tool_result"]
        rec = {"n": n, "method": "POST", "path": self.path, "model": body.get("model"), "stream": body.get("stream"),
               "has_tools": bool(body.get("tools")), "n_tools": len(body.get("tools") or []), "n_messages": len(msgs),
               "header_names": sorted(k.lower() for k in self.headers.keys()),
               "cred_is_dummy": any((self.headers.get(h) or "").endswith("fake-key-not-real") for h in ("x-api-key", "authorization"))}
        if "count_tokens" in self.path:
            log(rec); return self._json(200, {"input_tokens": 1234})
        n_res = sum(1 for m in msgs if isinstance(m.get("content"), list) for c in m["content"] if isinstance(c, dict) and c.get("type") == "tool_result")
        then = SCRIPT.get("then")
        if tres and then and n_res == 1:
            # second step of a two-step script: the model "recovers" from the preview, e.g. runs the read-lines command it names
            c = tres[0].get("content"); txt = c if isinstance(c, str) else "".join(x.get("text", "") for x in (c or []) if isinstance(x, dict))
            m_orig = re.search(r"Original: (\S+)", txt)
            m_cmd = re.search(r"^Read specific lines: (.+)$", txt, re.M)
            cmd = then["input"].get("command", "").replace("{ORIGINAL}", m_orig.group(1) if m_orig else "NO-ORIGINAL-IN-PREVIEW")
            cmd = cmd.replace("{READCMD}", re.sub(r"--from \d+ --to \d+", "--from 1500 --to 1501", m_cmd.group(1)) if m_cmd else "echo NO-READ-COMMAND-IN-PREVIEW")
            rec["first_result_bytes"] = len(txt); rec["then_command"] = cmd
            names = [t.get("name") for t in body.get("tools") or []]
            tool = then["tool"] if then["tool"] in names else next((x for x in names if x and x.lower() in ("bash", "shell", "powershell")), then["tool"])
            blocks = [{"type": "tool_use", "id": "toolu_mock_then_%d" % n, "name": tool, "input": dict(then["input"], command=cmd)}]; stop = "tool_use"
        elif tres:
            c = tres[0].get("content"); txt = c if isinstance(c, str) else "".join(x.get("text", "") for x in (c or []) if isinstance(x, dict))
            rec["tool_result_is_error"] = bool(tres[0].get("is_error"))
            rec["tool_result_blocks"] = [] if isinstance(c, str) else [{"type": x.get("type"), "b64_bytes": len((x.get("source") or {}).get("data", "")), "media_type": (x.get("source") or {}).get("media_type"), "dims": list(dims((x.get("source") or {}).get("data", ""))) if x.get("type") == "image" else None} for x in (c or []) if isinstance(x, dict)]
            rec["tool_result_bytes"] = len(txt); rec["tool_result_head"] = txt[:400]; rec["tool_result_tail"] = txt[-300:]
            blocks = [{"type": "text", "text": "MOCK-DONE: saw %d bytes of tool output" % len(txt)}]; stop = "end_turn"
        elif body.get("tools"):
            names = [t.get("name") for t in body["tools"]]; rec["tool_names_sample"] = names[:60]
            tool = SCRIPT["tool"]
            if tool not in names:
                cand = [x for x in names if x and x.lower() in ("bash", "shell", "run_shell_command", "powershell")] or [x for x in names if x and ("bash" in x.lower() or "shell" in x.lower())]
                if cand: tool = cand[0]
            rec["chosen_tool"] = tool
            rec["chosen_schema"] = next((t.get("input_schema") for t in body["tools"] if t.get("name") == tool), None)
            blocks = [{"type": "tool_use", "id": "toolu_mock_%d" % n, "name": tool, "input": SCRIPT["input"]}]; stop = "tool_use"
        else:
            blocks = [{"type": "text", "text": "mock side reply"}]; stop = "end_turn"
        rec["reply"] = stop; log(rec)
        usage = {"input_tokens": 100 + n, "output_tokens": 7, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 0}
        mid = "msg_mock_%d" % n
        if not body.get("stream"):
            return self._json(200, {"id": mid, "type": "message", "role": "assistant", "model": body.get("model"), "content": blocks,
                                    "stop_reason": stop, "stop_sequence": None, "usage": usage})
        self.send_response(200); self.send_header("content-type", "text/event-stream"); self.send_header("cache-control", "no-cache")
        self.send_header("connection", "close"); self.end_headers()
        def ev(t, d):
            self.wfile.write(("event: %s\ndata: %s\n\n" % (t, json.dumps(d))).encode()); self.wfile.flush()
            if DELAY: time.sleep(DELAY / 1000.0)
        ev("message_start", {"type": "message_start", "message": {"id": mid, "type": "message", "role": "assistant", "model": body.get("model"),
            "content": [], "stop_reason": None, "stop_sequence": None, "usage": dict(usage, output_tokens=1)}})
        for i, b in enumerate(blocks):
            if b["type"] == "text":
                ev("content_block_start", {"type": "content_block_start", "index": i, "content_block": {"type": "text", "text": ""}})
                ev("content_block_delta", {"type": "content_block_delta", "index": i, "delta": {"type": "text_delta", "text": b["text"]}})
            else:
                ev("content_block_start", {"type": "content_block_start", "index": i, "content_block": {"type": "tool_use", "id": b["id"], "name": b["name"], "input": {}}})
                ev("content_block_delta", {"type": "content_block_delta", "index": i, "delta": {"type": "input_json_delta", "partial_json": json.dumps(b["input"])}})
            ev("content_block_stop", {"type": "content_block_stop", "index": i})
        ev("message_delta", {"type": "message_delta", "delta": {"stop_reason": stop, "stop_sequence": None}, "usage": {"output_tokens": 7}})
        ev("message_stop", {"type": "message_stop"})
        self.close_connection = True
ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1])), H).serve_forever()