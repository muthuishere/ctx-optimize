#!/usr/bin/env bash
# AGY (Google Antigravity CLI) real-host e2e, EXPERIMENTAL (ADR 2026-12-07-agy-host). Run it INSIDE a pane of the klark
# session ctx-optimize0test (export KLARK_SESSION=ctx-optimize0test). The REAL agy runs against a scripted FAKE
# Gemini-wire model (e2e/agy/fake_model.py, AGY_LLM_GATEWAY_URL, dummy key): no login, nothing billed, and therefore
# nothing here measures token cost or answer quality. HOME, XDG, the store and the workspace are under a temp dir; the
# owner's ~/.gemini config files, ctxoptimize config and Claude/Devin settings are hashed before and after.
# Usage: KLARK_SESSION=ctx-optimize0test bash e2e/agy/run.sh
set -u
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
REPO=$(cd "$(dirname "$0")/../.." && pwd)
[ "${KLARK_SESSION:-}" = ctx-optimize0test ] || { echo "BLOCKED: run inside klark session ctx-optimize0test with KLARK_SESSION exported"; exit 3; }
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-agy.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
gemhash() { find "$CTXO_REAL_HOME/.gemini/config" "$CTXO_REAL_HOME/.gemini/antigravity-cli/settings.json" "$CTXO_REAL_HOME/.gemini/settings.json" -type f -exec shasum {} + 2>/dev/null | sort -k2; }
gemhash >"$WORK/gem.before"
FAKE=""
finish() { rc=$?; [ -n "$FAKE" ] && kill "$FAKE" 2>/dev/null; ctxo_guard_finish $rc; }
trap finish EXIT
AGYV=$(agy --version 2>&1 | head -1)
OUT="$REPO/e2e/results/agy-$(date +%Y-%m-%d)-$$.md"; mkdir -p "$(dirname "$OUT")" "$WORK/bin"
pass=0; fail=0
log() { printf '%s\n' "$*" | tee -a "$OUT"; }
ok() { pass=$((pass+1)); log "- PASS $1"; }
no() { fail=$((fail+1)); log "- FAIL $1"; }
is() { if [ "$2" = "$3" ]; then ok "$1 ($2)"; else no "$1: want $3, got $2"; fi; }
BIN="$WORK/bin/ctx-optimize"
(cd "$REPO" && go build -o "$BIN" ./cmd/ctx-optimize) || { log "build failed"; exit 1; }
log "# agy $AGYV real-host e2e, fake model, $(date -u +%FT%TZ), commit $(cd "$REPO" && git rev-parse --short HEAD)"
log ""

H="$WORK/home"; ST="$WORK/store"; P="$H/work"; mkdir -p "$H/.config" "$ST" "$P"
ctxo_pin_claude_dir "$H/.claude"
inst() { ctxo_run "$ST" "$H" "$H/.config" env PATH="$WORK/bin:$PATH" HOME="$H" XDG_CONFIG_HOME="$H/.config" CTX_OPTIMIZE_STORE="$ST" CTX_OPTIMIZE_NO_AUTO_INSTALL=1 "$BIN" "$@"; }

