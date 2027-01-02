#!/usr/bin/env bash
# measure.sh LABEL BINARY DIR [RUNS]: first builds of DIR, one line each: wall,
# user and system seconds and peak resident MB (GNU time, Linux).
set -euo pipefail
label=$1 bin=$2 dir=$3 runs=${4:-3}
for i in $(seq "$runs"); do
  w=$(mktemp -d)
  HOME=$w CTX_OPTIMIZE_STORE=$w/store CTX_OPTIMIZE_CACHE_DIR=${CTX_OPTIMIZE_CACHE_DIR:-$w/cache} \
    /usr/bin/time -o "$w/time" -f '%e %U %S %M' "$bin" add "$dir" --path "$dir" >/dev/null 2>"$w/err" || { cat "$w/err"; exit 1; }
  read -r wall user sys kb <"$w/time"
  echo "MEASURE $label run=$i wall=$wall user=$user sys=$sys peakMB=$((kb / 1024)) skipped=$(grep -c ' skip ' "$w/err" || true)"
  rm -rf "$w"
done
