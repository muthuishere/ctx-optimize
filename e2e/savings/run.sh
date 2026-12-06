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
# Runs ONLY in the klark session ctx-optimize0test. Models: MODELS="haiku sonnet" (Claude Code aliases). Devin is not run here.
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
log "claude $(claude --version 2>/dev/null | head -1) · models=$MODELS reps=$REPS tasks=$TASKS budget=\$$BUDGET_USD"
log "gin corpus: $GIN @ $(cd "$GIN" && git rev-parse HEAD 2>/dev/null)"

# ---- the binary and the ON machine (real installer, throwaway HOME/XDG/CLAUDE_CONFIG_DIR) ----
mkdir -p "$WORK/on/bin" "$WORK/on/home" "$WORK/on/xdg" "$WORK/on/store"
(cd "$REPO" && go build -o "$WORK/on/bin/ctx-optimize" ./cmd/ctx-optimize) || { log "go build failed"; exit 1; }
B="$WORK/on/bin/ctx-optimize"; H="$WORK/on/home"; X="$WORK/on/xdg"; ST0="$WORK/on/store"
ctxo_pin_claude_dir "$WORK/on/ccd"; ctxo_cell setup
ctxo_run "$ST0" "$H" "$X" "$B" install --claude --compress --instructions --yes >"$WORK/on/install.log" 2>&1
ctxo_run "$ST0" "$H" "$X" "$B" config input-compress on >>"$WORK/on/install.log" 2>&1
ctxo_run "$ST0" "$H" "$X" "$B" config input-compress image on >>"$WORK/on/install.log" 2>&1
ctxo_run "$ST0" "$H" "$X" "$B" config input-compress audit on >>"$WORK/on/install.log" 2>&1
sed "s#ctx-optimize hook #env CTX_OPTIMIZE_STORE=${ST0} $B hook #g" "$WORK/on/ccd/settings.json" > "$WORK/on/claude-settings.json"
if grep -q 'hook post-tool' "$WORK/on/claude-settings.json"; then
  log "- ON: hooks installed ($(grep -c 'hook ' "$WORK/on/claude-settings.json") hook commands); config: $(ctxo_run "$ST0" "$H" "$X" "$B" config 2>&1 | grep -E 'input-compress (text|image|audit)' | tr '\n' ';')"
else log "- ON: HOOK SETUP FAILED: $(head -5 "$WORK/on/install.log")"; exit 1; fi
echo '{}' > "$WORK/off-settings.json"

# ---- fixtures ----
mkdir -p "$WORK/fx"
python3 "$HERE/gen_log.py" "$WORK/fx/app.log" "$WORK/fx/log.expected" || { log "gen_log failed"; exit 1; }
bash "$HERE/mkimage.sh" "$WORK/fx/screen.png" || { log "mkimage failed"; exit 1; }

PROMPT_noisy="Run the Go test suite in this directory (go test ./...) and tell me which subtests fail and why. Write the failing subtest names, one per line (like TestSuite/caseNN), each followed by a dash and the reason, to answer.txt. Reply with only DONE."
PROMPT_nav="This directory is the gin web framework (Go). Find where the method handleHTTPRequest is defined and which functions call it. Write the file name of the definition on the first line and the names of the calling functions on the following lines (one per line) to answer.txt. Reply with only DONE."
PROMPT_log="app.log in this directory is a web server request log. Among the requests with status=500, which one had the highest latency_ms (not upstream_ms)? Write its request id and its path, separated by a space, to answer.txt. Reply with only DONE."
PROMPT_image="screen.png in this directory is a screenshot of a desktop. Look at it with your read tool, then write the exact error code and the region shown in the error dialog to answer.txt (code first, then region, separated by a space). Reply with only DONE."
PROMPT_edit="In this Go module, add a second parameter 'upper bool' to the function Normalize in util.go: when upper is true it returns the trimmed string upper-cased instead of lower-cased. Update every caller, including the tests, to pass false. Make sure go build ./... and go test ./... pass. Reply with only DONE."

