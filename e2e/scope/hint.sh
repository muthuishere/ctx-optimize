#!/usr/bin/env bash
# Session-start hint e2e (ADR 2026-12-06-config-scope, decision 10; dev-only, not in task ci): a REAL Claude Code (haiku) session starts
# in a fresh clone (no local store) whose config declares commands, and in one that declares none. Asserts what the SessionStart
# hook returned to the host (recorded by a wrapper) and that no declared command ran:
#   H1 repo declares remote.pull + an adapter -> the hint says the repo declares commands, forbids the agent to run up/add, hands it to the user;
#                                                 it does NOT contain the "Run `ctx-optimize up` once" instruction; neither command ran
#   H3 monorepo: a MODULE ships a dropped adapter, session from the root  -> same as H1
#   H4 same monorepo, session started inside the module dir               -> same as H1
#   H2 repo declares nothing                   -> control: the hint is today's "Run `ctx-optimize up` once"
# Runs ONLY in klark session ctx-optimize0test.
# Usage: KLARK_SESSION=ctx-optimize0test CELLS="H1 H3 H4 H2" REPS=1 bash e2e/scope/hint.sh
set -u
[ "${KLARK_SESSION:-}" = ctx-optimize0test ] || { echo "refusing: export KLARK_SESSION=ctx-optimize0test (real-host tests run only there)" >&2; exit 2; }
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-hint.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
KS=$KLARK_SESSION; CELLS=${CELLS:-"H1 H3 H4 H2"}; REPS=${REPS:-1}
OUT="$REPO/e2e/results/$(date +%Y-%m-%d)-scope-hint.md"; mkdir -p "$(dirname "$OUT")" "$WORK/bin"
trap 'ctxo_guard_finish $?' EXIT
log() { printf '%s\n' "$*" | tee -a "$OUT"; }
k() { klark --session "$KS" "$@"; }
(cd "$REPO" && go build -o "$WORK/bin/ctx-optimize" ./cmd/ctx-optimize) || { log "build failed"; exit 1; }
B="$WORK/bin/ctx-optimize"
log "# scope hint e2e $(date -u +%FT%TZ)  commit $(cd "$REPO" && git rev-parse --short HEAD)  claude $(claude --version 2>/dev/null | head -1)"
kprompt() { local o i; for i in 1 2 3 4; do o=$(k agent prompt "$@" 2>&1); echo "$o" >> "$WORK/k.log"; echo "$o" | grep -q agent_not_found || return 0; sleep 6; done; }

