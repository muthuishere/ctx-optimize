#!/usr/bin/env bash
# Token-savings runner, OpenCode host (dev-only; not in task ci). Same five tasks, prompts, fixtures and correctness checks as run.sh
# (shared through tasks.sh), same OFF/ON arms, one free OpenCode model.
#   arm OFF: OpenCode with no ctx-optimize: no plugin, no skill, no store, no instruction block, no graph
#   arm ON : the binary built from OCW (default: this checkout; pass a worktree that has the OpenCode installer), installed for real
#            (install --opencode --claude --compress --instructions; config input-compress on + image on + audit on) into a throwaway
#            HOME / XDG / OPENCODE_CONFIG_DIR, "up" run on the task repo, the global rule copied into the repo's AGENTS.md
# Tokens come from OpenCode's own SQLite session store (measure_oc.py), prompt = input + cache write + cache read.
# ISOLATION (research finding G4): the owner's real "opencode serve --service" holds 127.0.0.1:49374. Every opencode started here runs with
# --standalone, a private HOME and four private XDG dirs per cell. The PID (and start time) listening on :49374 is recorded before and after
# EVERY cell and the run fails if it changed. Runs ONLY in the klark session ctx-optimize0test.
# Usage: KLARK_SESSION=ctx-optimize0test OCW=<worktree with the OpenCode installer> MODEL=opencode/deepseek-v4.1-flash-free bash e2e/savings/run_opencode.sh
#        REPS=1 TASKS="noisy edit" ... RUN_TAG=...
set -u
[ "${KLARK_SESSION:-}" = ctx-optimize0test ] || { echo "refusing: export KLARK_SESSION=ctx-optimize0test (real-host tests run only there)" >&2; exit 2; }
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
OCW=${OCW:-$REPO}
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-savoc.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
KS=$KLARK_SESSION; REPS=${REPS:-3}; TASKS=${TASKS:-"noisy nav log image edit"}
GIN=${GIN:-$HOME/ctx-bench-arena/multilang/corpora/go-gin}
trap 'ctxo_guard_finish $?' EXIT
OUTDIR="$REPO/e2e/results"; mkdir -p "$OUTDIR" "$WORK/ws"
TAG=${RUN_TAG:-oc-$(date +%Y-%m-%d)-$$}
RES="$OUTDIR/savings-$TAG.tsv"; LOGF="$OUTDIR/savings-$TAG.log"; : > "$RES"
log() { printf '%s\n' "$*" | tee -a "$LOGF"; }
k() { klark --session "$KS" "$@"; }
OCBIN=$(command -v opencode) || { echo "opencode not on PATH"; exit 3; }
OC_SVC_PORT=${OC_SVC_PORT:-49374}
oc_svc() { local p; p=$(lsof -nP -iTCP:"$OC_SVC_PORT" -sTCP:LISTEN -t 2>/dev/null | head -1); [ -n "$p" ] && echo "pid=$p start=$(ps -o lstart= -p "$p" 2>/dev/null | tr -s ' ')" || echo "none"; }
SVC_BEFORE=$(oc_svc)
MODEL=${MODEL:-}
[ -n "$MODEL" ] || { echo "set MODEL (a free model that answers: opencode models --standalone | grep -i free)"; exit 3; }
log "# savings run (OpenCode) $TAG  runner $(cd "$REPO" && git rev-parse --short HEAD)  ON binary from $OCW @ $(cd "$OCW" && git rev-parse --short HEAD)  work $WORK"
log "uptime: $(uptime | sed 's/^ *//')"
log "opencode $("$OCBIN" --version 2>&1 | head -1) · model=$MODEL reps=$REPS tasks=$TASKS"
log "owner's opencode service on :$OC_SVC_PORT before: $SVC_BEFORE"
log "gin corpus: $GIN @ $(cd "$GIN" && git rev-parse HEAD 2>/dev/null)"

