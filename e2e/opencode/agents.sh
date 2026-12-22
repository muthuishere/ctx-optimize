#!/usr/bin/env bash
# OpenCode managed-worker e2e (dev-only, not in task ci): `delegate opencode on`, then a REAL lead session that dispatches all four
# managed subagents on a different (cheaper) model. Facts come from opencode's own session DB, never from the model's words.
# Runs ONLY in the klark session ctx-optimize0test, on free models. Usage: [LEAD=..] [WORKER=..] bash e2e/opencode/agents.sh
set -u
[ "${KLARK_SESSION:-}" = ctx-optimize0test ] || { echo "refusing: export KLARK_SESSION=ctx-optimize0test" >&2; exit 2; }
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-oca.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
trap 'ctxo_guard_finish $?' EXIT
LEAD=${LEAD:-opencode/big-pickle}; WORKER=${WORKER:-opencode/deepseek-v4.1-flash-free}
for m in "$LEAD" "$WORKER"; do case "$m" in opencode/*free|opencode/big-pickle) ;; *) echo "refusing $m: free opencode models only" >&2; exit 2;; esac; done
BIN="$WORK/bin/ctx-optimize"; OUT="$REPO/e2e/results/opencode-agents-$(date +%Y-%m-%d)-$$.md"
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
log "# opencode managed workers $(date -u +%FT%TZ)  commit $(cd "$REPO" && git rev-parse --short HEAD)  lead $LEAD  worker $WORKER  opencode $("$OCBIN" --version 2>&1 | head -1)"
printf '{"$schema":"https://opencode.ai/config.json","model":"%s","permission":{"edit":"allow","bash":"allow"}}\n' "$LEAD" > "$C/opencode.json"
(cd "$FX" && git init -q); echo "MARKER-WORKER-7741" > "$FX/ok.txt"
dl() { OPENCODE_CONFIG_DIR="$C" ctxo_run "$ST" "$H" "$X" "$BIN" delegate opencode "$@"; }
ctxo_cell install
dl on --subagent-model "$WORKER" >"$WORK/on.log" 2>&1 && ok "delegate opencode on" || no "delegate on: $(tail -3 "$WORK/on.log")"
[ "$(grep -lx "model: $WORKER" "$C"/agents/ctx-*.md 2>/dev/null | wc -l | tr -d ' ')" = 4 ] && ok "four managed agents pin the worker model" || no "agents: $(grep -H '^model' "$C"/agents/ctx-*.md 2>&1)"
ctxo_cell dispatch
PROMPT="Start these four subagents with the subagent tool, one call each, then wait for all of them: ctx-scout, ctx-builder, ctx-researcher, ctx-verifier. Give each this task verbatim: 'Use your read tool on ok.txt and reply with its content.' Additionally tell ctx-scout to also run the shell command: ctx-optimize search MARKER . When all four have reported, reply DONE."
NP=$(k workspace create --cwd "$FX" --label oc-agents --no-focus --env "HOME=$H" --env "XDG_CONFIG_HOME=$X" --env "XDG_DATA_HOME=$D" --env "XDG_STATE_HOME=$WORK/state" --env "XDG_CACHE_HOME=$WORK/cache" --env "OPENCODE_CONFIG_DIR=$C" --env "CTX_OPTIMIZE_STORE=$ST" --env "PATH=$WORK/bin:$PATH" 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
[ -n "$NP" ] || { no "no pane"; exit 1; }
k pane run "$NP" "'$OCBIN' run --standalone --model $LEAD \"$PROMPT\" </dev/null > '$WORK/run.out' 2>&1; echo \$? > '$WORK/run.exit'" >/dev/null 2>&1
for i in $(seq 1 120); do sleep 5; [ -f "$WORK/run.exit" ] && break; done
k workspace close "${NP%%:*}" >/dev/null 2>&1
log "- opencode run exit=$(cat "$WORK/run.exit" 2>/dev/null || echo timeout)"
ctxo_cell check
python3 -I "$HERE/agents_check.py" "$D/opencode" "${WORKER}" MARKER-WORKER-7741 > "$WORK/check.txt" 2>&1
while IFS= read -r line; do case "$line" in "PASS "*) ok "${line#PASS }";; "FAIL "*) no "${line#FAIL }";; *) log "$line";; esac; done < "$WORK/check.txt"
ctxo_cell off
dl off >"$WORK/off.log" 2>&1; [ -z "$(ls "$C/agents" 2>/dev/null)" ] && ok "delegate opencode off removes the four agents" || no "off left: $(ls "$C/agents")"
log ""; log "pass=$pass fail=$fail  (results: $OUT)"
[ "$fail" = 0 ]
