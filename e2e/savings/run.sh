#!/usr/bin/env bash
# Token-savings report runner (dev-only; not in task ci). How much does ctx-optimize save on a REAL agent, on two models?
#   arm OFF: no ctx-optimize at all: no hooks, no store, no instruction block, no graph
#   arm ON : the binary built from this worktree, installed for real in a throwaway HOME (install --claude --compress --instructions,
#            config input-compress on + image on + audit on), "up" run on the task repo (graph + CLAUDE.md pointer), the global
#            instruction block copied into the repo's CLAUDE.md exactly as e2e/source/run.sh does
# Tasks: noisy (failing suite, 6,000 lines of output) | nav (gin: where is X handled, who calls it) | log (1 MB request log, one question)
#        | image (screenshot with an error dialog) | edit (add a parameter, update the callers, must compile + pass)
# Same prompt, same fixture, same flags, same model in both arms. Only the ctx-optimize install differs.
# Accounting = e2e/source/run.sh's (via measure.py): prompt tokens = input + cache creation + cache read, summed over turns, from the
# host transcript on disk. Cost = list prices in measure.py.
# Runs ONLY in the klark session ctx-optimize0test. Models: MODELS="haiku sonnet" (Claude Code aliases). OpenCode: e2e/savings/run_opencode.sh.
# FULL=1 (2026-12-06): ON is the FULL product, not just the hooks: also `delegate claude on` (the ctx-* workers: scout=haiku, others=sonnet,
#   installed per task repo under .claude/agents because --setting-sources project is used) and `config input-compress shunt-mode route`.
#   Workers' transcripts are counted (measure.py), shunt denials are read from the audit rows, dispatched worker types are recorded.
# Usage: KLARK_SESSION=ctx-optimize0test MODELS=haiku bash e2e/savings/run.sh
#        REPS=1 TASKS="noisy edit" ...        BUDGET_USD=25 stops the run when this process's measured spend passes it
set -u
[ "${KLARK_SESSION:-}" = ctx-optimize0test ] || { echo "refusing: export KLARK_SESSION=ctx-optimize0test (real-host tests run only there)" >&2; exit 2; }
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-sav.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
KS=$KLARK_SESSION; MODELS=${MODELS:-"haiku sonnet"}; REPS=${REPS:-3}; TASKS=${TASKS:-"noisy nav log image edit"}; BUDGET_USD=${BUDGET_USD:-25}
GIN=${GIN:-$HOME/ctx-bench-arena/multilang/corpora/go-gin}
trap 'ctxo_guard_finish $?' EXIT
OUTDIR="$REPO/e2e/results"; mkdir -p "$OUTDIR" "$WORK/ws"
TAG=${RUN_TAG:-$(date +%Y-%m-%d)-$$}
RES="$OUTDIR/savings-$TAG.tsv"; LOGF="$OUTDIR/savings-$TAG.log"; : > "$RES"
log() { printf '%s\n' "$*" | tee -a "$LOGF"; }
k() { klark --session "$KS" "$@"; }
log "# savings run $TAG  worktree $(cd "$REPO" && git rev-parse --short HEAD)  work $WORK"
log "uptime: $(uptime | sed 's/^ *//')"
log "FULL=${FULL:-0}  ctx-optimize source: $(cd "$REPO" && git rev-parse HEAD)$(cd "$REPO" && git status --short -- . ':!.klark-brief.md' ':!e2e/results' | grep -q . && echo ' (DIRTY tree)')"
log "claude $(claude --version 2>/dev/null | head -1) · models=$MODELS reps=$REPS tasks=$TASKS budget=\$$BUDGET_USD"
log "gin corpus: $GIN @ $(cd "$GIN" && git rev-parse HEAD 2>/dev/null)"

