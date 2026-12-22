#!/usr/bin/env python3
"""A scripted Gemini-wire model for the agy e2e. Usage: fake_model.py PORT_FILE REQUEST_LOG SCRIPT.json
SCRIPT: {"lead":[{"name":tool,"args":{}}], "threads":[{"match":text-in-system-instruction,"steps":[...]}]}.
The n-th step answers the request that already carries n tool results."""
import http.server
import json
import sys

LOG = open(sys.argv[2], "a")
SCRIPT = json.load(open(sys.argv[3]))


def texts(c):
    return " ".join(p.get("text", "") for p in (c or {}).get("parts", []))


class Handler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def send(self, body, ctype="application/json"):
        raw = body.encode()
        self.send_response(200)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def do_GET(self):
        self.send(json.dumps({"models": []}))

    def do_POST(self):
        raw = self.rfile.read(int(self.headers.get("Content-Length", 0) or 0))
        try:
            req = json.loads(raw)
        except ValueError:
            req = {}
        LOG.write(json.dumps({"path": self.path, "req": req}) + "\n")
        LOG.flush()
        parts = [{"text": "done"}]
        if req.get("tools"):
            done = sum(1 for c in req.get("contents", []) for p in c.get("parts", []) if "functionResponse" in p)
            steps = SCRIPT["lead"]
            system = texts(req.get("systemInstruction"))
            for t in SCRIPT.get("threads", []):
                if t["match"] in system:
                    steps = t["steps"]
            if done < len(steps):
                parts = [{"functionCall": {"id": "c%d" % done, "name": steps[done]["name"], "args": steps[done]["args"]}}]
        reply = {"candidates": [{"index": 0, "content": {"role": "model", "parts": parts}, "finishReason": "STOP"}],
                 "usageMetadata": {"promptTokenCount": 10, "candidatesTokenCount": 5, "totalTokenCount": 15},
                 "modelVersion": "mock", "responseId": "mock"}
        if "alt=sse" in self.path:
            self.send("data: " + json.dumps(reply) + "\n\n", "text/event-stream")
        else:
            self.send(json.dumps(reply))


server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
with open(sys.argv[1], "w") as f:
    f.write(str(server.server_address[1]))
server.serve_forever()
