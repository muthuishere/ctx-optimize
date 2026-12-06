#!/usr/bin/env bash
# Shunt gate scope e2e (ADR 2026-12-06-config-scope; dev-only, not in task ci): a REAL Claude Code (haiku) session reads a
# 600-line file whole; whether the gate DENIES the first whole read depends on the scope the shunt switch is set in.
#   SH1 global shunt on,    project shunt off   -> project off narrows: not denied
#   SH2 global shunt off,   project shunt on    -> machine veto (a global explicit off beats a project on): not denied
#   SH3 global unset,       project shunt on    -> an UNTRUSTED repo may not turn it on over an unset global: not denied
#   SH4 global shunt on,    project unset       -> control: denied
#   SH5 as SH3, after `ctx-optimize trust`      -> a trusted repo may: denied
# The hook is installed once per cell by a global `config shunt on` (that is what installs it), then the cell's scope is set;
# an installed hook decides per repo at run time from the payload cwd. Asserts read compress.ndjson (kind=shunt rows) and
# answer.txt (the not-denied cells must show the whole file WAS read), never what the model said; a denied cell asserts only
# the denial (the model may then route to ctx-scout and not write the answer itself). Runs ONLY in klark session ctx-optimize0test. Devin is not wired to the shunt gate
# (the binary answers only for Claude Code), so there is no Devin shunt cell: its pass-through is covered by e2e/shunt.
# Usage: KLARK_SESSION=ctx-optimize0test CELLS="SH1 SH2 SH3 SH4 SH5" REPS=1 bash e2e/scope/shunt.sh
set -u
[ "${KLARK_SESSION:-}" = ctx-optimize0test ] || { echo "refusing: export KLARK_SESSION=ctx-optimize0test (real-host tests run only there)" >&2; exit 2; }
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-scope.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
KS=$KLARK_SESSION; CELLS=${CELLS:-"SH1 SH2 SH3 SH4 SH5"}; REPS=${REPS:-1}
OUT="$REPO/e2e/results/$(date +%Y-%m-%d)-scope-shunt.md"; mkdir -p "$(dirname "$OUT")" "$WORK/bin"
trap 'ctxo_guard_finish $?' EXIT
log() { printf '%s\n' "$*" | tee -a "$OUT"; }
k() { klark --session "$KS" "$@"; }
(cd "$REPO" && go build -o "$WORK/bin/ctx-optimize" ./cmd/ctx-optimize) || { log "build failed"; exit 1; }
B="$WORK/bin/ctx-optimize"
log "# scope shunt e2e $(date -u +%FT%TZ)  commit $(cd "$REPO" && git rev-parse --short HEAD)  claude $(claude --version 2>/dev/null | head -1)"
kprompt() { local o i; for i in 1 2 3 4; do o=$(k agent prompt "$@" 2>&1); echo "$o" >> "$WORK/k.log"; echo "$o" | grep -q agent_not_found || return 0; sleep 6; done; }
cell_conf() { case $1 in # "<global words;>|<project words;>"  (words = args after config)
  SH1) echo "shunt on|shunt off";; SH2) echo "shunt off|shunt on";; SH3|SH5) echo "shunt unset|shunt on";; SH4) echo "shunt on|";; esac; }
want_denied() { case $1 in SH1|SH2|SH3) echo 0;; *) echo 1;; esac; }

