#!/usr/bin/env bash
# ADR 2026-11-28-hint-first e2e (dev-only; not in task ci): Claude (haiku) and Devin cat a ~4 MB plain log
# with one ERROR in the middle. Claude spills it (original over 30,000 chars) and shows the model only ~2 KB of
# the hook's answer, so the pointer and the error line must be in that head. The model must report the error's
# line number and read-lines around it (the line after the error is only reachable that way).
# Runs inside the klark session KLARK_SESSION (default ctx-optimize0test). Real installer hooks, temp HOME.
# Usage: bash e2e/compress/hint_run.sh      HOSTS=claude bash e2e/compress/hint_run.sh
set -u
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-hint.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
KS=${KLARK_SESSION:-ctx-optimize0test}; HOSTS=${HOSTS:-"claude devin"}
trap 'ctxo_guard_finish $?' EXIT
BIN="$WORK/bin/ctx-optimize"; OUT="$REPO/e2e/results/hint-$(date +%Y-%m-%d)-$$.md"
mkdir -p "$WORK/bin" "$(dirname "$OUT")"
pass=0; fail=0
log() { printf '%s\n' "$*" | tee -a "$OUT"; }
ok() { pass=$((pass+1)); log "- PASS $1"; }
no() { fail=$((fail+1)); log "- FAIL $1"; }
k() { klark --session "$KS" "$@"; }
log "# hint-first e2e $(date -u +%FT%TZ)  commit $(cd "$REPO" && git rev-parse --short HEAD)  work $WORK"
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
FX="$WORK/fx"; mkdir -p "$FX"; (cd "$FX" && git init -q)
python3 - "$FX/app.log" <<'PY'
import sys
n = 45000; e = n // 2 + 7
with open(sys.argv[1], "w") as f:
    for i in range(1, n + 1):
        if i == e: f.write("2026-11-28T00:00:%05d ERROR payment-svc: charge failed for order %d: card_declined (code E4217)\n" % (i, i)); continue
        f.write("2026-11-28T00:00:%05d INFO worker-%d processed batch %d in %dms checksum=%08x ok\n" % (i, i % 13, i, (i * 37) % 900, (i * 2654435761) % 4294967296))
PY
ERR=$((45000 / 2 + 7)); NEXT=$(python3 -c "print('%08x' % ((($ERR+1) * 2654435761) % 4294967296))")
log "fixture: $(wc -c < "$FX/app.log") bytes, ERROR at line $ERR, checksum after it $NEXT"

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
  NP=$(k workspace create --cwd "$FX" --label "hint-$host" --no-focus --env "CTX_OPTIMIZE_STORE=$ST" --env "PATH=$WORK/bin:$PATH" 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
  [ -n "$NP" ] || { no "$host: no pane"; continue; }
  start_agent "$NP" "$host"
  kprompt "$NP" "Use the shell, one command per step, no commentary: 1) cat app.log  The result is replaced by a short preview with an 'Original:' path and a read-lines command. 2) Find the ERROR line in the preview and its line number N. 3) Run ctx-optimize read-lines on that Original with --from N-2 --to N+2. Finally reply exactly: ERRLINE=<N> NEXT=<the checksum value on the line right after the error> then DONE." --wait --timeout 300000
  sleep 2; k agent read "$NP" --lines 200 > "$WORK/$host-screen.txt" 2>/dev/null
  k agent prompt "$NP" /exit >/dev/null 2>&1; sleep 2
  S="$ST/compress.ndjson"
  a=$(grep -l "card_declined" "$ST"/artifacts/*.txt 2>/dev/null | head -1)
  [ -n "$a" ] && ok "$host: 4 MB log compressed (artifact $(basename "$a"))" || no "$host: log not compressed"
  grep -q "ERRLINE=$ERR" "$WORK/$host-screen.txt" && ok "$host: model found the error at line $ERR" || no "$host: error line number not reported"
  grep -q "NEXT=$NEXT" "$WORK/$host-screen.txt" && ok "$host: model read-lines around the error (checksum $NEXT)" || no "$host: read-lines context not reported"
  [ -f "$S" ] && python3 - "$S" >> "$OUT" <<'PY'
import json, sys
print("\n| tool | outcome | reason | bytes in | bytes shown | bytes out | spilled |\n|---|---|---|---|---|---|---|")
for l in open(sys.argv[1]):
    x = json.loads(l)
    if x.get("kind") == "decision": print("| %s | %s | %s | %s | %s | %s | %s |" % (x["tool"], x["outcome"], x.get("reason", ""), x.get("bytes_in", 0), x.get("bytes_shown", 0), x.get("bytes_out", 0), x.get("spilled", False)))
PY
  k workspace close "${NP%%:*}" >/dev/null 2>&1
done
log ""; log "pass=$pass fail=$fail  (results: $OUT)"
[ "$fail" = 0 ]