# ---- the binary and the ON machine (real installer, throwaway HOME/XDG/CLAUDE_CONFIG_DIR) ----
mkdir -p "$WORK/on/bin" "$WORK/on/home" "$WORK/on/xdg" "$WORK/on/store"
(cd "$REPO" && go build -o "$WORK/on/bin/ctx-optimize" ./cmd/ctx-optimize) || { log "go build failed"; exit 1; }
B="$WORK/on/bin/ctx-optimize"; H="$WORK/on/home"; X="$WORK/on/xdg"; ST0="$WORK/on/store"
ctxo_pin_claude_dir "$WORK/on/ccd"; ctxo_pin_copilot_dir "$WORK/on/copilot"; mkdir -p "$WORK/on/opencode"; export OPENCODE_CONFIG_DIR="$WORK/on/opencode"; ctxo_cell setup
FULL=${FULL:-0}
ctxo_run "$ST0" "$H" "$X" "$B" install --claude --compress --instructions --yes >"$WORK/on/install.log" 2>&1
ctxo_run "$ST0" "$H" "$X" "$B" config input-compress on >>"$WORK/on/install.log" 2>&1
ctxo_run "$ST0" "$H" "$X" "$B" config input-compress image on >>"$WORK/on/install.log" 2>&1
ctxo_run "$ST0" "$H" "$X" "$B" config input-compress audit on >>"$WORK/on/install.log" 2>&1
if [ "$FULL" = 1 ]; then
  ctxo_run "$ST0" "$H" "$X" "$B" delegate claude on >>"$WORK/on/install.log" 2>&1
  ctxo_run "$ST0" "$H" "$X" "$B" config input-compress shunt-mode route >>"$WORK/on/install.log" 2>&1
  { echo "- ON (FULL): delegate claude status: $(ctxo_run "$ST0" "$H" "$X" "$B" delegate claude status 2>&1 | tr '\n' ' ' | cut -c1-400)"; } >>"$LOGF"
  ls "$WORK/on/ccd/agents" 2>/dev/null | tr '\n' ' ' | sed 's/^/  workers installed: /' | tee -a "$LOGF"; echo
  for w in scout builder researcher verifier; do printf '  ctx-%s model: %s\n' "$w" "$(sed -n 's/^model: *//p' "$WORK/on/ccd/agents/ctx-$w.md" 2>/dev/null | head -1)"; done | tee -a "$LOGF"
  grep -o '"CLAUDE_CODE_SUBAGENT_[A-Z]*": *"[^"]*"' "$WORK/on/ccd/settings.json" | sed 's/^/  env /' | tee -a "$LOGF"
fi
sed "s#ctx-optimize hook #env CTX_OPTIMIZE_STORE=${ST0} $B hook #g" "$WORK/on/ccd/settings.json" > "$WORK/on/claude-settings.json"
if grep -q 'hook post-tool' "$WORK/on/claude-settings.json"; then
  log "- ON: hooks installed ($(grep -c 'hook ' "$WORK/on/claude-settings.json") hook commands); config: $(ctxo_run "$ST0" "$H" "$X" "$B" config 2>&1 | grep -E 'input-compress (text|image|audit)' | tr '\n' ';')"
else log "- ON: HOOK SETUP FAILED: $(head -5 "$WORK/on/install.log")"; exit 1; fi
[ "$FULL" = 1 ] && log "  ON hooks in settings: $(grep -o 'hook [a-z-]*' "$WORK/on/claude-settings.json" | sort -u | tr '\n' ',') shunt-mode=$(ctxo_run "$ST0" "$H" "$X" "$B" config input-compress shunt-mode 2>/dev/null | tr -d ' \n')"
echo '{}' > "$WORK/off-settings.json"

# ---- fixtures ----
mkdir -p "$WORK/fx"
python3 "$HERE/gen_log.py" "$WORK/fx/app.log" "$WORK/fx/log.expected" || { log "gen_log failed"; exit 1; }
bash "$HERE/mkimage.sh" "$WORK/fx/screen.png" || { log "mkimage failed"; exit 1; }

. "$HERE/tasks.sh"

kprompt() { local o i; for i in 1 2 3 4; do o=$(k agent prompt "$@" 2>&1); echo "$o" >> "$WORK/k.log"; echo "$o" | grep -q agent_not_found || return 0; sleep 6; done; }

