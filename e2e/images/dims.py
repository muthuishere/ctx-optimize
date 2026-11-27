#!/usr/bin/env python3
"""Final dimensions the HOST stored, from its own records. Prints JSON, never base64.
  dims.py claude <session-id>   Claude Code transcript: image blocks + attachment.base64 (PNG IHDR decoded)
  dims.py devin  <case-dir>     Devin sessions.db images[].width/height (latest session whose cwd is case-dir)"""
import sys, json, os, glob, base64, struct, sqlite3

def ihdr_b64(b):
    try:
        raw = base64.b64decode(b[:64] + "=" * (-len(b[:64]) % 4))[:24]
        if raw[:8] == b"\x89PNG\r\n\x1a\n": return "%dx%d" % struct.unpack(">II", raw[16:24])
    except Exception: pass
    return None

def claude(sid):
    out = []; seen = set()
    for f in glob.glob(os.path.expanduser("~/.claude*/projects/*/%s.jsonl" % sid)):
        for ln, l in enumerate(open(f)):
            j = json.loads(l)
            def walk(o, kind):
                if isinstance(o, dict):
                    if o.get("type") == "image" and isinstance(o.get("source"), dict) and o["source"].get("data"):
                        yield (kind, ihdr_b64(o["source"]["data"]), len(o["source"]["data"]))
                    if isinstance(o.get("base64"), str): yield ("attachment", ihdr_b64(o["base64"]), len(o["base64"]))
                    for k, v in o.items(): yield from walk(v, kind)
                elif isinstance(o, list):
                    for v in o: yield from walk(v, kind)
            kind = j.get("type", "?")
            if j.get("type") == "api-request-blob": continue  # duplicate of the above, skip
            for k, dm, n in walk(j.get("message") or j.get("attachment") or {}, kind):
                key = (k, dm, n)
                if key not in seen: seen.add(key); out.append({"where": k, "dims": dm, "b64len": n})
        break
    return out

def devin(cdir):
    db = sqlite3.connect(os.path.expanduser("~/.local/share/devin/cli/sessions.db"))
    r = db.execute("select id from sessions where working_directory=? order by created_at desc limit 1", (os.path.realpath(cdir),)).fetchone()
    if not r: return []
    out = []
    for nid, cm in db.execute("select node_id,chat_message from message_nodes where session_id=? order by node_id", (r[0],)):
        m = json.loads(cm)
        for i in m.get("images") or []:
            out.append({"where": m["role"], "node": nid, "dims": "%sx%s" % (i.get("width"), i.get("height")), "b64len": len(i.get("base64_data") or "")})
    return out

if __name__ == "__main__":
    print(json.dumps(claude(sys.argv[2]) if sys.argv[1] == "claude" else devin(sys.argv[2])))
