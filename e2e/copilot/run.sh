#!/usr/bin/env bash
# GitHub Copilot CLI real-host e2e (ADR 2026-12-06-copilot-host). ZERO COST: the real, unmodified copilot binary runs against a scripted
# fake Anthropic endpoint on 127.0.0.1 (COPILOT_OFFLINE=true, BYOK env, a dummy key, no GitHub account), so no model is ever called.
# Run it inside the klark session ctx-optimize-test (export KLARK_SESSION=ctx-optimize-test; see the ADR). Everything is isolated:
# a throwaway HOME, COPILOT_HOME, TMPDIR (Copilot's "system temp dir") and ctx-optimize store under one temp tree; e2e/lib/guard.sh
# pins them, refuses a real one, and fails the run if the owner's real ctx-optimize / Claude / Devin / Copilot config moves.
# Copilot is started WITHOUT --allow-all-paths, so a path rewrite outside the working dir and temp dir is denied (as in real -p use).
# Cells: compress (bash small/mid/huge, non-zero exit, view text), image (shrink + OCR-mode fallback), failure paths (binary missing,
# bad config, tool error, crashing worker), delegate (--agent + audit), metrics, uninstall. Results: e2e/results/copilot-<date>-<pid>.md
# Usage: bash e2e/copilot/run.sh        CELLS='compress|image' bash e2e/copilot/run.sh   (regex over cell groups)
set -u
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-cp.XXXXXX"); WORK=$(cd "$WORK" && pwd -P); export WORK
HM=$WORK/home; ST=$WORK/store; XD=$WORK/xdg; TMP=$WORK/tmp; BIN=$WORK/bin; CELLS_DIR=$WORK/cells
mkdir -p "$HM" "$ST" "$XD" "$TMP" "$BIN" "$CELLS_DIR"
ctxo_pin_claude_dir "$HM/.claude"; ctxo_pin_copilot_dir "$HM/.copilot"
OUT=${OUT:-$REPO/e2e/results/copilot-$(date +%Y-%m-%d)-$$.md}; mkdir -p "$(dirname "$OUT")"; : > "$OUT"
WANT=${CELLS:-.*}
# Copilot's file scope is the working dir and the system temp dir, so on Copilot the saved originals (and shrunk images) live in
# <tmp>/ctx-optimize-copilot-<uid>, not in the store; the store keeps only config and the audit rows.
ARTR=$TMP/ctx-optimize-copilot-$(id -u); ARTD=$ARTR/artifacts
MOCK_PID=""
trap 'ctxo_rc=$?; [ -n "$MOCK_PID" ] && kill "$MOCK_PID" 2>/dev/null; echo "WORK=$WORK"; ctxo_guard_finish "$ctxo_rc"' EXIT
log() { printf '%s\n' "$*" | tee -a "$OUT"; }
pass=0; fail=0
ok() { pass=$((pass+1)); log "- PASS $1"; }
no() { fail=$((fail+1)); log "- FAIL $1"; }
chk() { if [ "$2" = "$3" ]; then ok "$1 ($2)"; else no "$1 (got '$2', want '$3')"; fi; }
lt() { if [ -n "$2" ] && [ "$2" -lt "$3" ] 2>/dev/null; then ok "$1 ($2 < $3)"; else no "$1 (got '$2', want < $3)"; fi; }
has() { case "$2" in *"$3"*) ok "$1";; *) no "$1 (missing '$3' in '${2:0:160}')";; esac; }
hasnt() { case "$2" in *"$3"*) no "$1 (found '$3')";; *) ok "$1";; esac; }
want() { echo "$1" | grep -Eq "^($WANT)"; }
CK() { python3 -I "$HERE/check.py" "$@"; }
ctxo_cell setup
log "# ctx-optimize x GitHub Copilot CLI e2e $(date -u +%FT%TZ)"
log "ctx-optimize: $(cd "$REPO" && git rev-parse --short HEAD)   host: $(copilot --version 2>&1 | head -1)   klark session: ${KLARK_SESSION:-<not in klark>}   work: $WORK"
log "model: scripted fake Anthropic endpoint (cost 0)  |  copilot flags: -p --allow-all-tools (NOT --allow-all-paths)  |  isolated HOME/COPILOT_HOME/TMPDIR/store"
log ""
(cd "$REPO" && go build -o "$BIN/ctx-optimize" ./cmd/ctx-optimize) || { log "build failed"; exit 1; }
command -v copilot >/dev/null || { log "copilot not on PATH"; exit 1; }
CPDIR=$(dirname "$(command -v copilot)"); SYSPATH="$CPDIR:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
run() { ctxo_run "$ST" "$HM" "$XD" "$BIN/ctx-optimize" "$@"; }

