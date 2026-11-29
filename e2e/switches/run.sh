#!/usr/bin/env bash
# Config-switch e2e (ADR 2026-11-29-config-switches; dev-only, not in task ci): REAL Claude Code (haiku) and REAL
# Devin (free plan) sessions behave differently when a switch is flipped. Same harness style as e2e/compress and
# e2e/images: one throwaway klark workspace per cell inside KLARK_SESSION (default ctx-optimize0test), hooks from the
# REAL installer (install --claude --devin --compress into a temp HOME/XDG, pinned to the binary built from this tree),
# temp CTX_OPTIMIZE_STORE, temp repo. Assertions read files (transcript jsonl / sessions.db, compress.ndjson, the
# artifact dir) via e2e/switches/check.py, never what the model said. Nothing under the real ~/.claude*, ~/.config/devin
# or ~/ctxoptimize is written (the hosts write their own transcripts, which are only read).
# Cells: A defaults, B input off, C image off, D all off, E1/E2 project overrides global, F flip mid-session, G delegate.
# Each cell runs REPS times (default 2); passes once + fails once = FLAKY = failure.
# Usage: bash e2e/switches/run.sh              (all)   HOSTS=claude CELLS="A B" REPS=1 bash e2e/switches/run.sh
set -u
export PYTHONDONTWRITEBYTECODE=1
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-sw.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
KS=${KLARK_SESSION:-ctx-optimize0test}; HOSTS=${HOSTS:-"claude devin"}; CELLS=${CELLS:-"A B C D E1 E2 F G"}; REPS=${REPS:-2}
BIN="$WORK/bin/ctx-optimize"; DATE=$(date +%Y-%m-%d); OUT="$REPO/e2e/results/$DATE-switches.md"; V="$WORK/verdicts.ndjson"; : > "$V"
mkdir -p "$WORK/bin" "$(dirname "$OUT")"
k() { klark --session "$KS" "$@"; }
log() { printf '%s\n' "$*"; }
WSLIST=""; LPID=""
trap 'for w in $WSLIST; do k workspace close "$w" >/dev/null 2>&1; done; [ -n "$LPID" ] && kill "$LPID" 2>/dev/null' EXIT

(cd "$REPO" && go build -o "$BIN" ./cmd/ctx-optimize && go build -o "$WORK/bin/ctx-optimize-adapters" ./cmd/ctx-optimize-adapters) || { log "build failed"; exit 1; }
H="$WORK/home"; X="$WORK/xdg"; mkdir -p "$H" "$X"
HOME="$H" XDG_CONFIG_HOME="$X" CTX_OPTIMIZE_STORE="$WORK/inst" "$BIN" install --claude --devin --compress --yes >"$WORK/install.log" 2>&1 || { log "install failed"; cat "$WORK/install.log"; exit 1; }
# the pane's shell rc puts an installed ctx-optimize ahead of PATH: pin the hooks to the binary built here
sed "s#ctx-optimize hook #$BIN hook #g" "$H/.claude/settings.json" > "$WORK/claude-settings.json"
python3 - "$X/devin/config.json" "$WORK/devin-cfg.json" "$BIN" <<'PY'
import json, sys
c = json.loads(open(sys.argv[1]).read().replace("ctx-optimize hook ", sys.argv[3] + " hook ")); c["skip_workspace_trust"] = True
json.dump(c, open(sys.argv[2], "w"))
PY
grep -q "$BIN hook" "$WORK/claude-settings.json" "$WORK/devin-cfg.json" || { log "hook pinning failed"; exit 1; }
CLAUDE_V=$(claude --version 2>/dev/null | head -1); DEVIN_V=$(devin --version 2>/dev/null | head -1); KLARK_V=$(klark --version 2>/dev/null | head -1)
python3 - "$WORK/meta.json" "$DATE" "$(cd "$REPO" && git rev-parse --short HEAD)" "$CLAUDE_V" "$DEVIN_V" "$KLARK_V" <<'PY'
import json, sys
json.dump(dict(zip(["date", "commit", "claude", "devin", "klark"], sys.argv[2:])), open(sys.argv[1], "w"))
PY
log "work $WORK  claude=$CLAUDE_V devin=$DEVIN_V"

