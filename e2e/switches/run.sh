#!/usr/bin/env bash
# Config-switch e2e (ADR 2026-11-29-switches-default-off; dev-only, not in task ci): REAL Claude Code (haiku) and REAL
# Devin (free model) sessions behave differently as the compression switches move. Same harness style as e2e/compress and
# e2e/images: one throwaway klark workspace per cell inside KLARK_SESSION (default ctx-optimize0test), temp HOME/XDG so
# the real ~/.claude*, ~/.config/devin and ~/ctxoptimize are never written, a temp CTX_OPTIMIZE_STORE and repo per cell.
# Assertions read files (transcript jsonl / sessions.db, compress.ndjson, the artifact dir) via e2e/switches/check.py,
# never what the model said. Everything ships OFF: nothing set = pass-through (reason "disabled").
# Cells (hooks pre-installed by install --compress, then switches set with the config verb):
#   A nothing set (dark default)   ON config input-compress on   B text on only   C image on only
#   D input-compress on + all off (all off wins)   E1 global all off / project all on   E2 global all on / project all off
#   E3 project input-compress on only   F flip text off/on mid-session   G delegate (default off, then on, then off)
#   U text on with audit at its default (off): the seq result IS compressed (marker, artifact) and compress.ndjson gets NO row
#   T project tuning: global on, project lines/bytes raised -> the 20000-line result passes through (not "disabled")
#   S1 global input-compress on / project input-compress off (project off wins)   S2 global off (explicit) / project on (project on wins)  [ADR 2026-12-06-config-scope]
#   H the ONE-COMMAND path (Claude with CLAUDE_CONFIG_DIR set to a temp dir) on a fresh host: H1 nothing installed -> untouched; config input-compress on installs hooks
#     (one command) -> H2 compressed + image shrunk; config input-compress off -> H3 passes through, reason disabled.
# Each cell runs REPS times (default 2); passes once + fails once = FLAKY = failure.
# Usage: bash e2e/switches/run.sh              (all)   HOSTS=claude CELLS="A ON" REPS=1 bash e2e/switches/run.sh
set -u
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
export PYTHONDONTWRITEBYTECODE=1
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-sw.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
KS=${KLARK_SESSION:-ctx-optimize0test}; HOSTS=${HOSTS:-"claude devin"}; CELLS=${CELLS:-"A ON B C D E1 E2 E3 T F G H U S1 S2"}; REPS=${REPS:-2}
BIN="$WORK/bin/ctx-optimize"; DATE=$(date +%Y-%m-%d); OUT="$REPO/e2e/results/$DATE-switches.md"; V="$WORK/verdicts.ndjson"; : > "$V"
mkdir -p "$WORK/bin" "$(dirname "$OUT")"
k() { klark --session "$KS" "$@"; }
log() { printf '%s\n' "$*"; }
WSLIST=""; LPID=""
trap 'ctxo_rc=$?; for w in $WSLIST; do k workspace close "$w" >/dev/null 2>&1; done; [ -n "$LPID" ] && kill "$LPID" 2>/dev/null; ctxo_guard_finish "$ctxo_rc"' EXIT

(cd "$REPO" && go build -o "$BIN" ./cmd/ctx-optimize && go build -o "$WORK/bin/ctx-optimize-adapters" ./cmd/ctx-optimize-adapters) || { log "build failed"; exit 1; }
H="$WORK/home"; X="$WORK/xdg"; mkdir -p "$H" "$X"
ctxo_pin_claude_dir "$H/.claude"
ctxo_run "$WORK/inst" "$H" "$X" "$BIN" install --claude --devin --compress --yes >"$WORK/install.log" 2>&1 || { log "install failed"; cat "$WORK/install.log"; exit 1; }
# the pane's shell rc puts an installed ctx-optimize ahead of PATH: pin the hooks to the binary built here
pin_hooks() { # $1 home $2 xdg $3 out-claude-settings $4 out-devin-cfg [$5 claude settings source]
  sed "s#ctx-optimize hook #$BIN hook #g" "${5:-$1/.claude/settings.json}" > "$3"
  python3 - "$2/devin/config.json" "$4" "$BIN" <<'PY'
import json, sys
c = json.loads(open(sys.argv[1]).read().replace("ctx-optimize hook ", sys.argv[3] + " hook ")); c["skip_workspace_trust"] = True
json.dump(c, open(sys.argv[2], "w"))
PY
  grep -q "$BIN hook" "$3" "$4"
}
pin_hooks "$H" "$X" "$WORK/claude-settings.json" "$WORK/devin-cfg.json" || { log "hook pinning failed"; exit 1; }
cfg() { # $1 dir $2 store $3 home $4 xdg ; rest = config args
  (cd "$1" && ctxo_run "$2" "$3" "$4" "$BIN" config "${@:5}")
}
CLAUDE_V=$(claude --version 2>/dev/null | head -1); DEVIN_V=$(devin --version 2>/dev/null | head -1); KLARK_V=$(klark --version 2>/dev/null | head -1)
python3 - "$WORK/meta.json" "$DATE" "$(cd "$REPO" && git rev-parse --short HEAD)" "$CLAUDE_V" "$DEVIN_V" "$KLARK_V" <<'PY'
import json, sys
json.dump(dict(zip(["date", "commit", "claude", "devin", "klark"], sys.argv[2:])), open(sys.argv[1], "w"))
PY
log "work $WORK  claude=$CLAUDE_V devin=$DEVIN_V"