mkpng() { python3 -I - "$1" "$2" "$3" <<'PY'
import zlib, struct, sys
p, w, h = sys.argv[1], int(sys.argv[2]), int(sys.argv[3])
rows = []
for y in range(h):  # a screenshot-like image: flat panels, bars, a few busy stripes (compresses like a real UI capture)
    r = bytearray([0])
    for x in range(w):
        if (y // 40) % 5 == 0 and (x // 7) % 3 == 0: v = ((x * 31 + y * 17) % 251, 40, 90)
        elif x < w // 5: v = (30, 34, 45)
        elif (x // 200 + y // 150) % 2: v = (240, 242, 247)
        else: v = (210, 220, 235)
        r += bytes(v)
    rows.append(bytes(r))
def ch(t, d):
    c = struct.pack(">I", len(d)) + t + d
    return c + struct.pack(">I", zlib.crc32(t + d) & 0xffffffff)
open(p, "wb").write(b"\x89PNG\r\n\x1a\n" + ch(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0)) + ch(b"IDAT", zlib.compress(b"".join(rows), 6)) + ch(b"IEND", b""))
PY
}

PORT=18900
# cell NAME 'MOCK_SCRIPT json' -> runs copilot once against a fresh scripted mock. Sets CELL, REQ, ROWS, CPEXIT.
# The tokens BIGTXT / IMGPATH in the script are replaced by absolute paths in the cell's project dir. CELL_SETUP (a function name)
# runs in that dir first. CP_PATH overrides PATH; CP_EXTRA = extra copilot args.
cell() {
  local name=$1 script=$2; shift 2
  CELL=$CELLS_DIR/$name; mkdir -p "$CELL/proj"; REQ=$CELL/requests.ndjson; ROWS=$ST/compress.ndjson
  ctxo_cell "$name"
  if [ -n "${CELL_SETUP:-}" ]; then ( cd "$CELL/proj" && ${CELL_SETUP} ); fi
  script=${script//IMGPATH/$CELL/proj/big.png}; script=${script//BIGTXT/$CELL/proj/big.txt}
  PORT=$((PORT+1))
  MOCK_SCRIPT="$script" python3 -I "$HERE/mock_anthropic.py" "$PORT" "$REQ" & MOCK_PID=$!
  sleep 0.7
  : > "$ROWS"; rm -rf "$ST/artifacts" "$ARTD"
  ( cd "$CELL/proj" && env -i PATH="${CP_PATH:-$BIN:$SYSPATH}" HOME="$HM" TMPDIR="$TMP" TERM=dumb COPILOT_HOME="$HM/.copilot" XDG_CONFIG_HOME="$XD" \
      CTX_OPTIMIZE_STORE="$ST" COPILOT_OFFLINE=true COPILOT_AUTO_UPDATE=false COPILOT_PROVIDER_TYPE=anthropic \
      COPILOT_PROVIDER_BASE_URL="http://127.0.0.1:$PORT" COPILOT_PROVIDER_API_KEY=fake-key-not-real COPILOT_MODEL=claude-sonnet-mock \
      COPILOT_PROVIDER_VISION=true "$@" \
      timeout 120 copilot -p "do it" --allow-all-tools --output-format json --no-auto-update ${CP_EXTRA:-} \
      > "$CELL/copilot.jsonl" 2> "$CELL/copilot.stderr" )
  CPEXIT=$?
  kill "$MOCK_PID" 2>/dev/null; wait "$MOCK_PID" 2>/dev/null; MOCK_PID=""
}
tr_bytes() { CK get "$REQ" tool_result_bytes; }
tr_head() { CK get "$REQ" tool_result_head; }
big() { tr_bytes | awk '{print ($1>13000)?"yes":"no"}'; }
artifact_count() { find "$ARTD" -maxdepth 1 -name '*.txt' 2>/dev/null | wc -l | tr -d ' '; }
creds_dummy() { python3 -I - "$REQ" <<'PY'
import json, sys
print(all(json.loads(l).get("cred_is_dummy") is True for l in open(sys.argv[1]) if '"POST"' in l))
PY
}
mk_img() { mkpng big.png 2400 1600; }
mk_text() { python3 -I -c "
open('big.txt','w').write(''.join('line %d of a long source file with some words in it\n' % i for i in range(1, 251)))"; }

# ---- install through the real product path: install --copilot --compress, then config input-compress on + audit on
ctxo_cell install
run install --copilot --compress >"$WORK/install.log" 2>&1
run config input-compress on >>"$WORK/install.log" 2>&1
run config input-compress audit on >>"$WORK/install.log" 2>&1
log "## install"
chk "compress hook file written under COPILOT_HOME" "$(test -f "$HM/.copilot/hooks/ctx-optimize-compress.json" && echo yes || echo no)" yes
chk "sessionStart pointer file written" "$(test -f "$HM/.copilot/hooks/ctx-optimize.json" && echo yes || echo no)" yes
has "hook file names --host copilot" "$(cat "$HM/.copilot/hooks/ctx-optimize-compress.json")" "ctx-optimize hook post-tool --host copilot"
log ""

if want compress; then
log "## compress (postToolUse modifiedResult)"
cell compress-bash-3000 '{"tool":"bash","input":{"command":"seq 1 3000","description":"n"}}'
chk "copilot exit" "$CPEXIT" 0
chk "model credential was the dummy" "$(creds_dummy)" True
lt "model saw a compressed result, not the raw 13.9 KB" "$(tr_bytes)" 3000
has "the model's result carries the Original: pointer" "$(tr_head)" "Original: "
chk "row: host copilot, compressed" "$(CK rows "$ROWS" host=copilot outcome=compressed tool=bash)" 1
chk "row bytes_out equals what the model saw" "$(CK rowfield "$ROWS" host=copilot outcome=compressed bytes_out)" "$(tr_bytes)"
ART=$(ls "$ARTD"/*.txt 2>/dev/null | head -1)
chk "artifact holds all 3000 lines" "$(wc -l < "$ART" 2>/dev/null | tr -d ' ')" 3000
chk "read-lines recovers line 1500 exactly" "$(ctxo_store_run "$ST" "$BIN/ctx-optimize" read-lines "$ART" --store "$ARTR" --from 1500 --to 1500 2>/dev/null | grep -c '^1500 | 1500$')" 1

# Recovery from the preview, by the MODEL, through the shell: the preview's own read-lines command must work inside Copilot's file
# scope. (A store under the home directory, the default, is outside it: Copilot's shell is denied that path in -p, which is why the
# saved original lives in the system temp dir on Copilot.)
cell recover-readlines '{"tool":"bash","input":{"command":"seq 1 3000","description":"n"},"then":{"tool":"bash","input":{"command":"{READCMD}","description":"recover"}}}'
SCOPE=other; [ "${ARTR#"$TMP"/}" != "$ARTR" ] && SCOPE=temp
chk "recovery: the saved original is in the system temp dir (Copilot's file scope) and none is in the store" "$SCOPE/$(ls "$ARTD"/*.txt 2>/dev/null | wc -l | tr -d ' ')/$(ls "$ST"/artifacts 2>/dev/null | wc -l | tr -d ' ')" "temp/1/0"
has "recovery: the model ran the command the preview gave it and got line 1500" "$(CK get "$REQ" tool_result_head)" "1500 | 1500"
has "recovery: line 1501 came back too" "$(CK get "$REQ" tool_result_head)" "1501 | 1501"
hasnt "recovery: no permission denial" "$(CK get "$REQ" tool_result_head)" "Permission denied"

# a second, capture-only hook records Copilot's raw stub for the huge output (the unit-test fixture was taken this way)
python3 -I -c "
import json
json.dump({'version':1,'hooks':{'postToolUse':[{'type':'command','matcher':'bash','bash':'cat > $WORK/stub-capture.json; true','timeoutSec':10}]}},open('$HM/.copilot/hooks/zz-capture.json','w'))"
cell compress-bash-huge '{"tool":"bash","input":{"command":"seq 1 60000","description":"n"}}'
rm -f "$HM/.copilot/hooks/zz-capture.json"
chk "huge: Copilot's stub names a spill file in the system temp dir (the fixture shape)" "$(python3 -I -c "
import json,re,sys
t=json.load(open(sys.argv[1]))['toolResult']['textResultForLlm']
m=re.search(r'Saved to: (\S+)', t)
print('ok' if t.startswith('Output too large to read at once (') and m and re.match(r'.*/[0-9]{10,}-copilot-tool-output-[0-9]+-[0-9a-f-]{8,}\.txt$', m.group(1)) else 'no')" "$WORK/stub-capture.json" 2>&1)" ok
lt "huge output: the model saw under 4 KB" "$(tr_bytes)" 4000
ART=$(ls "$ARTD"/*.txt 2>/dev/null | head -1)
log "  (huge: row bytes_in=$(CK rowfield "$ROWS" host=copilot outcome=compressed bytes_in) bytes_shown=$(CK rowfield "$ROWS" host=copilot outcome=compressed bytes_shown) artifact lines=$(wc -l < "$ART" 2>/dev/null | tr -d ' '))"
chk "huge output: artifact is complete (Copilot did not clip first)" "$(wc -l < "$ART" 2>/dev/null | tr -d ' ')" 60000

cell compress-bash-exit3 '{"tool":"bash","input":{"command":"seq 1 3000; ls /nonexistent_zz; exit 3","description":"n"}}'
has "non-zero exit: the real exit status survives" "$(CK get "$REQ" tool_result_head)$(CK get "$REQ" tool_result_tail)" "exit status: 3"
chk "non-zero exit: row compressed" "$(CK rows "$ROWS" host=copilot outcome=compressed tool=bash)" 1

cell compress-bash-small '{"tool":"bash","input":{"command":"echo hello-small","description":"n"}}'
has "small output reaches the model untouched" "$(tr_head)" "hello-small"
chk "small output: no artifact saved" "$(artifact_count)" 0
chk "small output: passthrough row" "$(CK rows "$ROWS" host=copilot outcome=passthrough reason=below-threshold)" 1

CELL_SETUP=mk_text cell compress-view-text '{"tool":"view","input":{"path":"BIGTXT"}}'
CELL_SETUP=
log "  (view text: model_bytes=$(tr_bytes) host=copilot tool=read rows: $(CK rows "$ROWS" host=copilot tool=read) compressed: $(CK rows "$ROWS" host=copilot tool=read outcome=compressed))"
chk "view of a large text file is compressed" "$(CK rows "$ROWS" host=copilot tool=read outcome=compressed)" 1
fi

if want image; then
log ""; log "## image (preToolUse modifiedArgs, shrink copy in the system temp dir)"
run config input-compress image off >>"$WORK/install.log" 2>&1
CELL_SETUP=mk_img cell image-control '{"tool":"view","input":{"path":"IMGPATH"}}'
log "  control (image switch off): the model got $(CK dims "$REQ")"
run config input-compress image on >>"$WORK/install.log" 2>&1
CELL_SETUP=mk_img cell image-shrink '{"tool":"view","input":{"path":"IMGPATH"}}'
CELL_SETUP=
ON=$(CK dims "$REQ")
log "  hook on: the model got $ON"
chk "copilot exit" "$CPEXIT" 0
LONG=$(echo "$ON" | tr 'x' '\n' | sort -n | tail -1)
lt "the model's image long edge is at most 1024" "$LONG" 1025
hasnt "the rewritten read was not denied for file scope" "$(tr_head)" "Permission denied"
chk "image row: host copilot, kind image" "$(CK rows "$ROWS" host=copilot kind=image)" 1
COPY=$(find "$TMP" -path '*ctx-optimize-copilot-*' -name '*.png' 2>/dev/null | head -1)
chk "the copy lives in the system temp dir (Copilot's file scope), not the store" "$(case "$COPY" in "$TMP"/ctx-optimize-copilot-*) echo yes;; *) echo no;; esac)" yes
chk "nothing was written to the store images dir" "$(ls "$ST/artifacts/images" 2>/dev/null | wc -l | tr -d ' ')" 0
chk "the user's original image is untouched" "$(python3 -I -c "
import struct;d=open('$CELLS_DIR/image-shrink/proj/big.png','rb').read(); print('%dx%d' % struct.unpack('>II', d[16:24]))")" 2400x1600

run config input-compress image-mode ocr >>"$WORK/install.log" 2>&1
CELL_SETUP=mk_img cell image-ocr-mode '{"tool":"view","input":{"path":"IMGPATH"}}'
CELL_SETUP=
OCRLONG=$(CK dims "$REQ" | tr 'x' '\n' | sort -n | tail -1)
lt "ocr mode degrades to a shrunk image on Copilot (long edge <= 1024)" "$OCRLONG" 1025
chk "the fallback reason is recorded" "$(CK rowfield "$ROWS" host=copilot kind=image fallback)" host-file-scope
run config input-compress image-mode shrink >>"$WORK/install.log" 2>&1
fi

if want fail; then
log ""; log "## failure paths (each must leave the call and its result intact; preToolUse is fail-closed on Copilot)"
CP_PATH="$SYSPATH" cell fail-binary-missing-bash '{"tool":"bash","input":{"command":"seq 1 3000","description":"n"}}'
chk "binary missing: copilot exit" "$CPEXIT" 0
chk "binary missing: the raw output reaches the model whole (13.9 KB)" "$(big)" yes
CP_PATH="$SYSPATH" CELL_SETUP=mk_img cell fail-binary-missing-view '{"tool":"view","input":{"path":"IMGPATH"}}'
CELL_SETUP=
chk "binary missing: the image view is NOT denied (preToolUse wrapper exits 0)" "$(CK dims "$REQ" | grep -c 'x')" 1
hasnt "binary missing: no hook denial text" "$(tr_head)" "Denied by preToolUse"
printf '{not json' > "$ST/config.json"
cell fail-bad-config-bash '{"tool":"bash","input":{"command":"seq 1 3000","description":"n"}}'
chk "bad config: raw output reaches the model" "$(big)" yes
CELL_SETUP=mk_img cell fail-bad-config-view '{"tool":"view","input":{"path":"IMGPATH"}}'
CELL_SETUP=
chk "bad config: the image view is not denied" "$(CK dims "$REQ" | grep -c 'x')" 1
rm -f "$ST/config.json"; run config input-compress on >>"$WORK/install.log" 2>&1; run config input-compress audit on >>"$WORK/install.log" 2>&1
# BIGTXT is a path inside the project dir that this cell never creates: Copilot's own "does not exist" error, not a permission denial
cell fail-tool-error-view '{"tool":"view","input":{"path":"BIGTXT"}}'
chk "tool error (view of a missing file): copilot exit" "$CPEXIT" 0
has "tool error: the model got an error text" "$(tr_head)" "xist"
chk "tool error: no row claims a saving" "$(CK rows "$ROWS" outcome=compressed)" 0
cell fail-tool-error-bash '{"tool":"bash","input":{"command":"definitely_not_a_command_zz","description":"n"}}'
has "tool error (bash command not found): the model got the shell's error" "$(tr_head)" "not found"
mkdir -p "$WORK/crashbin"; printf '#!/bin/sh\necho "boom" >&2\nexit 3\n' > "$WORK/crashbin/ctx-optimize"; chmod +x "$WORK/crashbin/ctx-optimize"
CP_PATH="$WORK/crashbin:$SYSPATH" cell fail-worker-crash-bash '{"tool":"bash","input":{"command":"seq 1 3000","description":"n"}}'
chk "crashing worker: raw output reaches the model" "$(big)" yes
CP_PATH="$WORK/crashbin:$SYSPATH" CELL_SETUP=mk_img cell fail-worker-crash-view '{"tool":"view","input":{"path":"IMGPATH"}}'
CELL_SETUP=
chk "crashing worker: the image view is not denied" "$(CK dims "$REQ" | grep -c 'x')" 1
fi

if want delegate; then
log ""; log "## delegate (custom agents, tool scoping, audit)"
cell delegate-control '{"tool":"bash","input":{"command":"echo from-main","description":"n"}}'
CTRL_TOOLS=$(CK ntools "$REQ")
run delegate copilot on --subagent-model mock-sub-model >"$WORK/delegate.log" 2>&1
chk "agent files written" "$(ls "$HM/.copilot/agents" 2>/dev/null | wc -l | tr -d ' ')" 4
has "agent file has the name, tools and model lines" "$(cat "$HM/.copilot/agents/ctx-scout.agent.md")" 'tools: ["execute", "read", "search"]'
CP_EXTRA="--agent ctx-scout" cell delegate-agent '{"tool":"bash","input":{"command":"echo from-scout","description":"n"}}'
CP_EXTRA=
chk "copilot --agent ctx-scout ran" "$CPEXIT" 0
AG_TOOLS=$(CK ntools "$REQ")
lt "the agent file was loaded: its tools list shrank the toolset ($CTRL_TOOLS -> $AG_TOOLS)" "$AG_TOOLS" "$CTRL_TOOLS"
chk "the session records the agent" "$(grep -l ctx-scout "$HM"/.copilot/session-state/*/events.jsonl 2>/dev/null | wc -l | tr -d ' ' | awk '{print ($1>=1)?"yes":"no"}')" yes
log "  NOTE: --agent ctx-scout makes the agent the MAIN session, and a BYOK main session keeps COPILOT_MODEL (the agent's model: line is not applied to it). Routing is proven below through the task tool, which is how a lead delegates."
# BYOK sub-agent dispatch: the lead calls the task tool with agent_type ctx-scout; the sub-agent's request must carry the agent file's model
cell delegate-task '{"tool":"task","input":{"description":"scout the repo","prompt":"say hi","agent_type":"ctx-scout","name":"scout1"}}'
SUBM=$(python3 -I - "$REQ" <<'PY'
import json, sys
rs = [json.loads(l) for l in open(sys.argv[1]) if '"POST"' in l and "has_tools" in l]
lead = rs[0]; subs = [r for r in rs if r.get("model") != lead.get("model")]
print("%s|%s|%s" % (lead.get("model"), subs[0].get("model") if subs else "", subs[0].get("n_tools") if subs else ""))
PY
)
chk "task dispatch: the lead stayed on the session model" "${SUBM%%|*}" claude-sonnet-mock
chk "task dispatch: the sub-agent request carried the agent file's model (cost routing works on BYOK)" "$(echo "$SUBM" | cut -d'|' -f2)" mock-sub-model
lt "task dispatch: the sub-agent got the scoped toolset, not the lead's $CTRL_TOOLS tools" "$(echo "$SUBM" | cut -d'|' -f3)" "$CTRL_TOOLS"
AU=$(ctxo_store_run "$ST" env COPILOT_HOME="$HM/.copilot" "$BIN/ctx-optimize" delegate copilot audit 2>&1)
has "delegate audit reads the real session-state (per-model turns)" "$AU" "claude-sonnet-mock"
has "delegate audit attributes turns to the sub-agent model" "$AU" "mock-sub-model"
run delegate copilot off >>"$WORK/delegate.log" 2>&1
chk "agent files removed" "$(ls "$HM/.copilot/agents" 2>/dev/null | wc -l | tr -d ' ')" 0
fi

if want tui; then
log ""; log "## interactive TUI (pty-driven, same fake endpoint; hooks must fire and a rewritten image path must not raise a permission prompt)"
rm -f "$ST/config.json"; run config input-compress on >> "$WORK/install.log" 2>&1; run config input-compress audit on >> "$WORK/install.log" 2>&1
TUIC=$CELLS_DIR/tui-image; mkdir -p "$TUIC/proj"; ctxo_cell tui-image
( cd "$TUIC/proj" && mk_img ); PORT=$((PORT+1))
MOCK_SCRIPT='{"tool":"view","input":{"path":"'"$TUIC"'/proj/big.png"}}' python3 -I "$HERE/mock_anthropic.py" "$PORT" "$TUIC/requests.ndjson" & MOCK_PID=$!
sleep 0.7; : > "$ST/compress.ndjson"
env -i PATH="$BIN:$SYSPATH" HOME="$HM" TMPDIR="$TMP" TERM=xterm-256color COPILOT_HOME="$HM/.copilot" XDG_CONFIG_HOME="$XD" \
    CTX_OPTIMIZE_STORE="$ST" COPILOT_OFFLINE=true COPILOT_AUTO_UPDATE=false COPILOT_PROVIDER_TYPE=anthropic \
    COPILOT_PROVIDER_BASE_URL="http://127.0.0.1:$PORT" COPILOT_PROVIDER_API_KEY=fake-key-not-real COPILOT_MODEL=claude-sonnet-mock \
    COPILOT_PROVIDER_VISION=true python3 -I "$HERE/tui.py" "$TUIC/tui.raw" "$TUIC/proj" "look at big.png" >/dev/null 2>&1
kill "$MOCK_PID" 2>/dev/null; wait "$MOCK_PID" 2>/dev/null; MOCK_PID=""
REQ=$TUIC/requests.ndjson; ROWS=$ST/compress.ndjson
chk "TUI: the model received the image shrunk to a long edge of 1024" "$(CK dims "$REQ")" "1024x683"
chk "TUI: an image row from the hook" "$(CK rows "$ROWS" host=copilot kind=image)" 1
hasnt "TUI: no permission prompt for the rewritten path" "$(python3 -I -c "import sys,re;print(re.sub(r'\x1b\[[0-9;?]*[A-Za-z]','',open(sys.argv[1],errors='replace').read()))" "$TUIC/tui.raw")" "Permission requested"
fi

if want metrics; then
log ""; log "## metrics and uninstall"
run config input-compress on >/dev/null 2>&1
cell metrics-seed '{"tool":"bash","input":{"command":"seq 1 3000","description":"n"}}'
U=$(ctxo_store_run "$ST" "$BIN/ctx-optimize" usage --compress 2>&1)
has "usage --compress groups the run under copilot" "$U" "copilot"
run uninstall >"$WORK/uninstall.log" 2>&1
chk "uninstall removed the compress hook file" "$(test -f "$HM/.copilot/hooks/ctx-optimize-compress.json" && echo present || echo gone)" gone
chk "uninstall removed the pointer file" "$(test -f "$HM/.copilot/hooks/ctx-optimize.json" && echo present || echo gone)" gone
fi

log ""
log "result: $pass passed, $fail failed"
[ $fail = 0 ]
