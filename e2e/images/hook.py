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
target = fp if fp.lower().endswith((".png", ".md")) and (fp.lower().endswith(".png") or "/card/" in fp) else ""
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
CARDDIR = CASE + "/card"
if ev == "PreToolUse" and MODE.startswith("pre_card") and target and not os.path.abspath(target).startswith(CARDDIR):
    # spike for ADR 56 card + variant menu: OCR first, the model picks the pixels. Dev-only, uses aos + magick.
    import subprocess, math
    os.makedirs(CARDDIR, exist_ok=True)
    w, h = [int(x) for x in ihdr(target).split("x")]
    env = dict(os.environ, AOS_NO_SKILL_AUTOINSTALL="1")
    raw_ocr = subprocess.run(["aos", "ocr", target, "--json"], capture_output=True, text=True, env=env).stdout
    lines = json.loads(raw_ocr[raw_ocr.find("["):] or "[]")
    tok = lambda a, b: math.ceil(a / 28) * math.ceil(b / 28)
    minh = min([l["h"] for l in lines] or [h])
    rec = max(25, min(100, math.ceil(100 * 14 / minh)))
    menu = []
    for pct, gray in sorted({(25, True), (50, False), (100, False), (rec, False)}, key=lambda v: (v[0], not v[1])):
        vw, vh = max(28, round(w * pct / 100 / 28) * 28), max(28, round(h * pct / 100 / 28) * 28)
        p = target if pct == 100 else "%s/v%d%s.png" % (CARDDIR, pct, "-gray" if gray else "")
        if pct != 100:
            subprocess.run(["magick", target, "-resize", "%dx%d!" % (vw, vh)] + (["-colorspace", "Gray"] if gray else []) + [p], check=True)
        else: vw, vh = w, h
        menu.append("- %3d%%%s  %dx%d%s  ~%d tokens  %s" % (pct, " (recommended)" if pct == rec else "", vw, vh, " gray" if gray else "", tok(vw, vh), p))
    card = "image: %s  %dx%d  %d bytes  (OCR: aos, %d lines)\n--- this is the COMPLETE text in the image, read by OCR; answer text questions from it ---\n%s\n--- the pixels: Read ONE of these only if the text above is not enough (colours, layout, shapes) ---\n%s\n" % (
        target, w, h, os.path.getsize(target), len(lines), "\n".join(l["text"] for l in lines) or "(no text found)", "\n".join(menu))
    cp = CARDDIR + "/card.md"; open(cp, "w").write(card)
    ni = dict(ti, file_path=cp)
    if "path" in ti: ni["path"] = cp
    out = {"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "allow", "updatedInput": ni}}; actions.append("card")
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