# ---- the ON machine (real installer, throwaway HOME/XDG/CLAUDE_CONFIG_DIR/OPENCODE_CONFIG_DIR) ----
IH="$WORK/on/home"; IX="$WORK/on/xdg"; ST0="$WORK/on/store"; IC="$WORK/on/occfg"; B="$WORK/on/bin/ctx-optimize"
mkdir -p "$WORK/on/bin" "$IH" "$IX" "$ST0" "$IC"
(cd "$OCW" && go build -o "$B" ./cmd/ctx-optimize) || { log "go build failed"; exit 1; }
ctxo_pin_claude_dir "$WORK/on/ccd"; ctxo_cell setup
OPENCODE_CONFIG_DIR="$IC" ctxo_run "$ST0" "$IH" "$IX" "$B" install --opencode --claude --compress --instructions --yes >"$WORK/on/install.log" 2>&1
for c in "input-compress on" "input-compress image on" "input-compress audit on"; do OPENCODE_CONFIG_DIR="$IC" ctxo_run "$ST0" "$IH" "$IX" "$B" config $c >>"$WORK/on/install.log" 2>&1; done
if grep -q "ctx-optimize:managed:opencode-plugin" "$IC/plugins/ctx-optimize.js" 2>/dev/null; then
  log "- ON: plugin installed ($IC/plugins/ctx-optimize.js); skill in the temp HOME; config: $(OPENCODE_CONFIG_DIR="$IC" ctxo_run "$ST0" "$IH" "$IX" "$B" config 2>&1 | grep -E 'input-compress (text|image|audit)' | tr '\n' ';')"
else log "- ON: PLUGIN SETUP FAILED: $(head -5 "$WORK/on/install.log")"; exit 1; fi
GLOBAL_RULE="$IH/.claude/CLAUDE.md"; [ -f "$GLOBAL_RULE" ] && log "- ON: global rule found ($(wc -c < "$GLOBAL_RULE") bytes), copied into each ON repo's AGENTS.md" || log "- ON: no global rule file produced by the installer (only the repo pointer from up is used)"

# ---- fixtures ----
mkdir -p "$WORK/fx"
python3 "$HERE/gen_log.py" "$WORK/fx/app.log" "$WORK/fx/log.expected" || { log "gen_log failed"; exit 1; }
bash "$HERE/mkimage.sh" "$WORK/fx/screen.png" || { log "mkimage failed"; exit 1; }
. "$HERE/tasks.sh"