# agyrun NAME SCRIPT: one headless agy turn against the fake model, in the pinned HOME
agyrun() {
  rm -f "$WORK/port"; python3 -I "$REPO/e2e/agy/fake_model.py" "$WORK/port" "$WORK/$1.reqs" "$2" >"$WORK/$1.srv" 2>&1 & FAKE=$!
  for _ in $(seq 50); do [ -s "$WORK/port" ] && break; sleep 0.1; done
  (cd "$P" && env -i PATH="$WORK/bin:$PATH" TERM=xterm TMPDIR="${TMPDIR:-/tmp}" HOME="$H" XDG_CONFIG_HOME="$H/.config" \
    CTX_OPTIMIZE_STORE="$ST" CTX_OPTIMIZE_NO_AUTO_INSTALL=1 AGY_LLM_GATEWAY_URL="http://127.0.0.1:$(cat "$WORK/port")" \
    AGY_LLM_GATEWAY_API_KEY=dummy-key AGY_CLI_DISABLE_AUTO_UPDATE=true \
    agy -p "run the scripted steps" --output-format stream-json --print-timeout 120s --new-project --add-dir "$P" ${3:-} >"$WORK/$1.out" 2>&1)
  kill "$FAKE" 2>/dev/null; FAKE=""
}
chk() { python3 -I "$REPO/e2e/agy/check.py" "$WORK/$1.reqs" "$2"; }
field() { python3 -I -c 'import json,sys; r=[json.loads(l) for l in sys.stdin]; i=int(sys.argv[1]); print(r[i][sys.argv[2]] if i < len(r) else "missing")' "$1" "$2"; }
mkpng() { python3 -I -c 'import struct,sys,zlib
w,h=2400,1600
raw=b"".join(b"\0"+bytes((x*7+y*3)%256 for x in range(w)) for y in range(h))
c=lambda t,d: struct.pack(">I",len(d))+t+d+struct.pack(">I",zlib.crc32(t+d))
open(sys.argv[1],"wb").write(b"\x89PNG\r\n\x1a\n"+c(b"IHDR",struct.pack(">IIBBBBB",w,h,8,0,0,0,0))+c(b"IDAT",zlib.compress(raw))+c(b"IEND",b""))' "$1"; }
step_cmd() { printf '{"name":"run_command","args":{"CommandLine":"%s","toolSummary":"run","WaitMsBeforeAsync":8000}}' "$1"; }
step_read() { printf '{"name":"read_file","args":{"Path":"%s"}}' "$1"; }

# a user's own hooks, in their own formatting: must come back byte for byte
HJ="$H/.gemini/config/hooks.json"; mkdir -p "$H/.gemini/config" "$H/.gemini/antigravity-cli"
printf '{\n\t"klark": {"PreInvocation": [ {"command":"true","timeout":10,"type":"command"} ]}\n}\n' >"$HJ"; cp "$HJ" "$WORK/hooks.orig"

log "## install"
inst config input-compress on >"$WORK/i.log" 2>&1; inst config input-compress audit on >>"$WORK/i.log" 2>&1
inst install --agy --compress >>"$WORK/i.log" 2>&1
grep -q "post-tool --host agy" "$HJ" && ok "PostToolUse entry installed" || no "no PostToolUse entry: $(head -c 300 "$WORK/i.log")"
grep -q "pre-tool" "$HJ" && no "PreToolUse entry present while agy-image is off" || ok "no PreToolUse entry while agy-image is off (default)"
cp "$HJ" "$WORK/h1"; inst install --agy --compress >/dev/null 2>&1
cmp -s "$HJ" "$WORK/h1" && ok "a second install is byte-identical" || no "second install changed hooks.json"

log ""; log "## text compression (agy cuts long output itself; savings are against its cut text)"
seq 1 3000 >"$P/big.txt"; mkpng "$P/big.png"
printf '{"lead":[%s,%s,%s,%s]}' "$(step_cmd 'seq 1 20000')" "$(step_cmd 'seq 1 3000; exit 3')" "$(step_read "$P/big.txt")" "$(step_read "$P/big.png")" >"$WORK/s1.json"
agyrun text "$WORK/s1.json"
chk text results >"$WORK/r1"
for i in 0 1; do
  case "$(field $i head <"$WORK/r1")" in *"Original: "*) ok "command $i: the model received a preview of $(field $i bytes <"$WORK/r1") bytes";; *) no "command $i not compressed: $(field $i head <"$WORK/r1" | head -c 200)";; esac
done
field 1 head <"$WORK/r1" | grep -q "exit status: 3" && ok "the failing command keeps its exit status" || no "exit status 3 lost"
log "  read_file result: $(field 2 bytes <"$WORK/r1") bytes, $(field 2 head <"$WORK/r1" | head -c 40 | tr '\n' ' ')"
is "image untouched while agy-image is off (agy's own downscale)" "$(chk text image)" 2000x1333
python3 -I - "$ST/compress.ndjson" >"$WORK/rows" <<'PY'
import json, sys
for l in open(sys.argv[1]):
    e = json.loads(l)
    if e.get("host") == "agy" and e.get("kind") != "image":
        print("  row tool=%s reason=%s shown=%d out=%d spilled=%s" % (e.get("tool"), e.get("reason") or e.get("outcome"), e.get("bytes_shown", 0), e.get("bytes_out", 0), e.get("spilled", False)))
