#!/usr/bin/env bash
# Self-test of e2e/lib/guard.sh (hermetic: a FAKE "real" home, no klark, no agents). Run: bash e2e/lib/guard_selftest.sh
# Proves: (1) an empty or foreign store is refused before the binary runs; (2) a change to the "real" config during a run
# fails the run with exit 3 and names the cell; (3) an untouched run reports UNCHANGED and keeps its own exit code.
set -u
HERE=$(cd "$(dirname "$0")" && pwd); T=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-gst.XXXXXX"); T=$(cd "$T" && pwd -P); fail=0
chk() { if [ "$2" = "$3" ]; then echo "PASS $1"; else echo "FAIL $1 (got $2, want $3)"; fail=1; fi; }
mkreal() { mkdir -p "$1/ctxoptimize" "$1/.claude" "$1/.copilot/hooks"; echo '{"input_compression":"on"}' > "$1/ctxoptimize/config.json"; echo a > "$1/ctxoptimize/audit.ndjson"; }
child() { # $1 = body run after sourcing guard in a fake real home; prints exit code
  local rh=$T/real-$RANDOM; mkreal "$rh"
  ( export HOME="$rh" TMPDIR="$T"; unset CLAUDE_CONFIG_DIR; set -u; WORK=$T/work; mkdir -p "$WORK"
    . "$HERE/guard.sh"; trap 'ctxo_rc=$?; ctxo_guard_finish "$ctxo_rc"' EXIT; RH=$rh; eval "$1" ) >"$T/out" 2>&1
  echo $?
}
chk "empty store refused" "$(child 'ctxo_run "" "$WORK/h" "$WORK/x" true; exit $?')" 97
chk "foreign store refused" "$(child 'ctxo_run /tmp/elsewhere "$WORK/h" "$WORK/x" true; exit $?')" 97
chk "real store refused" "$(child 'ctxo_store_run "$HOME/ctxoptimize" true; exit $?')" 97
chk "unset var refused" "$(child 'unset S; ctxo_store_run "${S:-}" true; exit $?')" 97
chk "temp store runs" "$(child 'ctxo_run "$WORK/s" "$WORK/h" "$WORK/x" true; exit $?')" 0
chk "clean run keeps rc 5" "$(child 'exit 5')" 5
chk "config tamper -> exit 3" "$(child 'ctxo_cell cellD; echo off > "$RH/ctxoptimize/config.json"; sleep 2.5; exit 0')" 3
grep -q 'cell: cellD' "$T/out" && echo "PASS tripwire names the cell" || { echo "FAIL tripwire cell (see $T/out)"; fail=1; }
chk "audit growth -> exit 3" "$(child 'echo b >> "$RH/ctxoptimize/audit.ndjson"; exit 0')" 3
chk "settings tamper -> exit 3" "$(child 'echo {} > "$RH/.claude/settings.json"; exit 0')" 3
chk "copilot hook file tamper -> exit 3" "$(child 'echo {} > "$RH/.copilot/hooks/x.json"; exit 0')" 3
chk "copilot real dir refused" "$(child 'unset COPILOT_HOME; ctxo_pin_copilot_dir "$HOME/.copilot"; exit 0')" 2
chk "copilot temp dir pinned" "$(child 'ctxo_pin_copilot_dir "$WORK/cp"; [ "$COPILOT_HOME" = "$WORK/cp" ]; exit $?')" 0
chk "a real COPILOT_HOME reaching the binary is refused" "$(child 'COPILOT_HOME=$HOME/.copilot ctxo_run "$WORK/s" "$WORK/h" "$WORK/x" true; exit $?')" 97
[ $fail = 0 ] && rm -rf "$T"; exit $fail
