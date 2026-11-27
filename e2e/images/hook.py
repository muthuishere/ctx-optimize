#!/usr/bin/env python3
"""Logging + technique hook for the image-interception spike (dev-only).
Env: IMG_CASE_DIR (events.ndjson + bk/), IMG_MODE, IMG_SUBST, IMG_HOST.
Records order, timestamps and the target file's sha256/mtime/dims at each event.
NEVER stores base64: every string over 120 chars is replaced by its length."""
import sys, json, os, hashlib, shutil, time, struct, re
raw = sys.stdin.read()
d = json.loads(raw or "{}")
CASE = os.environ["IMG_CASE_DIR"]; MODE = os.environ.get("IMG_MODE", "none"); SUBST = os.environ.get("IMG_SUBST", "")
ev = d.get("hook_event_name", "?")
os.makedirs(CASE + "/bk", exist_ok=True)
MAN = CASE + "/bk/manifest.json"

def man():
    return json.load(open(MAN)) if os.path.exists(MAN) else {}

def trunc(o):
    if isinstance(o, str): return o if len(o) <= 120 else "<str len %d>" % len(o)
    if isinstance(o, dict): return {k: trunc(v) for k, v in o.items()}
    if isinstance(o, list): return [trunc(v) for v in o]
    return o

def ihdr(p):
    try:
        b = open(p, "rb").read(24)
        if b[:8] == b"\x89PNG\r\n\x1a\n": return "%dx%d" % struct.unpack(">II", b[16:24])
    except Exception: pass
    return None

def state(p):
    if not p or not os.path.isfile(p): return None
    s = os.stat(p)
    return {"sha": hashlib.sha256(open(p, "rb").read()).hexdigest()[:16], "mtime": s.st_mtime, "size": s.st_size, "dims": ihdr(p)}

ti = d.get("tool_input") or {}
fp = ti.get("file_path") or ti.get("path") or ""
target = fp if fp.lower().endswith(".png") else ""
if ev == "UserPromptSubmit":
    m = re.search(r"@(\S+\.png)", d.get("prompt", ""))
    if m: target = m.group(1)
actions = []

def backup(p):
    s = os.stat(p); sha = hashlib.sha256(open(p, "rb").read()).hexdigest()
    o = "%s/bk/%s.orig" % (CASE, sha[:16]); shutil.copyfile(p, o)
    m = man(); m[p] = {"orig": o, "mtime": s.st_mtime, "atime": s.st_atime}
    json.dump(m, open(MAN, "w"))

def restore_all():
    m = man()
    for p, e in list(m.items()):
        shutil.copyfile(e["orig"], p); os.utime(p, (e["atime"], e["mtime"])); del m[p]; actions.append("restored")
    json.dump(m, open(MAN, "w"))

out = None
tool_ev = ev in ("PreToolUse", "PostToolUse", "PostToolUseFailure")
if ev == "PreToolUse" and target:
    if MODE == "pre_subst":
        out = {"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "allow", "updatedInput": dict(ti, file_path=SUBST, path=SUBST) if "path" in ti else dict(ti, file_path=SUBST)}}; actions.append("updatedInput")
    elif MODE == "pre_deny":
        out = {"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": "image blocked; OCR text: OCR-STUB-5550"}}; actions.append("deny")
    elif MODE.startswith("swap") and os.path.isfile(target):
        backup(target); shutil.copyfile(SUBST, target); actions.append("swapped")
        if MODE == "swap_kill":
            open(CASE + "/swapped.flag", "w").write("1")  # runner kills the agent now; record is written only after the sleep
            time.sleep(30)
if ev == "PostToolUse" and target and MODE == "post_text":
    out = {"hookSpecificOutput": {"hookEventName": "PostToolUse", "updatedToolOutput": "OCR text: POST-TEXT-7731", "additionalContext": "ctx: image replaced"}}; actions.append("updatedToolOutput")
if ev == "UserPromptSubmit" and MODE == "ups_swap" and target and os.path.isfile(target):
    backup(target); shutil.copyfile(SUBST, target); actions.append("swapped")
if MODE.startswith("swap") and ev in ("PostToolUse", "PostToolUseFailure", "Stop", "SessionStart"): restore_all()
if MODE == "ups_swap" and ev in ("PostToolUse", "Stop", "SessionStart"): restore_all()
rec = {"t": round(time.time(), 3), "ev": ev, "tool": d.get("tool_name"), "tool_input_keys": sorted(ti.keys()), "target": os.path.basename(target) if target else None,
       "file_at_event": state(target), "actions": actions, "payload": trunc({k: v for k, v in d.items() if k in ("source", "cwd", "prompt", "tool_name", "error")})}
with open(CASE + "/events.ndjson", "a") as f: f.write(json.dumps(rec) + "\n")
if out: print(json.dumps(out))
