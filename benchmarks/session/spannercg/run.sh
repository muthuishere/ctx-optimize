#!/bin/zsh
# ctx-optimize against SpannerCG, one tool at a time, three runs each, on fresh copies of the arena corpora.
#   SCRATCH=<empty dir> OUT=<results dir> benchmarks/session/spannercg/run.sh
# CORPORA="go-gin" runs only that one. Needs bin/ctx-optimize (task build) and the arena from benchmarks/suite/setup.py. macOS (cp -c).
set -u
HERE=${0:A:h}; SESSION=${HERE:h}
: ${SCRATCH:?set SCRATCH to an empty directory} ${OUT:?set OUT to the results directory}
export CTX_ARENA=${CTX_ARENA:-$HOME/ctx-bench-arena}
export HOME=$SCRATCH/home XDG_CACHE_HOME=$SCRATCH/home/.cache
mkdir -p $HOME $OUT
unset CTX_OPTIMIZE_STORE CLAUDE_CONFIG_DIR
W=$SCRATCH/w
for c in ${=CORPORA:-go-gin py-flask ts-hono go-kubernetes}; do
 for r in 1 2 3; do
  if (( r == 2 )); then ts=(spannercg spannercg-explore ctx-optimize-modules ctx-optimize); else ts=(ctx-optimize ctx-optimize-modules spannercg spannercg-explore); fi
  for t in $ts; do
   [[ $t == spannercg-explore && $r != 1 ]] && continue
   [[ $t == ctx-optimize-modules && $c != go-kubernetes ]] && continue
   rm -rf $W; cp -cR $CTX_ARENA/multilang/corpora/$c $W; rm -rf $W/src/.codegraph $W/.codegraph $W/.spannercg
   # A fresh copy makes git re-hash every file once. That is the copy's cost, not a tool's.
   git -C $W status >/dev/null 2>&1
   sleep 5
   python3 $SESSION/session.py --session $SESSION/sessions/spannercg-$c.json --tool $t --corpus $W --json $OUT/$c-$t-$r.json > $OUT/$c-$t-$r.txt 2>&1
   echo "$c $t $r exit $? load $(sysctl -n vm.loadavg)"
  done
 done
done
rm -rf $W
python3 -I $HERE/table.py $OUT