one_cell() { # arm task rep
  local arm=$1 task=$2 rep=$3 model=opencode
  local ws="$WORK/ws/$arm-$task-$rep" cell="$WORK/cell/$arm-$task-$rep"
  local H="$cell/home" X="$cell/xdg" D="$cell/data" XS="$cell/xs" XC="$cell/xc" C="$cell/occfg" ST="$cell/store" tag="SAV-oc-$arm-$task-$rep-$$"
  mkdir -p "$ws" "$H" "$X" "$D/opencode" "$XS" "$XC" "$C" "$ST"; prep_ws "$task" "$ws"
  ctxo_cell "opencode/$arm/$task/$rep"
  # the same opencode.json in both arms: model + permissions only
  local PROV=""
  case "$MODEL" in ollama/*) # a local model: declare the provider explicitly (the isolated config has no auto-discovery)
    PROV=$(printf ',"provider":{"ollama":{"npm":"@ai-sdk/openai-compatible","name":"Ollama","options":{"baseURL":"http://localhost:11434/v1"},"models":{"%s":{"name":"%s"}}}}' "${MODEL#ollama/}" "${MODEL#ollama/}");; esac
  printf '{"$schema":"https://opencode.ai/config.json","model":"%s","permission":{"edit":"allow","bash":"allow","webfetch":"allow"}%s}\n' "$MODEL" "$PROV" > "$C/opencode.json"
  local EXTRA=()
  if [ "$arm" = ON ]; then
    cp "$ST0/config.json" "$ST/" 2>/dev/null
    mkdir -p "$C/plugins" "$H/.claude"; cp "$IC/plugins/ctx-optimize.js" "$C/plugins/"; cp -R "$IH/.claude/skills" "$H/.claude/skills"
    [ -f "$GLOBAL_RULE" ] && cp "$GLOBAL_RULE" "$ws/AGENTS.md"
    (cd "$ws" && OPENCODE_CONFIG_DIR="$IC" ctxo_run "$ST" "$IH" "$IX" "$B" up --instructions --yes >"$cell/up.log" 2>&1) || log "  note: up failed for $task/$rep: $(tail -2 "$cell/up.log")"
    EXTRA=(--env "CTX_OPTIMIZE_STORE=$ST" --env "CTX_OPTIMIZE_BIN=$B" --env "PATH=$WORK/on/bin:$PATH")
  fi
  local NP
  NP=$(k workspace create --cwd "$ws" --label "savoc-$arm" --no-focus "${EXTRA[@]}" --env "HOME=$H" --env "XDG_CONFIG_HOME=$X" \
    --env "XDG_DATA_HOME=$D" --env "XDG_STATE_HOME=$XS" --env "XDG_CACHE_HOME=$XC" --env "OPENCODE_CONFIG_DIR=$C" 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
  [ -n "$NP" ] || { log "- opencode/$arm/$task/$rep: no pane"; printf '%s\t%s\t%s\t%s\t0\t0\t0\t0\tno-pane\t0\t0\t-\tno\t0\t0\n' "$task" "$model" "$arm" "$rep" >> "$RES"; return; }
  local prompt; eval "prompt=\$PROMPT_$task"; printf '%s [%s]' "$prompt" "$tag" > "$cell/prompt.txt"
  local t1 t2 i
  t1=$(python3 -c 'import time;print(time.time())')
  k pane run "$NP" "'$OCBIN' run --standalone --model $MODEL \"\$(cat '$cell/prompt.txt')\" </dev/null > '$cell/oc.out' 2>&1; echo \$? > '$cell/oc.exit'" >/dev/null 2>&1
  for i in $(seq 1 210); do sleep 2; [ -f "$cell/oc.exit" ] && break; done
  t2=$(python3 -c 'import time;print(time.time())')
  k workspace close "${NP%%:*}" >/dev/null 2>&1
  local exitc m ok wall rows; exitc=$(cat "$cell/oc.exit" 2>/dev/null || echo timeout)
  m=$(python3 -I "$HERE/measure_oc.py" "$D/opencode/opencode.db")
  ok=$(check "$task" "$ws"); wall=$(python3 -c "print(round($t2-$t1))")
  rows=0; [ "$arm" = ON ] && [ -f "$ST/compress.ndjson" ] && rows=$(wc -l < "$ST/compress.ndjson" | tr -d ' ')
  printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$task" "$model" "$arm" "$rep" "$m" "$ok" "$wall" "${rows:-0}" >> "$RES"
  log "- $task/opencode/$arm/rep$rep: [$(echo "$m" | tr '\t' ' ')] exit=$exitc answer_ok=$ok wall=${wall}s hook_rows=${rows:-0}"
  local now; now=$(oc_svc)
  if [ "$now" != "$SVC_BEFORE" ]; then log "FAIL: the owner's opencode service on :$OC_SVC_PORT changed: before=[$SVC_BEFORE] now=[$now]"; exit 4; fi
}

for rep in $(seq 1 "$REPS"); do for task in $TASKS; do
  if [ $((rep % 2)) = 1 ]; then ARMORDER="OFF ON"; else ARMORDER="ON OFF"; fi
  for arm in $ARMORDER; do
    for attempt in 1 2 3; do   # an agent that never ran (no transcript) is retried, a wrong answer is not
      one_cell "$arm" "$task" "$rep"
      tail -1 "$RES" | cut -f9 | grep -q "no-transcript\|no-pane" || break
      [ "$attempt" = 3 ] && break
      sed -i '' '$d' "$RES"; log "  (no transcript: retry $attempt)"; sleep 5
    done
  done
done; done
SVC_AFTER=$(oc_svc)
log "owner's opencode service on :$OC_SVC_PORT after: $SVC_AFTER  ($( [ "$SVC_AFTER" = "$SVC_BEFORE" ] && echo UNCHANGED || echo CHANGED))"
[ "$SVC_AFTER" = "$SVC_BEFORE" ] || exit 4
log ""; log "results: $RES   work dir kept: $WORK   uptime: $(uptime | sed 's/^ *//')"
