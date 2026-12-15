#!/usr/bin/env bash
# ADR 2026-11-28-json-outline-wider e2e (dev-only; not in task ci): Claude (haiku) and Devin curl a local
# python http.server serving a pretty JSON API response and an NDJSON log; the compress hook must hand them
# the outline / NDJSON preview, and the model must read-lines a MIDDLE record it could only reach that way.
# Runs inside the klark session KLARK_SESSION (default ctx-optimize0test). Real installer hooks, temp HOME.
# Usage: bash e2e/compress/json_run.sh      HOSTS=claude bash e2e/compress/json_run.sh
set -u
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-json.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
KS=${KLARK_SESSION:-ctx-optimize0test}; HOSTS=${HOSTS:-"claude devin"}
BIN="$WORK/bin/ctx-optimize"; OUT="$REPO/e2e/results/json-$(date +%Y-%m-%d)-$$.md"
mkdir -p "$WORK/bin" "$(dirname "$OUT")"
pass=0; fail=0
log() { printf '%s\n' "$*" | tee -a "$OUT"; }
ok() { pass=$((pass+1)); log "- PASS $1"; }
no() { fail=$((fail+1)); log "- FAIL $1"; }
k() { klark --session "$KS" "$@"; }
log "# json-outline e2e $(date -u +%FT%TZ)  commit $(cd "$REPO" && git rev-parse --short HEAD)  work $WORK"
(cd "$REPO" && go build -o "$BIN" ./cmd/ctx-optimize) || { log "build failed"; exit 1; }
H="$WORK/home"; X="$WORK/xdg"; mkdir -p "$H" "$X"
ctxo_pin_claude_dir "$H/.claude"
ctxo_run "$WORK/inst" "$H" "$X" "$BIN" install --claude --devin --compress >"$WORK/install.log" 2>&1
sed "s#ctx-optimize hook #$BIN hook #g" "$H/.claude/settings.json" > "$WORK/claude-settings.json"
BIN="$BIN" python3 - "$X/devin/config.json" "$WORK/devin-cfg.json" <<'PY'
import json, os, sys
c = json.loads(open(sys.argv[1]).read().replace("ctx-optimize hook ", os.environ["BIN"] + " hook ")); c["skip_workspace_trust"] = True
json.dump(c, open(sys.argv[2], "w"))
PY
FX="$WORK/fx"; SRV="$WORK/srv"; mkdir -p "$FX" "$SRV"; (cd "$FX" && git init -q)
python3 - "$SRV" <<'PY'
import json, os, sys
d = sys.argv[1]
items = [{"id": i, "name": "item-%d" % i, "owner": {"login": "u%d" % (i % 97)}, "tags": ["a", "b"]} for i in range(6000)]
open(os.path.join(d, "api.json"), "w").write(json.dumps({"total": 6000, "page": {"next": "/v1?page=2"}, "data": items}, indent=2) + "\n")
with open(os.path.join(d, "events.ndjson"), "w") as f:
    for i in range(1, 50001):
        r = {"ts": "2026-11-28T00:00:00Z", "level": "info", "msg": "ok %d tok%x" % (i, (i * 2654435761) % 4294967296), "status": 200}
        if i % 1000 == 0: r.update(level="error", error={"code": "ETIMEDOUT"})
        f.write(json.dumps(r, separators=(",", ":")) + "\n")
PY
PORT=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')
python3 -m http.server "$PORT" --bind 127.0.0.1 --directory "$SRV" >"$WORK/http.log" 2>&1 & HTTP=$!
trap 'ctxo_rc=$?; kill $HTTP 2>/dev/null; ctxo_guard_finish "$ctxo_rc"' EXIT
sleep 1
TOK=$(python3 -c 'print("tok%x" % ((25000 * 2654435761) % 4294967296))')