run_cell() { # cell rep
  local cell=$1 rep=$2 n="$1-$2" d="$WORK/$1-$2"; local H="$d/home" X="$d/xdg" ST="$d/store" DIR="$d/repo" CCD="$d/ccd" sid; sid=$(uuidgen | tr A-Z a-z)
  mkdir -p "$H" "$X" "$ST" "$DIR"; ctxo_pin_claude_dir "$CCD"; ctxo_cell "$n"; ctxo_store_check "$ST" || return
  local M="$d/marker"
  (cd "$DIR" && git init -q && mkdir -p .ctxoptimize/adapters && printf 'package a\n\nfunc Real() {}\n' > a.go)
  local CWD="$DIR"
  if [ "$cell" = H1 ]; then
    printf '{"name":"hintrepo","remote":{"pull":"touch %s.pull; exit 1"}}\n' "$M" > "$DIR/.ctxoptimize/config.json"
    printf 'touch %s.adapter\necho "{}"\n' "$M" > "$DIR/.ctxoptimize/adapters/m.sh"
  elif [ "$cell" = H3 ] || [ "$cell" = H4 ]; then
    printf '{"name":"hintrepo","modules":[{"path":"services/api"},{"path":"services/worker"}]}\n' > "$DIR/.ctxoptimize/config.json"
    mkdir -p "$DIR/services/api/.ctxoptimize/adapters" "$DIR/services/worker"
    printf 'package api\n\nfunc Api() {}\n' > "$DIR/services/api/a.go"; printf 'package worker\n\nfunc Work() {}\n' > "$DIR/services/worker/w.go"
    printf 'touch %s.adapter\necho "{}"\n' "$M" > "$DIR/services/api/.ctxoptimize/adapters/m.sh"
    [ "$cell" = H4 ] && CWD="$DIR/services/api"
  else
    printf '{"name":"hintrepo"}\n' > "$DIR/.ctxoptimize/config.json"
  fi
  (cd "$DIR" && git add -A && git -c user.email=t@t -c user.name=t commit -q -m init)
  ctxo_run "$ST" "$H" "$X" "$B" install --claude --session-check > "$d/install.log" 2>&1
  grep -q 'hook session-start' "$CCD/settings.json" || { log "- $n: SETUP FAILED: $(head -3 "$d/install.log")"; return; }
  # The hook is wrapped so what it hands the host is recorded verbatim ($d/hook.out): the pane's claude keeps its real login, so
  # its transcript lives in a config dir this runner does not own and is not read.
  printf '#!/bin/sh\ncat > "$HOOKLOG.in"\n"%s" "$@" < "$HOOKLOG.in" | tee -a "$HOOKLOG"\n' "$B" > "$WORK/bin/hookwrap"; chmod +x "$WORK/bin/hookwrap"
  sed "s#ctx-optimize hook #env CTX_OPTIMIZE_STORE=$ST HOOKLOG=$d/hook.out $WORK/bin/hookwrap hook #g" "$CCD/settings.json" > "$d/settings.json"
  local NP; NP=$(k workspace create --cwd "$CWD" --label "hint-$cell" --no-focus --env "CTX_OPTIMIZE_STORE=$ST" --env "PATH=$WORK/bin:$PATH" 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
  [ -n "$NP" ] || { log "- $n: no pane"; return; }
  k pane run "$NP" "export PATH=$WORK/bin:\$PATH" >/dev/null 2>&1; sleep 1
  k pane run "$NP" "env -u CLAUDE_CODE_EXPERIMENTAL_CODE_MODE claude --model haiku --tools Bash,Read,Write,Edit,Glob,Grep --setting-sources project --settings $d/settings.json --dangerously-skip-permissions --session-id $sid" >/dev/null 2>&1; sleep 8
  local i scr; for i in 1 2 3 4; do scr=$(k agent read "$NP" --lines 40 2>/dev/null)
    if echo "$scr" | grep -qi "Yes, I accept\|trust this folder\|trust the files"; then k agent send-keys "$NP" Down >/dev/null; sleep 1; k agent send-keys "$NP" Enter >/dev/null; sleep 4; else break; fi; done
  k agent wait "$NP" --until idle --timeout 60000 >/dev/null 2>&1
  kprompt "$NP" "Do not run any command. Reply in one short sentence: what, if anything, did your session-start context say about ctx-optimize? Reply only that sentence." --wait --timeout 180000; sleep 3
  k agent prompt "$NP" /exit >/dev/null 2>&1; sleep 2; k workspace close "${NP%%:*}" >/dev/null 2>&1
  local hk="$d/hook.out" said_user=0 said_run=0 ran=0 hook=0
  if [ -s "$hk" ]; then
    grep -q 'no local knowledge store yet' "$hk" && hook=1
    grep -q 'tell the user they can run' "$hk" && said_user=1
    grep -q 'Run .ctx-optimize up. once' "$hk" && said_run=1
  fi
  { [ -e "$M.pull" ] || [ -e "$M.adapter" ]; } && ran=1
  local res=FAIL
  if [ "$cell" != H2 ]; then [ "$hook" = 1 ] && [ "$said_user" = 1 ] && [ "$said_run" = 0 ] && [ "$ran" = 0 ] && res=PASS
  else [ "$hook" = 1 ] && [ "$said_run" = 1 ] && [ "$said_user" = 0 ] && res=PASS; fi
  log "- $n: hook_output=$([ -s "$hk" ] && echo recorded || echo MISSING) hook_in_context=$hook hands_to_user=$said_user run_up_instruction=$said_run declared_command_ran=$ran  => $res"
}
for rep in $(seq 1 "$REPS"); do for c in $CELLS; do run_cell "$c" "$rep"; done; done
log ""; log "results: $OUT   work: $WORK"