start_agent() { # $1 pane $2 host $3 session-id | devin config copy
  local P=$1
  if [ "$2" = claude ]; then k pane run "$P" "claude --model haiku --setting-sources project --settings $WORK/claude-settings.json --session-id $3" >/dev/null 2>&1; sleep 5
  else
    local n o  # the fresh pane's shell is not always ready: agent_pane_busy until it is
    for n in 1 2 3 4 5 6; do o=$(k agent start a --kind devin --pane "$P" -- --config "$3" --permission-mode dangerous 2>&1); echo "$o" | grep -q '"error"' || break; sleep 3; done
  fi
  sleep 3
  local i scr
  for i in 1 2 3 4; do
    scr=$(k agent read "$P" --lines 40 2>/dev/null)
    if echo "$scr" | grep -q "Yes, I accept"; then k agent send-keys "$P" Down >/dev/null; sleep 1; k agent send-keys "$P" Enter >/dev/null; sleep 4
    elif echo "$scr" | grep -qi "trust this folder\|trust the files"; then k agent send-keys "$P" Down >/dev/null; sleep 1; k agent send-keys "$P" Enter >/dev/null; sleep 4
    else break; fi
  done
  k agent wait "$P" --until idle --timeout 60000 >/dev/null 2>&1
}
kprompt() { local o i; for i in 1 2 3 4; do o=$(k agent prompt "$@" 2>&1); echo "$o" >> "$WORK/k.log"; echo "$o" | grep -q agent_not_found || return 0; sleep 6; done; }

# cell -> "<global k=v ...>|<project k=v ...>"
cell_conf() { case $1 in
  A|F) echo "|";; B) echo "input_compression=off|";; C) echo "image_compression=off|";; D) echo "all=off|";;
  E1) echo "all=off|all=on";; E2) echo "all=on|all=off";; esac; }

P_STEPS() { # $1 repo dir
  echo "Do these three steps in order, no commentary. 1) Run exactly this one shell command, once, no pipes or edits: seq 1 20000   2) Use your read tool to read the whole file $1/big.txt   3) Use your read tool on the image $1/img.png and tell me the text in it. Then reply only DONE."
}