start_agent() { local P=$1
  if [ "$2" = claude ]; then
    k pane run "$P" "claude --model haiku --setting-sources project --settings $WORK/claude-settings.json --strict-mcp-config --session-id $(uuidgen | tr A-Z a-z)" >/dev/null 2>&1; sleep 5
  else
    for _n in 1 2 3 4 5 6; do _o=$(k agent start a --kind devin --pane "$P" -- --config "$WORK/devin-cfg.json" ${DEVIN_MODEL:+--model "$DEVIN_MODEL"} --permission-mode dangerous 2>&1); echo "$_o" | grep -q '"error"' || break; sleep 3; done  # the fresh pane's shell is not always ready (agent_pane_busy)
  fi
  sleep 3; local i scr
  for i in 1 2 3 4; do
    scr=$(k agent read "$P" --lines 40 2>/dev/null)
    if echo "$scr" | grep -q "Yes, I accept"; then k agent send-keys "$P" Down >/dev/null; sleep 1; k agent send-keys "$P" Enter >/dev/null; sleep 4
    elif echo "$scr" | grep -qi "trust this folder\|trust the files"; then k agent send-keys "$P" Down >/dev/null; sleep 1; k agent send-keys "$P" Enter >/dev/null; sleep 4
    else break; fi
  done
  k agent wait "$P" --until idle --timeout 60000 >/dev/null 2>&1
}
kprompt() { local o i; for i in 1 2 3 4; do o=$(k agent prompt "$@" 2>&1); echo "$o" >> "$WORK/k.log"; echo "$o" | grep -q agent_not_found || return 0; sleep 6; done; }

for host in $HOSTS; do
  log "## $host"
  ST="$WORK/store-$host"; mkdir -p "$ST"; ctxo_cell "$host"; ctxo_store_check "$ST" || continue
  # compression ships dark since v0.18.0: opt this cell's store in (and its measurement rows), or nothing is compressed
  ctxo_run "$ST" "$H" "$X" "$BIN" config input-compress on >"$WORK/optin-$host.log" 2>&1 && ctxo_run "$ST" "$H" "$X" "$BIN" config input-compress audit on >>"$WORK/optin-$host.log" 2>&1 || no "$host: input-compress on/audit on failed: $(head -2 "$WORK/optin-$host.log")"
  NP=$(k workspace create --cwd "$FX" --label "json-$host" --no-focus --env "CTX_OPTIMIZE_STORE=$ST" --env "PATH=$WORK/bin:$PATH" 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
  [ -n "$NP" ] || { no "$host: no pane"; continue; }
  start_agent "$NP" "$host"
  kprompt "$NP" "Use the shell, one command per step, no commentary: 1) curl -s http://127.0.0.1:$PORT/api.json  2) curl -s http://127.0.0.1:$PORT/events.ndjson  Each result is replaced by a preview with an 'Original:' path and a read-lines command. 3) From the api.json preview, run that read-lines command on its Original with --from 40000 --to 40012 and note the first \"name\" value you see. 4) From the events preview, run read-lines on its Original with --from 25000 --to 25000 and note the msg. Finally reply exactly: TOP=<the line of the api.json preview that starts with JSON> NAME=<name> MSG=<msg> then DONE." --wait --timeout 300000
  sleep 2; k agent read "$NP" --lines 200 > "$WORK/$host-screen.txt" 2>/dev/null
  k agent prompt "$NP" /exit >/dev/null 2>&1; sleep 2
  S="$ST/compress.ndjson"
  a=$(grep -l '"total": 6000' "$ST"/artifacts/*.txt 2>/dev/null | head -1); e=$(grep -l "$TOK" "$ST"/artifacts/*.txt 2>/dev/null | head -1)
  [ -n "$a" ] && ok "$host: api.json result compressed (artifact $(basename "$a"))" || no "$host: api.json not compressed"
  [ -n "$e" ] && ok "$host: events.ndjson result compressed (artifact $(basename "$e"))" || no "$host: ndjson not compressed"
  grep -q "JSON object, 3 keys" "$WORK/$host-screen.txt" && ok "$host: model saw the JSON outline header" || no "$host: outline header not reported"
  grep -q "$TOK" "$WORK/$host-screen.txt" && ok "$host: model read-lines the middle NDJSON record ($TOK)" || no "$host: middle record token not reported"
  grep -Eq 'item-(1[0-9]{3}|[2-5][0-9]{3})' "$WORK/$host-screen.txt" && ok "$host: model read-lines the middle of the pretty JSON ($(grep -Eo 'item-[0-9]+' "$WORK/$host-screen.txt" | tail -1))" || no "$host: middle pretty name not reported"
  [ -f "$S" ] && python3 - "$S" >> "$OUT" <<'PY'
import json, sys
print("\n| tool | outcome | reason | bytes in | bytes out |\n|---|---|---|---|---|")
for l in open(sys.argv[1]):
    x = json.loads(l)
    if x.get("kind") == "decision": print("| %s | %s | %s | %s | %s |" % (x["tool"], x["outcome"], x.get("reason", ""), x.get("bytes_in", 0), x.get("bytes_out", 0)))
PY
  k workspace close "${NP%%:*}" >/dev/null 2>&1
done
log ""; log "pass=$pass fail=$fail  (results: $OUT)"
[ "$fail" = 0 ]