PY
cat "$WORK/rows" | tee -a "$OUT"
grep -q "shown=102[0-9][0-9] " "$WORK/rows" && ok "bytes_shown is agy's cut text (about 10240), not the spill file" || no "no row measured against the cut text"

art=$(field 0 head <"$WORK/r1" | head -1 | sed 's/^Original: //')
printf '{"lead":[%s,%s]}' "$(step_cmd "ctx-optimize read-lines $art --from 100 --to 160")" "$(step_read "$art")" >"$WORK/s-rec.json"
agyrun rec "$WORK/s-rec.json"; chk rec results >"$WORK/rrec"
for i in 0 1; do
  what="read-lines"; [ $i = 1 ] && what="read_file of the saved output"
  h=$(field $i head <"$WORK/rrec")
  if printf '%s' "$h" | grep -q "Original: " || ! printf '%s' "$h" | grep -q "120"; then no "recovery by $what: $(printf '%s' "$h" | head -c 200)"; else ok "recovery by $what returns the content, not another preview ($(field $i bytes <"$WORK/rrec") bytes)"; fi
done
[ "$(grep -c '"reason":"artifact-read"' "$ST/compress.ndjson")" -ge 2 ] && ok "both recovery calls are recorded as artifact-read" || no "artifact-read rows: $(grep -c artifact-read "$ST/compress.ndjson")"

log ""; log "## image shrink (off by default; explicit switch)"
inst config input-compress agy-image on >>"$WORK/i.log" 2>&1
grep -q "pre-tool --host agy" "$HJ" && ok "the switch added the PreToolUse entry" || no "no PreToolUse entry after agy-image on"
printf '{"lead":[%s]}' "$(step_read "$P/big.png")" >"$WORK/s2.json"
agyrun img "$WORK/s2.json"; is "shrunk copy delivered" "$(chk img image)" 1024x683
agyrun imgflag "$WORK/s2.json" --disable-slash-commands; is "an agy flag outside the allow-list turns the lane off" "$(chk imgflag image)" 2000x1333
grep -q '"reason":"session-settings"' "$ST/compress.ndjson" && ok "the row says session-settings" || no "no session-settings row"
settings() { printf '%s' "$1" >"$H/.gemini/antigravity-cli/settings.json"; }
settings "{\"permissions\":{\"deny\":[\"read_file($P/other.txt)\"]}}"
agyrun imgother "$WORK/s2.json"; is "a deny rule on ANOTHER file turns the lane off" "$(chk imgother image)" 2000x1333
settings "{\"permissions\":{\"deny\":[\"read_file($P/big.png)\"]}}"
agyrun imgdeny "$WORK/s2.json"
is "a denied image is not delivered at all" "$(chk imgdeny image)" none
chk imgdeny results | grep -q "Permission denied" && ok "agy applied the user's deny rule" || no "no permission error"
settings '{ // not json'
agyrun imgbad "$WORK/s2.json"; log "  unparseable settings.json: image $(chk imgbad image) (agy may ignore the file; our lane must not shrink)"
case "$(chk imgbad image)" in 1024x*) no "shrunk with an unparseable config";; *) ok "not shrunk with an unparseable config";; esac
rm -f "$H/.gemini/antigravity-cli/settings.json"
mkdir -p "$WORK/outside"; mkpng "$WORK/outside/o.png"; ln -s "$WORK/outside/o.png" "$P/link.png"
printf '{"lead":[%s]}' "$(step_read "$P/link.png")" >"$WORK/s3.json"
agyrun imglink "$WORK/s3.json"; is "a symlink leaving the workspace is not shrunk" "$(chk imglink image)" 2000x1333
n=$(grep -c '"kind":"image".*"host":"agy"' "$ST/compress.ndjson")
[ "$n" -ge 1 ] && ok "agy image rows are recorded ($n)" || no "no agy image row, so the token check below would be empty"
grep '"kind":"image"' "$ST/compress.ndjson" | grep -q '"tokens_' && no "an agy image row claims tokens" || ok "no agy image row claims any token number"

