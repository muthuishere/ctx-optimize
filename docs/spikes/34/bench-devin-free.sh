#!/bin/sh
# $0 arm: Devin CLI on the Free plan (swe-2-flash), one fixture, N trials.
# usage: bench-devin-free.sh <fixture-dir> <n> <out.jsonl> [permission-mode]
# Each trial: fresh copy of fixture/start, worker runs, parent verifies with
# docs/spikes/32/verify.py against fixture/base (hidden tests replayed).
fx=$(cd "$1" && pwd); n=$2; out=$3; mode=${4:-accept-edits}
here=$(cd "$(dirname "$0")" && pwd); V="$here/../32/verify.py"
i=1
while [ $i -le "$n" ]; do
  t=$(mktemp -d); cp -R "$fx/start/." "$t/"
  s=$(date +%s)
  (cd "$t" && timeout 600 devin --permission-mode "$mode" --export "$t/.export.json" -p "$(cat "$fx/TASK.md")" >"$t/.devin.out" 2>&1)
  e=$(date +%s)
  v=$(python3 -I "$V" "$t" "$fx/base" "$fx/criteria.json")
  python3 - "$t/.export.json" "$v" "$((e-s))" "$i" >>"$out" <<'P'
import json,sys
exp,v,secs,i=sys.argv[1:5]
m={}
try:
    d=json.load(open(exp)); m=d.get("final_metrics",{})
except Exception: pass
r=json.loads(v); r.update(trial=int(i),seconds=int(secs),prompt_tokens=m.get("total_prompt_tokens"),completion_tokens=m.get("total_completion_tokens"),cached_tokens=m.get("total_cached_tokens"),arm="devin-free-swe2flash")
print(json.dumps(r))
P
  rm -rf "$t"; i=$((i+1))
done