SPENT=0
one_cell() { # model arm task rep
  local model=$1 arm=$2 task=$3 rep=$4
  local ws="$WORK/ws/$model-$arm-$task-$rep" sid; sid=$(uuidgen | tr A-Z a-z)
  local tag="SAV-$model-$arm-$task-$rep-$$" ST="$WORK/on/store-$model-$task-$rep" SET="$WORK/off-settings.json"
  mkdir -p "$ws"; prep_ws "$task" "$ws"
  ctxo_cell "$model/$arm/$task/$rep"
  local PANEPATH=$PATH EXTRAENV=""
  if [ "$arm" = ON ]; then
    rm -rf "$ST"; mkdir -p "$ST"; cp "$ST0/config.json" "$ST/" 2>/dev/null
    cp "$H/.claude/CLAUDE.md" "$ws/CLAUDE.md" 2>/dev/null; cp "$ws/CLAUDE.md" "$ws/AGENTS.md" 2>/dev/null
    (cd "$ws" && ctxo_run "$ST" "$H" "$X" "$B" up --instructions --yes >"$WORK/up-$model-$task-$rep.log" 2>&1) || log "  note: up failed for $model/$task/$rep: $(tail -2 "$WORK/up-$model-$task-$rep.log")"
    sed "s#CTX_OPTIMIZE_STORE=$ST0 #CTX_OPTIMIZE_STORE=$ST #g" "$WORK/on/claude-settings.json" > "$WORK/on/claude-settings-$model-$task-$rep.json"
    SET="$WORK/on/claude-settings-$model-$task-$rep.json"; PANEPATH="$WORK/on/bin:$PATH"; EXTRAENV="CTX_OPTIMIZE_STORE=$ST"
    if [ "$FULL" = 1 ]; then mkdir -p "$ws/.claude/agents"; cp "$WORK"/on/ccd/agents/ctx-*.md "$ws/.claude/agents/"; fi   # project-level copy: found whatever --setting-sources does
  fi
  local NP
  NP=$(k workspace create --cwd "$ws" --label "sav-$model-$arm" --no-focus --env "PATH=$PANEPATH" ${EXTRAENV:+--env "$EXTRAENV"} 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
  [ -n "$NP" ] || { log "- $model/$arm/$task/$rep: no pane"; printf '%s\t%s\t%s\t%s\t0\t0\t0\t0\tno-pane\t0\t0\t-\tno\t0\t0\n' "$task" "$model" "$arm" "$rep" >> "$RES"; return; }
  if [ "$arm" = ON ]; then k pane run "$NP" "export PATH=$WORK/on/bin:\$PATH" >/dev/null 2>&1; sleep 1; fi
  local t1 t2
  k pane run "$NP" "env -u CLAUDE_CODE_EXPERIMENTAL_CODE_MODE claude --model $model --setting-sources project --settings $SET --dangerously-skip-permissions --session-id $sid" >/dev/null 2>&1; sleep 5
  local i scr
  for i in 1 2 3 4; do scr=$(k agent read "$NP" --lines 40 2>/dev/null)
    if echo "$scr" | grep -q "Yes, I accept"; then k agent send-keys "$NP" Down >/dev/null; sleep 1; k agent send-keys "$NP" Enter >/dev/null; sleep 4
    elif echo "$scr" | grep -qi "trust this folder\|trust the files"; then k agent send-keys "$NP" Down >/dev/null; sleep 1; k agent send-keys "$NP" Enter >/dev/null; sleep 4
    else break; fi; done
  k agent wait "$NP" --until idle --timeout 60000 >/dev/null 2>&1
  local prompt; eval "prompt=\$PROMPT_$task"
  t1=$(python3 -c 'import time;print(time.time())')
  kprompt "$NP" "$prompt [$tag]" --wait --timeout 420000
  t2=$(python3 -c 'import time;print(time.time())')
  sleep 3; k agent prompt "$NP" /exit >/dev/null 2>&1; sleep 3
  k workspace close "${NP%%:*}" >/dev/null 2>&1
  local m ok wall rows; m=$(python3 -I "$HERE/measure.py" "${CTXO_REAL_CCD:-$HOME/.claude}" "$sid")
  ok=$(check "$task" "$ws"); wall=$(python3 -c "print(round($t2-$t1))")
  rows=0; denied=0; shunt=0
  if [ "$arm" = ON ] && [ -f "$ST/compress.ndjson" ]; then rows=$(wc -l < "$ST/compress.ndjson" | tr -d ' '); denied=$(grep -c '"kind":"shunt".*"reason":"denied"' "$ST/compress.ndjson"); shunt=$(grep -c '"kind":"shunt"' "$ST/compress.ndjson"); fi   # OFF has no hooks and no store
  # task model arm rep | tin tout turns rb status cost instr model | ok wall hook_rows
  # cols 1-15 as before (measure.py cols 1-8 = lead+workers totals); 16-26 = measure.py cols 9-19 (lead split, workers, dispatches); 27 shunt denials, 28 shunt rows
  printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$task" "$model" "$arm" "$rep" "$(echo "$m" | cut -f1-8)" "$ok" "$wall" "${rows:-0}" "$(echo "$m" | cut -f9-)" "$denied" "$shunt" >> "$RES"
  local c; c=$(echo "$m" | cut -f6); SPENT=$(python3 -c "print($SPENT + ${c:-0})")
  log "  load at end of cell: $(uptime | sed 's/.*load averages*: *//')"
  log "- $task/$model/$arm/rep$rep: [$(echo "$m" | tr '\t' ' ')] answer_ok=$ok wall=${wall}s hook_rows=${rows:-0} shunt_denied=$denied shunt_rows=$shunt spent=\$$SPENT"
}

for rep in $(seq 1 "$REPS"); do for task in $TASKS; do for model in $MODELS; do
  if [ $((rep % 2)) = 1 ]; then ARMORDER="OFF ON"; else ARMORDER="ON OFF"; fi   # alternate who goes first
  for arm in $ARMORDER; do
    if python3 -c "import sys; sys.exit(0 if $SPENT > $BUDGET_USD else 1)"; then log "BUDGET \$$BUDGET_USD passed (spent \$$SPENT): stopping"; break 4; fi
    for attempt in 1 2 3; do   # an agent that never started (no transcript) is retried, a wrong answer is not
      one_cell "$model" "$arm" "$task" "$rep"
      tail -1 "$RES" | cut -f9 | grep -q "no-transcript\|no-pane" || break
      [ "$attempt" = 3 ] && break
      sed -i '' '$d' "$RES"; log "  (no transcript: retry $attempt)"; sleep 5
    done
  done
done; done; done
log ""; log "results: $RES   work dir kept: $WORK   spent \$$SPENT   uptime: $(uptime | sed 's/^ *//')"