start_agent() { # $1 pane $2 host $3 session-id | devin config copy  $4 claude settings
  local P=$1
  if [ "$2" = claude ]; then k pane run "$P" "claude --model haiku --setting-sources project --settings $4 --session-id $3" >/dev/null 2>&1; sleep 5
  else
    local n o  # the fresh pane's shell is not always ready: agent_pane_busy until it is
    for n in 1 2 3 4 5 6; do o=$(k agent start a --kind devin --pane "$P" -- --config "$3" --model "${DEVIN_MODEL:-swe-2-flash-medium}" --permission-mode dangerous 2>&1); echo "$o" | grep -q '"error"' || break; sleep 3; done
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

# The measurement rows (compress.ndjson) are OFF by default since v0.18.1, so every cell that asserts rows turns audit on first.
AUD="input-compress audit on"
# cell -> "<global config commands ;-separated>|<project config commands>"
cell_conf() { case $1 in
  A) echo "$AUD|";; ON|F) echo "input-compress on;$AUD|";; B) echo "input-compress text on;$AUD|";; C) echo "input-compress image on;$AUD|";;
  D) echo "input-compress on;all off;$AUD|";; E1) echo "all off;$AUD|all on";; E2) echo "all on;$AUD|all off";; E3) echo "$AUD|input-compress on";;
  T) echo "input-compress on;$AUD|input-compress lines 30000;input-compress bytes 500000";;
  U) echo "input-compress text on|";;
  S1) echo "input-compress on;$AUD|input-compress off";; S2) echo "input-compress off;$AUD|input-compress on";; esac; }

P_STEPS() { # $1 repo dir
  echo "Do these three steps in order, no commentary. 1) Run exactly this one shell command, once, no pipes or edits: seq 1 20000   2) Use your read tool to read the whole file $1/big.txt   3) Use your read tool on the image $1/img.png and tell me the text in it. Then reply only DONE."
}

mkfix() { # $1 dir
  mkdir -p "$1"; (cd "$1" && git init -q)
  python3 - "$1/big.txt" <<'PY'
import sys
open(sys.argv[1], "w").write("".join("READROW-%d some text in the read fixture padding padding padding\n" % i for i in range(1, 601)))
PY
  magick -size 1920x1080 xc:white -fill black -font /System/Library/Fonts/Supplemental/Arial.ttf -pointsize 150 -gravity center -annotate 0 "IMG-$RANDOM" "$1/img.png"
}