log ""; log "## delegation (routing only: not answer quality, not cost)"
inst delegate agy on >"$WORK/d.log" 2>&1 || no "delegate agy on failed: $(head -c 300 "$WORK/d.log")"
is "four managed agents written" "$(ls "$H/.gemini/config/agents" 2>/dev/null | tr '\n' ' ')" "ctx-builder.md ctx-researcher.md ctx-scout.md ctx-verifier.md "
for a in ctx-scout ctx-builder ctx-researcher ctx-verifier; do
  case $a in ctx-researcher) sub=$(step_read "$P/big.txt");; *) sub=$(step_cmd "echo from-$a");; esac
  m1="You are a fast read-only scout"; [ $a = ctx-builder ] && m1="focused implementation worker"; [ $a = ctx-researcher ] && m1="You are a research specialist"; [ $a = ctx-verifier ] && m1="independent adversarial verifier"
  printf '{"lead":[{"name":"invoke_subagent","args":{"TypeName":"%s","Role":"e2e worker","Prompt":"do the one scripted step"}},%s],"threads":[{"match":"%s","steps":[%s]}]}' "$a" "$(step_cmd 'sleep 4')" "$m1" "$sub" >"$WORK/s-$a.json"
  agyrun "d-$a" "$WORK/s-$a.json"
  line=$(chk "d-$a" models | grep "^$a ")
  log "  $line"
  case $a in ctx-scout) want=gemini-3.1-flash-lite;; ctx-verifier) want=$(chk "d-$a" models | awk '$1=="lead"{print $2}');; *) want=gemini-3-flash-preview;; esac
  is "$a ran on its tier" "$(echo "$line" | awk '{print $2}')" "$want"
  case "$line" in *" ran") ok "$a executed its tool";; *) no "$a: no tool result";; esac
done

log ""; log "## large-read gate (config shunt on; off by default)"
inst config shunt on >"$WORK/g.log" 2>&1 || no "config shunt on failed: $(head -c 300 "$WORK/g.log")"
grep -q '"read_file|run_command"' "$HJ" && ok "the gate added run_command to the PreToolUse entry" || no "no gate matcher in hooks.json"
seq 1 900 >"$P/gate.txt"; seq 1 901 >"$P/gate2.txt"
printf '{"lead":[%s,%s]}' "$(step_read "$P/gate.txt")" "$(step_read "$P/gate.txt")" >"$WORK/s-g.json"
agyrun gate "$WORK/s-g.json"; chk gate results >"$WORK/rg"
field 0 head <"$WORK/rg" | grep -q "ctx-optimize shunt" && ok "first whole read denied, the model received the reason" || no "no denial: $(field 0 head <"$WORK/rg" | head -c 200)"
field 1 head <"$WORK/rg" | grep -q "ctx-optimize shunt" && no "the repeat read was denied too" || ok "the repeat read is allowed"
printf '{"lead":[%s]}' "$(step_cmd "cat $P/gate.txt")" >"$WORK/s-gc.json"
agyrun gatecat "$WORK/s-gc.json"; chk gatecat results | grep -q "ctx-optimize shunt" && ok "cat of a large file is denied" || no "cat not gated: $(chk gatecat results | head -c 200)"
printf '{"lead":[{"name":"invoke_subagent","args":{"TypeName":"ctx-scout","Role":"e2e worker","Prompt":"read it"}},%s],"threads":[{"match":"You are a fast read-only scout","steps":[%s]}]}' "$(step_cmd 'sleep 4')" "$(step_read "$P/gate2.txt")" >"$WORK/s-gs.json"
agyrun gatesub "$WORK/s-gs.json"
python3 -I - "$ST/compress.ndjson" >"$WORK/shunt.rows" <<'PY'
import json, sys
for l in open(sys.argv[1]):
    e = json.loads(l)
    if e.get("kind") == "shunt" and e.get("host") == "agy":
        print("  row tool=%s reason=%s lines=%s" % (e.get("tool"), e.get("reason"), e.get("lines")))
PY
cat "$WORK/shunt.rows" | tee -a "$OUT"
grep -q "reason=subagent" "$WORK/shunt.rows" && ok "the worker's own whole read is not blocked" || no "no subagent row"

