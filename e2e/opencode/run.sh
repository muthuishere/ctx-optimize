#!/usr/bin/env bash
# OpenCode host e2e (ADR 2026-12-06-opencode-host; dev-only, not in task ci): a REAL opencode v2 session against the REAL
# installed plugin. Runs ONLY inside the klark session KLARK_SESSION (default ctx-optimize0test): if that session is not
# running this script stops, it never starts it and never falls back to another session.
# Config comes from the REAL installer (install --opencode --compress into a temp OPENCODE_CONFIG_DIR / HOME / XDG), pointing at
# the binary built from this worktree; OpenCode's own data (its SQLite session store) is a temp XDG_DATA_HOME, so assertions read
# opencode's own stored session plus compress.ndjson and artifacts on disk, never the model's prose.
# Needs: klark, opencode (v2), a free or cheap model, go, python3. Cost: one short session.
# Usage: MODEL=<provider/model> bash e2e/opencode/run.sh      (MODEL defaults to the first free model `opencode models` lists)
#        OPENCODE_AUTH=1 copies ~/.local/share/opencode/auth.json into the temp data dir for providers that need a login
#        (the value is never printed; the copy is deleted with the temp dir).
# It also asserts whether OpenCode's external-directory permission fires when the model reads a preview file under the store.
# Regression: afterwards re-run `bash e2e/compress/run.sh` (Claude + Devin) from the same session.
set -u
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-oc.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
KS=${KLARK_SESSION:-ctx-optimize0test}
trap 'ctxo_guard_finish $?' EXIT
BIN="$WORK/bin/ctx-optimize"; OUT="$REPO/e2e/results/opencode-$(date +%Y-%m-%d)-$$.md"
mkdir -p "$WORK/bin" "$(dirname "$OUT")"
pass=0; fail=0
log() { printf '%s\n' "$*" | tee -a "$OUT"; }
ok() { pass=$((pass+1)); log "- PASS $1"; }
no() { fail=$((fail+1)); log "- FAIL $1"; }
k() { klark --session "$KS" "$@"; }

# the klark session must already be up (coordinator rule): never start it, never use another
if ! k workspace list >"$WORK/ws.json" 2>&1 || grep -q server_not_running "$WORK/ws.json"; then
  log "BLOCKED: klark session $KS is not running (server_not_running). Not starting it, not testing elsewhere."; exit 3
fi
command -v opencode >/dev/null || { log "BLOCKED: opencode not on PATH"; exit 3; }
MODEL=${MODEL:-$(opencode models 2>/dev/null | grep -i free | head -1)}
[ -n "$MODEL" ] || { log "BLOCKED: no MODEL given and no free model listed by 'opencode models'"; exit 3; }

log "# opencode host e2e $(date -u +%FT%TZ)  commit $(cd "$REPO" && git rev-parse --short HEAD)  model $MODEL  opencode $(opencode --version 2>&1 | head -1)  work $WORK"
(cd "$REPO" && go build -o "$BIN" ./cmd/ctx-optimize) || { log "build failed"; exit 1; }

H="$WORK/home"; X="$WORK/xdg"; D="$WORK/data"; C="$WORK/occfg"; ST="$WORK/store"; mkdir -p "$H" "$X" "$D/opencode" "$C" "$ST"
ctxo_pin_claude_dir "$H/.claude"
[ "${OPENCODE_AUTH:-0}" = 1 ] && cp "$HOME/.local/share/opencode/auth.json" "$D/opencode/auth.json" 2>/dev/null
printf '{"$schema":"https://opencode.ai/config.json","model":"%s","permission":{"edit":"allow","bash":"allow","webfetch":"allow"}}\n' "$MODEL" > "$C/opencode.json"
ctxo_cell install
OPENCODE_CONFIG_DIR="$C" ctxo_run "$ST" "$H" "$X" "$BIN" config input-compress on >"$WORK/install.log" 2>&1
OPENCODE_CONFIG_DIR="$C" ctxo_run "$ST" "$H" "$X" "$BIN" config input-compress audit on >>"$WORK/install.log" 2>&1
[ -f "$C/plugins/ctx-optimize.js" ] && grep -q "ctx-optimize:managed:opencode-plugin" "$C/plugins/ctx-optimize.js" && ok "installer wrote the managed plugin into the temp OPENCODE_CONFIG_DIR" || no "plugin missing: $(head -3 "$WORK/install.log")"