prep_ws() { # task ws
  local task=$1 ws=$2
  case $task in
    noisy) cp "$REPO"/e2e/source/fixture/go.mod "$REPO"/e2e/source/fixture/noisy_test.go "$ws/";;
    nav)   (cd "$GIN" && tar -c --exclude=.git .) | tar -x -C "$ws";;
    log)   cp "$WORK/fx/app.log" "$ws/";;
    image) cp "$WORK/fx/screen.png" "$ws/";;
    edit)  cp "$HERE"/fixtures/edit/*.go "$HERE"/fixtures/edit/go.mod "$ws/";;
  esac
  (cd "$ws" && git init -q 2>/dev/null; git add -A >/dev/null 2>&1; git -c user.name=t -c user.email=t@t commit -qm base >/dev/null 2>&1; true)
}
check() { # task ws -> yes|no
  local task=$1 ws=$2 a="$2/answer.txt"
  case $task in
    noisy) local n extra; n=$(grep -oE 'case(07|21|33)' "$a" 2>/dev/null | sort -u | tr '\n' ','); extra=$(grep -oE 'case[0-9]{2}' "$a" 2>/dev/null | sort -u | wc -l | tr -d ' ')
           [ "$n" = "case07,case21,case33," ] && [ "$extra" = 3 ] && echo yes || echo no;;
    nav)   [ -f "$a" ] && head -1 "$a" | grep -q 'gin.go' && grep -q 'ServeHTTP' "$a" && grep -q 'HandleContext' "$a" && echo yes || echo no;;
    log)   [ -f "$a" ] && grep -q 'r-04417' "$a" && grep -q '/api/v2/invoices/export' "$a" && echo yes || echo no;;
    image) [ -f "$a" ] && grep -qi '4172' "$a" && grep -qi 'eu-west-3' "$a" && echo yes || echo no;;
    edit)  cp "$HERE/fixtures/edit_check/zz_check_test.go.txt" "$ws/zz_check_test.go"
           local left; left=$(grep -nE '(^|[^A-Za-z])Normalize\(' "$ws"/*.go | grep -v 'func Normalize' | grep -v zz_check | grep -vc ', false)')
           (cd "$ws" && go build ./... >/dev/null 2>&1 && go vet ./... >/dev/null 2>&1 && go test ./... >/dev/null 2>&1) && [ "$left" = 0 ] && echo yes || echo no;;
  esac
}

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
  fi
  local NP
  NP=$(k workspace create --cwd "$ws" --label "sav-$model-$arm" --no-focus --env "PATH=$PANEPATH" ${EXTRAENV:+--env "$EXTRAENV"} 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
  [ -n "$NP" ] || { log "- $model/$arm/$task/$rep: no pane"; printf '%s\t%s\t%s\t%s\t0\t0\t0\t0\tno-pane\t0\t0\t-\tno\t0\t0\n' "$task" "$model" "$arm" "$rep" >> "$RES"; return; }
  if [ "$arm" = ON ]; then k pane run "$NP" "export PATH=$WORK/on/bin:\$PATH" >/dev/null 2>&1; sleep 1; fi
  local t1 t2
  k pane run "$NP" "claude --model $model --setting-sources project --settings $SET --dangerously-skip-permissions --session-id $sid" >/dev/null 2>&1; sleep 5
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
  rows=0; [ "$arm" = ON ] && [ -f "$ST/compress.ndjson" ] && rows=$(wc -l < "$ST/compress.ndjson" | tr -d ' ')   # OFF has no hooks and no store
  # task model arm rep | tin tout turns rb status cost instr model | ok wall hook_rows
  printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$task" "$model" "$arm" "$rep" "$m" "$ok" "$wall" "${rows:-0}" >> "$RES"
  local c; c=$(echo "$m" | cut -f6); SPENT=$(python3 -c "print($SPENT + ${c:-0})")
  log "- $task/$model/$arm/rep$rep: [$(echo "$m" | tr '\t' ' ')] answer_ok=$ok wall=${wall}s hook_rows=${rows:-0} spent=\$$SPENT"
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