# one agent session: $1 name $2 cell $3 host $4 store $5 dir $6 claude-settings $7 devin-cfg $8 mode (steps|flip) $9 (flip) host home $10 xdg
run_phase() {
  local name=$1 cell=$2 host=$3 ST=$4 DIR=$5 CS=$6 DC=$7 mode=${8:-steps} HH=${9:-} HX=${10:-} sid cfgf key NP
  ctxo_cell "$name"; ctxo_store_check "$ST" || return
  sid=$(uuidgen | tr A-Z a-z); cfgf="$WORK/devin-cfg-$name.json"; cp "$DC" "$cfgf"
  key=$sid; [ "$host" = devin ] && key=$DIR
  NP=$(k workspace create --cwd "$DIR" --label "sw-$name" --no-focus --env "CTX_OPTIMIZE_STORE=$ST" --env "PATH=$WORK/bin:$PATH" 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
  [ -n "$NP" ] || { log "no pane for $name"; return; }
  WSLIST="$WSLIST ${NP%%:*}"
  if [ "$host" = claude ]; then start_agent "$NP" claude "$sid" "$CS"; else start_agent "$NP" devin "$cfgf"; fi
  if [ "$mode" = flip ]; then
    local one="Run exactly this one shell command, once, no pipes or edits: seq 1 20000   Then reply only DONE." n0 i
    shell_rows_n() { grep -cE '"tool":"(Bash|exec)"' "$ST/compress.ndjson" 2>/dev/null || true; }
    # --wait can return before the tool ran, so each step waits for ITS hook row on disk before the switch is flipped
    step() { n0=$(shell_rows_n); n0=${n0:-0}; kprompt "$NP" "$one" --wait --timeout 180000
      for i in $(seq 1 90); do [ "$(shell_rows_n)" -gt "$n0" ] && break; sleep 2; done
      k agent wait "$NP" --until idle --timeout 60000 >/dev/null 2>&1; sleep 3; }
    step
    cfg "$DIR" "$ST" "$HH" "$HX" input-compress text off >/dev/null   # flipped from outside the session
    step
    cfg "$DIR" "$ST" "$HH" "$HX" input-compress text on >/dev/null
    step
  else
    kprompt "$NP" "$(P_STEPS "$DIR")" --wait --timeout 240000; sleep 3
  fi
  k agent prompt "$NP" /exit >/dev/null 2>&1; sleep 2
  python3 "$HERE/check.py" observe "$host" "$key" "$ST" "$DIR" > "$WORK/obs-$name.json" 2>"$WORK/obs-$name.err" || { log "observe failed $name: $(tail -2 "$WORK/obs-$name.err")"; echo '{"calls":[],"rows":[],"artifacts":0,"image_edges":[]}' > "$WORK/obs-$name.json"; }
  python3 "$HERE/check.py" eval "$cell" "$host" "$WORK/obs-$name.json" | tee -a "$V"
  k workspace close "${NP%%:*}" >/dev/null 2>&1
}

run_cell() { # cell host rep
  local cell=$1 host=$2 rep=$3 name="$1-$2-$3" conf g p kv
  local ST="$WORK/store-$name" DIR="$WORK/repo-$name"
  ctxo_cell "$name"; mkdir -p "$ST"; mkfix "$DIR"
  conf=$(cell_conf "$cell"); g=${conf%%|*}; p=${conf##*|}
  local IFS_OLD=$IFS; IFS=';'
  for kv in $g; do IFS=$IFS_OLD; cfg "$DIR" "$ST" "$H" "$X" $kv >/dev/null || { log "config failed: $kv"; return; }; IFS=';'; done
  for kv in $p; do IFS=$IFS_OLD; cfg "$DIR" "$ST" "$H" "$X" $kv --project >/dev/null || { log "project config failed: $kv"; return; }; IFS=';'; done
  IFS=$IFS_OLD
  if [ "$cell" = F ]; then run_phase "$name" F "$host" "$ST" "$DIR" "$WORK/claude-settings.json" "$WORK/devin-cfg.json" flip "$H" "$X"
  else run_phase "$name" "$cell" "$host" "$ST" "$DIR" "$WORK/claude-settings.json" "$WORK/devin-cfg.json"; fi
}

# H: the one-command path on a FRESH temp host (own HOME/XDG, nothing installed)
run_h() { # host rep
  local host=$1 rep=$2 n="H-$1-$2" HH HX ST DIR out CCD
  ctxo_cell "$n"; HH="$WORK/h-home-$n"; HX="$WORK/h-xdg-$n"; ST="$WORK/store-$n"; DIR="$WORK/repo-$n"
  CCD="$HH/claude-cfg"; mkdir -p "$HH/.claude" "$CCD" "$HX/devin" "$ST"; mkfix "$DIR"
  cfg "$DIR" "$ST" "$HH" "$HX" input-compress audit on >/dev/null
  echo '{}' > "$HH/.claude/settings.json"; echo '{}' > "$CCD/settings.json"; echo '{"skip_workspace_trust": true}' > "$HX/devin/config.json"
  echo '{}' > "$WORK/h-empty-$n.json"; echo '{"skip_workspace_trust": true}' > "$WORK/h-empty-dev-$n.json"
  run_phase "$n-1" H1 "$host" "$ST" "$DIR" "$WORK/h-empty-$n.json" "$WORK/h-empty-dev-$n.json"
  # Claude runs here with CLAUDE_CONFIG_DIR set: the hooks must land in $CCD/settings.json and HOME/.claude stays untouched
  out=$(CLAUDE_CONFIG_DIR="$CCD" cfg "$DIR" "$ST" "$HH" "$HX" input-compress on 2>&1)
  if grep -q "hook post-tool" "$HH/.claude/settings.json" || ! grep -q "hook post-tool" "$CCD/settings.json" || ! grep -q "hook post-tool" "$HX/devin/config.json"; then
    printf '%s\n' "{\"cell\": \"H2\", \"host\": \"$host\", \"expected\": \"one config command installs the hooks\", \"observed\": \"hooks not in CLAUDE_CONFIG_DIR/settings.json (or HOME/.claude was touched) after config input-compress on\", \"pass\": false}" >> "$V"; return
  fi
  pin_hooks "$HH" "$HX" "$WORK/h-cs2-$n.json" "$WORK/h-dc2-$n.json" "$CCD/settings.json" || { log "pin failed $n"; return; }
  rm -rf "$ST/artifacts" "$ST/compress.ndjson"; mkfix "$WORK/repo-$n-2"
  run_phase "$n-2" H2 "$host" "$ST" "$WORK/repo-$n-2" "$WORK/h-cs2-$n.json" "$WORK/h-dc2-$n.json"
  cfg "$DIR" "$ST" "$HH" "$HX" input-compress off >/dev/null
  rm -rf "$ST/artifacts" "$ST/compress.ndjson"; mkfix "$WORK/repo-$n-3"
  run_phase "$n-3" H3 "$host" "$ST" "$WORK/repo-$n-3" "$WORK/h-cs2-$n.json" "$WORK/h-dc2-$n.json"
}

# G: output_delegation. A local listener counts every request; the worker names it, so "dialed" is observable.
run_g() { # rep
  local rep=$1 ST="$WORK/store-G-$1" DIR="$WORK/repo-G-$1" PORT cnt="$WORK/g-count-$1"
  ctxo_cell "G-$1"; mkdir -p "$ST" "$DIR"; (cd "$DIR" && git init -q); echo "say hi" > "$DIR/task.md"; : > "$cnt"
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
  local defmsg defrc defdials onmsg onrc ondials offmsg offrc offdials
  defmsg=$(cd "$DIR" && ctxo_store_run "$ST" env PATH="$WORK/bin:$PATH" "$BIN" delegate run --task-file task.md --workspace . 2>&1); defrc=$?
  defdials=$(wc -l < "$cnt" | tr -d ' ')
  (cd "$DIR" && ctxo_run "$ST" "$H" "$X" "$BIN" config output_delegation on >/dev/null)
  onmsg=$(cd "$DIR" && ctxo_store_run "$ST" env PATH="$WORK/bin:$PATH" "$BIN" delegate run --task-file task.md --workspace . 2>&1); onrc=$?
  ondials=$(wc -l < "$cnt" | tr -d ' ')
  (cd "$DIR" && ctxo_run "$ST" "$H" "$X" "$BIN" config output_delegation off >/dev/null)
  : > "$cnt"
  offmsg=$(cd "$DIR" && ctxo_store_run "$ST" env PATH="$WORK/bin:$PATH" "$BIN" delegate run --task-file task.md --workspace . 2>&1); offrc=$?
  offdials=$(wc -l < "$cnt" | tr -d ' ')
  kill "$LPID" 2>/dev/null; LPID=""
  python3 - "$defrc" "$defdials" "$defmsg" "$onrc" "$ondials" "$onmsg" "$offrc" "$offdials" "$offmsg" >> "$V" <<'PY'
import json, sys
defrc, defdials, defmsg, onrc, ondials, onmsg, offrc, offdials, offmsg = sys.argv[1:10]
ok = (defrc == "1" and int(defdials) == 0 and "output_delegation" in defmsg and " off" in defmsg
      and int(ondials) >= 1 and "is off" not in onmsg and "switched off" not in onmsg
      and offrc == "1" and int(offdials) == 0 and "switched off" in offmsg and "output_delegation" in offmsg)
print(json.dumps({"cell": "G", "host": "cli", "expected": "nothing set: exit 1, 0 requests; on: dials the worker; explicit off: exit 1 'switched off', 0 requests",
  "observed": "default: rc=%s dials=%s; on: rc=%s dials=%s; off: rc=%s dials=%s msg=%r" % (defrc, defdials, onrc, ondials, offrc, offdials, offmsg[:100]), "pass": ok}))
PY
  tail -1 "$V"
}

for rep in $(seq 1 "$REPS"); do
  for cell in $CELLS; do
    if [ "$cell" = G ]; then run_g "$rep"; continue; fi
    for host in $HOSTS; do
      if [ "$cell" = H ]; then run_h "$host" "$rep"; else run_cell "$cell" "$host" "$rep"; fi
    done
  done
done
python3 "$HERE/check.py" report "$V" "$OUT" "$WORK/meta.json"
