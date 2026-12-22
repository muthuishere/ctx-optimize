#!/usr/bin/env python3
"""Reads the fake model's request log. Usage: check.py LOG <what> [arg]
  results           lead tool results, one JSON per line: name, bytes, head
  image             pixel size of the last image the model received
  models            "<agent> <model> <tools> <ran>" per system instruction seen"""
import base64
import json
import struct
import sys

ROLES = {"You are a fast read-only scout": "ctx-scout", "focused implementation worker": "ctx-builder",
         "You are a research specialist": "ctx-researcher", "independent adversarial verifier": "ctx-verifier"}


def reqs():
    for line in open(sys.argv[1]):
        d = json.loads(line)
        if d["req"].get("tools"):
            yield d["path"].split("models/")[1].split(":")[0], d["req"]


def role(req):
    s = json.dumps(req.get("systemInstruction", {}))
    return next((v for k, v in ROLES.items() if k in s), "lead")


def dims(b):
    if b[:8] == b"\x89PNG\r\n\x1a\n":
        return struct.unpack(">II", b[16:24])
    i = 2
    while b[:2] == b"\xff\xd8" and i < len(b) - 9:
        marker, length = b[i + 1], struct.unpack(">H", b[i + 2:i + 4])[0]
        if marker in (0xC0, 0xC1, 0xC2):
            h, w = struct.unpack(">HH", b[i + 5:i + 9])
            return w, h
        i += 2 + length
    return 0, 0


what = sys.argv[2]
if what == "results":
    last = None
    for _, q in reqs():
        if role(q) == "lead":
            last = q
    for c in (last or {}).get("contents", []):
        for p in c.get("parts", []):
            r = p.get("functionResponse")
            if r:
                v = r.get("response", {})
                text = v.get("output") or v.get("error") or ""
                print(json.dumps({"name": r["name"], "bytes": len(text.encode()), "head": text[:600]}))
elif what == "image":
    found = None
    for _, q in reqs():
        for c in q.get("contents", []):
            for p in c.get("parts", []):
                for part in p.get("functionResponse", {}).get("parts", []) + [p]:
                    if "inlineData" in part:
                        found = dims(base64.b64decode(part["inlineData"]["data"]))
    print("%dx%d" % found if found else "none")
elif what == "models":
    seen = {}
    for model, q in reqs():
        tools = sorted(f["name"] for t in q["tools"] for f in t.get("functionDeclarations", []))
        ran = any("functionResponse" in p and "output" in p["functionResponse"].get("response", {})
                  for c in q.get("contents", []) for p in c.get("parts", []))
        e = seen.setdefault(role(q), [model, tools, False])
        e[2] = e[2] or ran
    for name, (model, tools, ran) in sorted(seen.items()):
        print(name, model, ",".join(tools), "ran" if ran else "no-tool-result")