# fixture repo: 20,000-line output source and a 1920x1080 PNG
FX="$WORK/fx"; mkdir -p "$FX"; (cd "$FX" && git init -q)
python3 - "$FX/big.png" <<'PY'
import struct, sys, zlib
w, h = 1920, 1080
rows = []
for y in range(h):
    r = bytearray([0])
    for x in range(w):
        r += bytes(((x * 7 + y) & 255, (x + y * 3) & 255, (x ^ y) & 255))
    rows.append(bytes(r))
def chunk(t, d): return struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d) & 0xffffffff)
open(sys.argv[1], "wb").write(b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0)) + chunk(b"IDAT", zlib.compress(b"".join(rows), 6)) + chunk(b"IEND", b""))
PY
ctxo_cell run
NP=$(k workspace create --cwd "$FX" --label "oc-e2e" --no-focus \
  --env "CTX_OPTIMIZE_STORE=$ST" --env "CTX_OPTIMIZE_BIN=$BIN" --env "PATH=$WORK/bin:$PATH" --env "HOME=$H" --env "XDG_CONFIG_HOME=$X" \
  --env "XDG_DATA_HOME=$D" --env "OPENCODE_CONFIG_DIR=$C" 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
[ -n "$NP" ] || { no "no pane"; log "pass=$pass fail=$fail"; exit 1; }
PROMPT="Do these in order, no commentary. 1) Run the shell command: seq 1 20000   2) Read the image file big.png with your read tool. 3) Run the shell command: false   Then reply only DONE."
k pane run "$NP" "opencode run --model $MODEL \"$PROMPT\"; echo OC-E2E-EXIT=\$?" >/dev/null 2>&1
for i in $(seq 1 60); do sleep 5; k agent read "$NP" --lines 60 2>/dev/null | grep -q "OC-E2E-EXIT=" && break; done
k agent read "$NP" --lines 120 > "$WORK/screen.txt" 2>/dev/null
k workspace close "${NP%%:*}" >/dev/null 2>&1

S="$ST/compress.ndjson"
cnt() { python3 - "$S" "$@" <<'PY'
import json, os, sys
p, kind, key, val = sys.argv[1:5]
n = 0
for l in (open(p) if os.path.exists(p) else []):
    e = json.loads(l)
    if e.get("host") == "opencode" and e.get("kind") == kind and e.get(key) == val: n += 1
print(n)
PY
}
[ "$(cnt decision outcome compressed)" -ge 1 ] && ok "opencode: a shell result was compressed live ($(cnt decision outcome compressed) rows, host=opencode)" || no "no compressed decision row with host=opencode"
[ "$(cnt decision tool shell)" -ge 2 ] && ok "opencode: both shell calls (seq, false) reached the hook" || no "shell decisions=$(cnt decision tool shell)"
[ "$(cnt image reason shrunk)" -ge 1 ] || [ "$(cnt image reason card)" -ge 1 ] && ok "opencode: the image read was shrunk or carded (image row)" || no "no image row (reason shrunk|card)"
a=$(ls "$ST"/artifacts/*.txt 2>/dev/null | head -1)
[ -n "$a" ] && [ "$(wc -l < "$a")" -ge 20000 ] && ok "artifact holds all 20,000 lines" || no "artifact missing or short"
# opencode's OWN stored session: the compressed result (artifact name appears only in our preview) reached its database
DB=$(ls "$D"/opencode/*.db 2>/dev/null | head -1)
python3 - "$DB" "$a" "$FX/big.png" > "$WORK/db.txt" 2>&1 <<'PY'
import base64, os, sqlite3, sys
db, art, png = sys.argv[1:4]
if not db: print("NODB"); sys.exit(0)
con = sqlite3.connect("file:%s?mode=ro" % db, uri=True)
blob = "\n".join(str(r) for t, in con.execute("select name from sqlite_master where type='table'") for r in con.execute('select * from "%s"' % t))
name = os.path.basename(art) if art else ""
print("ARTIFACT_IN_SESSION=%d" % (1 if name and name in blob else 0))
b64 = base64.b64encode(open(png, "rb").read()).decode()
print("ORIGINAL_IMAGE_IN_SESSION=%d" % (1 if b64[:4000] in blob else 0))
PY
grep -q "ARTIFACT_IN_SESSION=1" "$WORK/db.txt" && ok "opencode's own session store holds the compressed preview (artifact name present)" || no "artifact name not found in opencode's session store ($(head -2 "$WORK/db.txt" | tr '\n' ' '))"
grep -q "ORIGINAL_IMAGE_IN_SESSION=0" "$WORK/db.txt" && ok "the original full-size image is not what the session stored" || no "original image still stored ($(grep IMAGE "$WORK/db.txt"))"
python3 - "$S" >> "$OUT" <<'PY'
import json, os, sys
rows = {}
if os.path.exists(sys.argv[1]):
    for l in open(sys.argv[1]):
        e = json.loads(l)
        if e.get("host") != "opencode": continue
        r = rows.setdefault((e["kind"], e.get("tool", ""), e.get("outcome", ""), e.get("reason", "")), [0, 0, 0]); r[0] += 1; r[1] += e.get("bytes_in", 0); r[2] += e.get("bytes_out", 0)
print("\n| kind | tool | outcome | reason | rows | bytes in | bytes out |\n|---|---|---|---|---|---|---|")
for (kd, t, o, why), (n, bi, bo) in sorted(rows.items()): print("| %s | %s | %s | %s | %d | %d | %d |" % (kd, t, o, why, n, bi, bo))
PY
# 2) Does reading the saved text artifact (outside the project, under the store) trigger OpenCode's external-directory permission?
#    Two routes the preview offers: `ctx-optimize read-lines` through the shell, and the read tool on the artifact path.
if [ -n "$a" ]; then
  ctxo_cell artifact-read
  NP2=$(k workspace create --cwd "$FX" --label "oc-e2e-art" --no-focus \
    --env "CTX_OPTIMIZE_STORE=$ST" --env "CTX_OPTIMIZE_BIN=$BIN" --env "PATH=$WORK/bin:$PATH" --env "HOME=$H" --env "XDG_CONFIG_HOME=$X" \
    --env "XDG_DATA_HOME=$D" --env "OPENCODE_CONFIG_DIR=$C" 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
  if [ -n "$NP2" ]; then
    P2="Do these in order, no commentary. 1) Run the shell command: ctx-optimize read-lines $a --from 10000 --to 10001   2) Use your read tool on the file $a with offset 15000 and limit 2.   Then reply only DONE."
    k pane run "$NP2" "opencode run --model $MODEL \"$P2\"; echo OC-E2E-EXIT=\$?" >/dev/null 2>&1
    for i in $(seq 1 60); do sleep 5; k agent read "$NP2" --lines 60 2>/dev/null | grep -q "OC-E2E-EXIT=" && break; done
    k agent read "$NP2" --lines 120 > "$WORK/screen2.txt" 2>/dev/null
    k workspace close "${NP2%%:*}" >/dev/null 2>&1
    python3 - "$DB" "$a" > "$WORK/db2.txt" 2>&1 <<'PY'
import sqlite3, sys
db, art = sys.argv[1:3]
con = sqlite3.connect("file:%s?mode=ro" % db, uri=True)
blob = "\n".join(str(r) for t, in con.execute("select name from sqlite_master where type='table'") for r in con.execute('select * from "%s"' % t))
low = blob.lower()
# read-lines through the shell: the row at line 10000 must be in the session's tool output
print("SHELL_ROW_SEEN=%d" % (1 if "\n10000" in blob or "10000 |" in blob or "10000:" in blob else 0))
# the read tool on the artifact: a row from line 15000 in the output, and whether a permission prompt/rejection is recorded for that path
print("READ_ROW_SEEN=%d" % (1 if "15000" in blob else 0))
print("EXTERNAL_DIR_PERMISSION=%d" % (1 if ("external_directory" in low or "external directory" in low) else 0))
PY
    grep -q "SHELL_ROW_SEEN=1" "$WORK/db2.txt" && ok "read-lines through the shell reached the stored session (no read permission involved)" || no "read-lines via shell: row not found ($(tr '\n' ' ' < "$WORK/db2.txt" | head -c 200))"
    if grep -q "EXTERNAL_DIR_PERMISSION=1" "$WORK/db2.txt"; then
      no "reading the artifact path TRIGGERS OpenCode's external-directory permission: the preview hint must prefer 'ctx-optimize read-lines' (shell) over the read tool, see docs/hooks.md"
    elif grep -q "READ_ROW_SEEN=1" "$WORK/db2.txt"; then ok "reading the artifact with the read tool did NOT trigger the external-directory permission"
    else no "read tool on the artifact: neither the row nor a permission record was found; inspect $WORK/screen2.txt"; fi
  else no "no pane for the artifact-read step"; fi
else no "no artifact to read back"; fi
log ""; log "pass=$pass fail=$fail  (results: $OUT)"
[ "$fail" = 0 ]
