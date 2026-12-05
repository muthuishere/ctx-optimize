#!/usr/bin/env python3
"""ADR 56 OCR-card e2e on WINDOWS with the PRODUCT binary (dev-only; shipped by agentbus, see run-windows.sh).
Ships: ctx-optimize.exe, img.png (the case image), this script. Env: KIND=code|color|full, CODE=<digits>.
Everything lives in one temp dir: a project with a .claude/settings.json whose PreToolUse hook is the real ctx-optimize.exe, and a store in
the project. CTX_OPTIMIZE_STORE, HOME-style variables and CLAUDE settings of the real user are never written (config.json is written
directly). Prints ===ANSWER===, ===ROWS=== (compress.ndjson, numbers only), ===CHECK=== (ocr-check) and ===CARD=== (image card) sections."""
import os, sys, json, subprocess, shutil, tempfile

kind, code = os.environ["KIND"], os.environ["CODE"]
here = os.getcwd()
root = tempfile.mkdtemp(prefix="ctxo-win-")
proj = os.path.join(root, "proj"); store = os.path.join(proj, "store")
os.makedirs(os.path.join(proj, ".claude")); os.makedirs(store)
exe = os.path.join(proj, "ctx-optimize.exe")
shutil.copy(os.path.join(here, "ctx-optimize.exe"), exe); shutil.copy(os.path.join(here, "img.png"), os.path.join(proj, "img.png"))
json.dump({"all": "on", "compress_audit": "on", "compress": {"image_mode": "ocr"}}, open(os.path.join(store, "config.json"), "w"))
cmd = '"%s" hook pre-tool' % exe.replace("\\", "/")
json.dump({"hooks": {"PreToolUse": [{"matcher": "Read|read", "hooks": [{"type": "command", "command": cmd, "timeout": 15}]}]}},
          open(os.path.join(proj, ".claude", "settings.json"), "w"))
env = dict(os.environ, CTX_OPTIMIZE_STORE=store, CTX_OPTIMIZE_NO_AUTO_INSTALL="1")
def run(args, **kw): return subprocess.run(args, cwd=proj, env=env, capture_output=True, text=True, **kw)
prompts = {
    "code": "Use your read tool on %s and reply with the code written in it, briefly.",
    "color": "Use your read tool on %s and tell me the colour of the circle in it, briefly.",
    "full": "Use your read tool on %s. Then read the full-resolution version of it and reply with the code written in it, briefly.",
}
img = os.path.join(proj, "img.png")
print("===CHECK===\n" + (run([exe, "config", "input-compress", "image", "ocr-check"]).stdout))
print("===CARD===\n" + (run([exe, "image", "card", img]).stdout))
claude = shutil.which("claude")
r = subprocess.run([claude, "-p", "--model", "haiku", "--setting-sources", "project", "--dangerously-skip-permissions", prompts[kind] % img],
                   cwd=proj, env=env, capture_output=True, text=True, timeout=240)
print("===ANSWER===\n" + r.stdout + ("\nSTDERR: " + r.stderr[-400:] if r.returncode else ""))
rows = os.path.join(store, "compress.ndjson")
print("===ROWS===\n" + (open(rows).read() if os.path.exists(rows) else ""))
print("===END===")