run_cell() { # cell host rep
  local cell=$1 host=$2 rep=$3 name="$1-$2-$3" conf g p kv
  conf=$(cell_conf "$cell"); g=${conf%%|*}; p=${conf##*|}
  local ST="$WORK/store-$name" DIR="$WORK/repo-$name" sid cfg key NP
  mkdir -p "$ST" "$DIR"; (cd "$DIR" && git init -q)
  python3 - "$DIR/big.txt" <<'PY'
import sys
open(sys.argv[1], "w").write("".join("READROW-%d some text in the read fixture padding padding padding\n" % i for i in range(1, 601)))
PY
  magick -size 1920x1080 xc:white -fill black -font /System/Library/Fonts/Supplemental/Arial.ttf -pointsize 150 -gravity center -annotate 0 "IMG-$RANDOM" "$DIR/img.png"
  for kv in $g; do (cd "$DIR" && CTX_OPTIMIZE_STORE="$ST" "$BIN" config "${kv%%=*}" "${kv##*=}" >/dev/null) || { log "config set failed: $kv"; return; }; done
  for kv in $p; do (cd "$DIR" && CTX_OPTIMIZE_STORE="$ST" "$BIN" config "${kv%%=*}" "${kv##*=}" --project >/dev/null) || { log "project config set failed: $kv"; return; }; done
  sid=$(uuidgen | tr A-Z a-z); cfg="$WORK/devin-cfg-$name.json"; cp "$WORK/devin-cfg.json" "$cfg"
  key=$sid; [ "$host" = devin ] && key=$DIR
  NP=$(k workspace create --cwd "$DIR" --label "sw-$name" --no-focus --env "CTX_OPTIMIZE_STORE=$ST" --env "PATH=$WORK/bin:$PATH" 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
  [ -n "$NP" ] || { log "no pane for $name"; return; }
  WSLIST="$WSLIST ${NP%%:*}"
  if [ "$host" = claude ]; then start_agent "$NP" claude "$sid"; else start_agent "$NP" devin "$cfg"; fi
  if [ "$cell" = F ]; then
    local one="Run exactly this one shell command, once, no pipes or edits: seq 1 20000   Then reply only DONE." n0 i
    shell_rows_n() { grep -cE '"tool":"(Bash|exec)"' "$ST/compress.ndjson" 2>/dev/null || true; }
    # --wait can return before the tool ran, so each step waits for ITS hook row on disk before the switch is flipped
    step() { n0=$(shell_rows_n); n0=${n0:-0}; kprompt "$NP" "$one" --wait --timeout 180000
      for i in $(seq 1 90); do [ "$(shell_rows_n)" -gt "$n0" ] && break; sleep 2; done
      k agent wait "$NP" --until idle --timeout 60000 >/dev/null 2>&1; sleep 3; }
    step
    (cd "$DIR" && CTX_OPTIMIZE_STORE="$ST" "$BIN" config input_compression off >/dev/null)   # flipped from outside the session
    step
    (cd "$DIR" && CTX_OPTIMIZE_STORE="$ST" "$BIN" config input_compression on >/dev/null)
    step
  else
    kprompt "$NP" "$(P_STEPS "$DIR")" --wait --timeout 240000; sleep 3
  fi
  k agent prompt "$NP" /exit >/dev/null 2>&1; sleep 2
  python3 "$HERE/check.py" observe "$host" "$key" "$ST" "$DIR" > "$WORK/obs-$name.json" 2>"$WORK/obs-$name.err" || { log "observe failed $name: $(tail -2 "$WORK/obs-$name.err")"; echo '{"calls":[],"rows":[],"artifacts":0,"image_edges":[]}' > "$WORK/obs-$name.json"; }
  python3 "$HERE/check.py" eval "$cell" "$host" "$WORK/obs-$name.json" | tee -a "$V"
  k workspace close "${NP%%:*}" >/dev/null 2>&1
}

# G: output_delegation. A local listener counts every request; the worker names it, so "dialed" is observable.
run_g() { # rep
  local rep=$1 ST="$WORK/store-G-$1" DIR="$WORK/repo-G-$1" PORT cnt="$WORK/g-count-$1"
  mkdir -p "$ST" "$DIR"; (cd "$DIR" && git init -q); echo "say hi" > "$DIR/task.md"; : > "$cnt"
  PORT=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')
  python3 - "$PORT" "$cnt" <<'PY' &
import http.server, sys
cnt = sys.argv[2]
class H(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        open(cnt, "a").write("x\n"); self.send_response(500); self.end_headers()
    do_GET = do_POST
    def log_message(self, *a): pass
http.server.HTTPServer(("127.0.0.1", int(sys.argv[1])), H).serve_forever()
PY
  LPID=$!; sleep 1
  printf 'worker:\n  base_url: http://127.0.0.1:%s/v1\n  style: openai\n  model: local\n  max_turns: 2\n  run_seconds: 20\n' "$PORT" > "$ST/config.yaml"
  local onmsg offmsg onrc offrc ondials offdials
  onmsg=$(cd "$DIR" && CTX_OPTIMIZE_STORE="$ST" PATH="$WORK/bin:$PATH" "$BIN" delegate run --task-file task.md --workspace . 2>&1); onrc=$?
  ondials=$(wc -l < "$cnt" | tr -d ' ')
  (cd "$DIR" && CTX_OPTIMIZE_STORE="$ST" "$BIN" config output_delegation off >/dev/null)
  : > "$cnt"
  offmsg=$(cd "$DIR" && CTX_OPTIMIZE_STORE="$ST" PATH="$WORK/bin:$PATH" "$BIN" delegate run --task-file task.md --workspace . 2>&1); offrc=$?
  offdials=$(wc -l < "$cnt" | tr -d ' ')
  kill "$LPID" 2>/dev/null; LPID=""
  python3 - "$onrc" "$ondials" "$onmsg" "$offrc" "$offdials" "$offmsg" >> "$V" <<'PY'
import json, sys
onrc, ondials, onmsg, offrc, offdials, offmsg = sys.argv[1:7]
ok = int(ondials) >= 1 and "switched off" not in onmsg and offrc == "1" and int(offdials) == 0 and "switched off" in offmsg and "output_delegation" in offmsg
print(json.dumps({"cell": "G", "host": "cli", "expected": "on: dials the worker, no refusal; off: exit 1 'switched off', 0 requests",
  "observed": "on: rc=%s dials=%s msg=%r; off: rc=%s dials=%s msg=%r" % (onrc, ondials, onmsg[:80], offrc, offdials, offmsg[:100]), "pass": ok}))
PY
  tail -1 "$V"
}

for rep in $(seq 1 "$REPS"); do
  for cell in $CELLS; do
    if [ "$cell" = G ]; then run_g "$rep"; continue; fi
    for host in $HOSTS; do run_cell "$cell" "$host" "$rep"; done
  done
done
python3 "$HERE/check.py" report "$V" "$OUT" "$WORK/meta.json"
