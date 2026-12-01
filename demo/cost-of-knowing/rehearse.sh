#!/usr/bin/env bash
# Stopwatch rehearsal of every SPEAKER beat's COMMAND time (not talking time). Offline, temp store/HOME, guard on.
# usage: bash rehearse.sh [runs=2]   -> prints per-beat seconds and totals; appends nothing anywhere
set -u
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd); RUNS=${1:-2}
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-reh.XXXXXX"); WORK=$(cd "$WORK" && pwd -P); export WORK
. "$REPO/e2e/lib/guard.sh"; trap 'ctxo_guard_finish $?' EXIT
H="$WORK/home"; X="$WORK/xdg"; ST="$WORK/store"; C="$WORK/gson"; OUT="$HERE/fallback"
mkdir -p "$H" "$X" "$ST"; ctxo_pin_claude_dir "$H/.claude"; export HOME="$H" XDG_CONFIG_HOME="$X" CTX_OPTIMIZE_STORE="$ST"
ctxo_inside CTX_OPTIMIZE_STORE "$ST" || exit 2
cp -R "${CORPUS_SRC:-$CTXO_REAL_HOME/ctx-bench-arena/multilang/corpora/java-gson}" "$C" || exit 2
. "$HERE/lib/demo.sh"
now() { python3 -c 'import time;print(time.time())'; }
beat() { local n=$1 label=$2; shift 2; local t0 t1; t0=$(now); "$@" > "$WORK/beat$n.out" 2>&1; local rc=$?; t1=$(now); printf '%s\t%s\t%.2f\t%s\n' "$n" "$label" "$(python3 -c "print($t1-$t0)")" "$rc" >> "$WORK/runlog.tsv"; }
for run in $(seq 1 "$RUNS"); do
  : > "$WORK/runlog.tsv"
  S0=$(now)
  beat 0 "setup: compression on + graph build (before the talk)" bash -c ". '$HERE/lib/demo.sh'; cd '$C' && ctx-optimize config input-compress on >/dev/null && ctx-optimize up >/dev/null"
  beat 1 "cost of acquisition: baseline sizes" d_sizes "$OUT/baseline/read_Gson.java.txt" "$OUT/baseline/grep_toJson.txt" "$OUT/baseline/shell_find_ls.txt"
  beat 2 "read: whole file size" d_read
  beat 3 "search: grep size" d_grep
  beat 4 "read/search: hook preview (Read)" d_hook read_Gson.java.txt Read
  beat 5 "search: hook preview (Grep)" d_hook grep_toJson.txt Grep
  ART=$(ls "$ST"/artifacts/*.txt 2>/dev/null | head -1); [ -n "$ART" ] || ART=/nonexistent
  beat 6 "shell: hook preview (Bash find)" d_hook shell_find_ls.txt Bash
  ART=$(ls -t "$ST"/artifacts/*.txt | head -1)
  beat 7 "recover an exact line with read-lines" d_recover "$ART" 40
  beat 8 "image: shrink and dimensions" d_image
  beat 9 "graph: change-plan vs grep chain" d_graph
  beat 10 "graph: card" d_card
  beat 11 "limits: a miss the graph has" d_miss
  S1=$(now)
  echo "== run $run =="; cat "$WORK/runlog.tsv"; python3 -c "print('total command time: %.2f s (run wall incl. harness: %.2f s)' % (sum(float(l.split(chr(9))[2]) for l in open('$WORK/runlog.tsv')), $S1-$S0))"
  cp "$WORK/runlog.tsv" "$WORK/run$run.tsv"
done
mkdir -p "$HERE/rehearsal"; for run in $(seq 1 "$RUNS"); do cp "$WORK/run$run.tsv" "$HERE/rehearsal/run$run.tsv"; done
cp "$WORK"/beat*.out "$HERE/rehearsal/" 2>/dev/null