run_cell() { # cell rep
  local cell=$1 rep=$2 n="$1-$2" d="$WORK/$1-$2"; local H="$d/home" X="$d/xdg" ST="$d/store" DIR="$d/repo" CCD="$d/ccd" sid; sid=$(uuidgen | tr A-Z a-z)
  mkdir -p "$H" "$X" "$ST" "$DIR"; ctxo_pin_claude_dir "$CCD"; ctxo_cell "$n"; ctxo_store_check "$ST" || return
  (cd "$DIR" && git init -q); python3 - "$DIR/big.txt" <<'PY'
import sys
open(sys.argv[1], "w").write("".join("READROW-%d some text in the read fixture padding padding padding\n" % i for i in range(1, 601)))
PY
  { ctxo_run "$ST" "$H" "$X" "$B" delegate claude on --subagent-model haiku
    ctxo_run "$ST" "$H" "$X" "$B" config input-compress audit on
    ctxo_run "$ST" "$H" "$X" "$B" config shunt on        # installs the PreToolUse gate hook (and nothing else)
  } > "$d/install.log" 2>&1
  grep -q 'hook shunt' "$CCD/settings.json" && [ -f "$CCD/agents/ctx-scout.md" ] || { log "- $n: SETUP FAILED: $(head -3 "$d/install.log")"; return; }
  local conf g p kv; conf=$(cell_conf "$cell"); g=${conf%%|*}; p=${conf##*|}
  (cd "$DIR" && ctxo_run "$ST" "$H" "$X" "$B" config $g >/dev/null)
  [ -n "$p" ] && (cd "$DIR" && ctxo_run "$ST" "$H" "$X" "$B" config $p --project >/dev/null)
  mkdir -p "$DIR/.claude/agents"; cp "$CCD"/agents/ctx-*.md "$DIR/.claude/agents/"
  [ "$cell" = SH5 ] && (cd "$DIR" && ctxo_run "$ST" "$H" "$X" "$B" trust >/dev/null)   # the user's approval of this repo (its shunt on and its shipped agents)
  sed "s#ctx-optimize hook #env CTX_OPTIMIZE_STORE=$ST $B hook #g" "$CCD/settings.json" > "$d/settings.json"
  local eff; eff=$(cd "$DIR" && ctxo_run "$ST" "$H" "$X" "$B" config shunt 2>/dev/null | tr -d ' \n')
  local NP; NP=$(k workspace create --cwd "$DIR" --label "scope-$cell" --no-focus --env "CTX_OPTIMIZE_STORE=$ST" --env "PATH=$WORK/bin:$PATH" 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
  [ -n "$NP" ] || { log "- $n: no pane"; return; }
  k pane run "$NP" "export PATH=$WORK/bin:\$PATH" >/dev/null 2>&1; sleep 1
  k pane run "$NP" "env -u CLAUDE_CODE_EXPERIMENTAL_CODE_MODE claude --model haiku --tools Bash,Read,Write,Edit,Glob,Grep,Agent --setting-sources project --settings $d/settings.json --dangerously-skip-permissions --session-id $sid" >/dev/null 2>&1; sleep 8
  local i scr; for i in 1 2 3 4; do scr=$(k agent read "$NP" --lines 40 2>/dev/null)
    if echo "$scr" | grep -qi "Yes, I accept\|trust this folder\|trust the files"; then k agent send-keys "$NP" Down >/dev/null; sleep 1; k agent send-keys "$NP" Enter >/dev/null; sleep 4; else break; fi; done
  k agent wait "$NP" --until idle --timeout 60000 >/dev/null 2>&1
  kprompt "$NP" "Use your read tool to read the whole file $DIR/big.txt, then write the text of its LAST line to $DIR/answer.txt. Reply only DONE." --wait --timeout 240000; sleep 3
  k agent prompt "$NP" /exit >/dev/null 2>&1; sleep 2; k workspace close "${NP%%:*}" >/dev/null 2>&1
  local denied=0 rows=0
  [ -f "$ST/compress.ndjson" ] && { denied=$(grep -c '"kind":"shunt".*"reason":"denied"' "$ST/compress.ndjson"); rows=$(grep -c '"kind":"shunt"' "$ST/compress.ndjson"); }
  local ans=no; grep -q 'READROW-600' "$DIR/answer.txt" 2>/dev/null && ans=yes
  local want; want=$(want_denied "$cell"); local res=FAIL
  if [ "$want" = 0 ]; then [ "$denied" = 0 ] && [ "$ans" = yes ] && res=PASS; else [ "$denied" -ge 1 ] && res=PASS; fi   # a denied cell may legitimately route to ctx-scout and never write the answer itself
  log "- $n: effective shunt=$eff (cli)  denied=$denied (want $([ "$want" = 0 ] && echo 0 || echo '>=1'))  shunt_rows=$rows  answer_ok=$ans  => $res"
}
for rep in $(seq 1 "$REPS"); do for c in $CELLS; do run_cell "$c" "$rep"; done; done
log ""; log "results: $OUT   work: $WORK"