log ""; log "## script mode (run_workflow)"
printf '{"lead":[{"name":"run_workflow","args":{"Script":"r = await call_tool(\\"run_command\\")","Description":"e2e","WaitMsBeforeAsync":10000}},%s]}' "$(step_cmd 'seq 1 20000')" >"$WORK/s-w.json"
agyrun wf "$WORK/s-w.json" --dangerously-skip-permissions; chk wf results >"$WORK/rw" # headless auto-denies run_workflow without it
field 0 head <"$WORK/rw" | grep -q "call_tool' is not defined" && log "  call_tool is not enabled in this configuration (NameError), so script tool calls could not be observed" || log "  run_workflow said: $(field 0 head <"$WORK/rw" | head -c 200)"
if [ "$(field 1 name <"$WORK/rw")" != run_command ]; then no "no command result after the workflow: $(head -c 200 "$WORK/rw")"
elif field 1 head <"$WORK/rw" | grep -q "Original: "; then no "compressed after a call_tool workflow"
else ok "after a workflow that names call_tool, the result is left whole ($(field 1 bytes <"$WORK/rw") bytes, agy's own cut; read from the real transcript)"; fi
grep '"reason":"script-internal"' "$ST/compress.ndjson" | grep -q '"origin":"script"' && ok "the row says script-internal, origin script" || no "no script-internal row"
grep '"host":"agy"' "$ST/compress.ndjson" | grep -q '"origin":"direct"' && ok "a direct agy call is recorded as read by the model" || no "no direct agy row"
n=$(grep '"kind":"shunt"' "$ST/compress.ndjson" | grep -c -v '"origin"')
[ "$n" = 0 ] && grep -q '"kind":"shunt"' "$ST/compress.ndjson" && ok "every agy gate row says who made the call" || no "agy gate rows without origin: $n"

log ""; log "## logging"
inst usage --compress >"$WORK/usage.txt" 2>&1; head -20 "$WORK/usage.txt" | sed 's/^/  /' | tee -a "$OUT" >/dev/null
inst usage --compress --json >"$WORK/usage.json" 2>&1
grep -q '"host":"agy"' "$ST/compress.ndjson" && ok "audit rows carry host agy" || no "no agy rows"
grep -q "agy" "$WORK/usage.json" && ok "usage --compress reports agy" || no "usage --compress does not mention agy"
python3 -I -c 'import json,sys
def walk(v):
    if isinstance(v,dict):
        im=v.get("images") or v.get("image")
        if im: print("  usage image summary:", json.dumps(im)[:300]); assert not any(x for k,x in im.items() if "token" in k), im
        for x in v.values(): walk(x)
walk(json.load(open(sys.argv[1])))' "$WORK/usage.json" >"$WORK/img.sum" 2>&1 && ok "usage --compress shows no image tokens saved" || no "image tokens in usage: $(head -c 200 "$WORK/img.sum")"
cat "$WORK/img.sum" | tee -a "$OUT"

log ""; log "## uninstall"
inst delegate agy off >>"$WORK/d.log" 2>&1
is "delegate agy off removed the agents" "$(ls "$H/.gemini/config/agents" 2>/dev/null | wc -l | tr -d ' ')" 0
inst uninstall >"$WORK/u.log" 2>&1
cmp -s "$HJ" "$WORK/hooks.orig" && ok "hooks.json is byte-for-byte what the user had" || no "hooks.json differs: $(head -c 300 "$HJ")"
[ -e "$HJ.ctx-optimize-before" ] && no "saved copy left behind" || ok "no saved copy left behind"

log ""; log "## owner's files"
gemhash >"$WORK/gem.after"
cmp -s "$WORK/gem.before" "$WORK/gem.after" && ok "$(wc -l <"$WORK/gem.before" | tr -d ' ') real ~/.gemini config files hash the same before and after" || no "real ~/.gemini config changed: $(diff "$WORK/gem.before" "$WORK/gem.after" | head -5)"
log ""; log "pass=$pass fail=$fail  (logs: $WORK)"
[ "$fail" -eq 0 ]
