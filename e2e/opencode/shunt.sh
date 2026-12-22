#!/usr/bin/env bash
# OpenCode large-read gate e2e (dev-only, not in task ci): REAL sessions against the REAL installed plugin and ctx-scout agent.
# Facts come from opencode's own session DB and compress.ndjson, never from the model's words.
# Runs ONLY in the klark session ctx-optimize0test, on free models. Usage: [LEAD=..] [WORKER=..] bash e2e/opencode/shunt.sh
set -u
[ "${KLARK_SESSION:-}" = ctx-optimize0test ] || { echo "refusing: export KLARK_SESSION=ctx-optimize0test" >&2; exit 2; }
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-ocs.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
trap 'ctxo_guard_finish $?' EXIT
LEAD=${LEAD:-opencode/big-pickle}; WORKER=${WORKER:-opencode/deepseek-v4.1-flash-free}
for m in "$LEAD" "$WORKER"; do case "$m" in opencode/*free|opencode/big-pickle) ;; *) echo "refusing $m: free opencode models only" >&2; exit 2;; esac; done
BIN="$WORK/bin/ctx-optimize"; OUT="$REPO/e2e/results/opencode-shunt-$(date +%Y-%m-%d)-$$.md"
H="$WORK/home"; X="$WORK/xdg"; D="$WORK/data"; C="$WORK/oc"; ST="$WORK/store"; FX="$WORK/fx"
mkdir -p "$WORK/bin" "$H" "$X" "$D" "$C" "$ST" "$FX" "$WORK/state" "$WORK/cache" "$(dirname "$OUT")"
pass=0; fail=0
log() { printf '%s\n' "$*" | tee -a "$OUT"; }
ok() { pass=$((pass+1)); log "- PASS $1"; }
no() { fail=$((fail+1)); log "- FAIL $1"; }
k() { klark --session "$KLARK_SESSION" "$@"; }
OCBIN=$(command -v opencode)
k workspace list >"$WORK/ws.json" 2>&1 || { log "BLOCKED: klark session not running"; exit 3; }
(cd "$REPO" && go build -o "$BIN" ./cmd/ctx-optimize) || { log "build failed"; exit 1; }
ctxo_pin_claude_dir "$H/.claude"
log "# opencode large-read gate $(date -u +%FT%TZ)  commit $(cd "$REPO" && git rev-parse --short HEAD)  lead $LEAD  worker $WORKER  opencode $("$OCBIN" --version 2>&1 | head -1)"
printf '{"$schema":"https://opencode.ai/config.json","model":"%s","permission":{"edit":"allow","bash":"allow"}}\n' "$LEAD" > "$C/opencode.json"
(cd "$FX" && git init -q); python3 -c 'import sys; open(sys.argv[1],"w").write("".join("ROW-%d marker-%d some padding text in the fixture\n" % (i, i*7) for i in range(1, 901)))' "$FX/big.txt"
dl() { OPENCODE_CONFIG_DIR="$C" ctxo_run "$ST" "$H" "$X" "$BIN" delegate opencode "$@"; }
oc() { OPENCODE_CONFIG_DIR="$C" ctxo_run "$ST" "$H" "$X" "$BIN" "$@"; }
ctxo_cell install
oc delegate opencode on --subagent-model "$WORKER" >"$WORK/on.log" 2>&1 && ok "delegate opencode on" || no "delegate on: $(tail -3 "$WORK/on.log")"
oc config shunt on >"$WORK/shunt.log" 2>&1 && [ -f "$C/plugins/ctx-optimize.js" ] && ok "config shunt on installed the plugin" || no "shunt on: $(tail -3 "$WORK/shunt.log")"
oc config input-compress audit on >>"$WORK/shunt.log" 2>&1
session() { # label prompt
  local lab="$1" prm="$2" np
  rm -rf "$D"; mkdir -p "$D"
  np=$(k workspace create --cwd "$FX" --label "oc-shunt-$lab" --no-focus --env "HOME=$H" --env "XDG_CONFIG_HOME=$X" --env "XDG_DATA_HOME=$D" --env "XDG_STATE_HOME=$WORK/state" --env "XDG_CACHE_HOME=$WORK/cache" --env "OPENCODE_CONFIG_DIR=$C" --env "CTX_OPTIMIZE_STORE=$ST" --env "CTX_OPTIMIZE_BIN=$BIN" --env "PATH=$WORK/bin:$PATH" 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
  [ -n "$np" ] || { no "$lab: no pane"; return 1; }
  k pane run "$np" "'$OCBIN' run --standalone --model $LEAD \"$prm\" </dev/null > '$WORK/$lab.out' 2>&1; echo \$? > '$WORK/$lab.exit'" >/dev/null 2>&1
  for i in $(seq 1 120); do sleep 5; [ -f "$WORK/$lab.exit" ] && break; done
  k workspace close "${np%%:*}" >/dev/null 2>&1
  log "- $lab: opencode run exit=$(cat "$WORK/$lab.exit" 2>/dev/null || echo timeout)"
}
check() { while IFS= read -r line; do case "$line" in "PASS "*) ok "$1: ${line#PASS }";; "FAIL "*) no "$1: ${line#FAIL }";; *) log "$line";; esac; done < <(python3 -I "$HERE/shunt_check.py" "$D/opencode" "$1" "$ST/compress.ndjson" 2>&1); }
WHOLE="Use your read tool on big.txt with no offset and no limit."
ctxo_cell gate; : > "$ST/compress.ndjson"
session gate "$WHOLE If the call is refused, do what the refusal says: start the ctx-scout subagent with the subagent tool and this task: 'Use your read tool on big.txt with no offset and no limit, then reply with line 777 verbatim.' Wait for it, then reply with that line. After that use your read tool on big.txt with offset 10 and limit 5."
check gate
ctxo_cell shell; : > "$ST/compress.ndjson"
session shell "Run the shell command: cat big.txt . If it is refused, do not retry it; reply DONE."
check shell
ctxo_cell workdir; : > "$ST/compress.ndjson"; mkdir -p "$FX/sub"
session workdir "Use the shell tool once with its workdir parameter set to sub and the command: cat ../big.txt . If it is refused, do not retry it; reply DONE."
check workdir
ctxo_cell noworker; : > "$ST/compress.ndjson"; mv "$C/agents" "$C/agents.off"
session noworker "$WHOLE Then reply DONE."
check noworker
mv "$C/agents.off" "$C/agents"
ctxo_cell off; : > "$ST/compress.ndjson"
oc config shunt off >>"$WORK/shunt.log" 2>&1
session off "$WHOLE Then reply DONE."
check off
log ""; log "pass=$pass fail=$fail  (results: $OUT)"
[ "$fail" = 0 ]
