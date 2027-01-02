#!/usr/bin/env bash
# hostile.sh BINARY MEMORY...: a C++ file that would need gigabytes, gathered in
# a container limited to each MEMORY (docker, Linux; BINARY is static). The run
# must succeed, say it skipped the file, and give the graph of the same repo
# without it (ADR 2027-01-02-native-parsers).
#
#   hostile.sh --write FILE   only write the hostile file
set -euo pipefail

# nested templates, just under the 2 MB a file may be to be parsed at all, in
# short lines: one enormous line is dropped as minified before it is parsed
hostile() {
  n=670000
  {
    printf A
    yes '<A' | head -n $n | tr -d '\n' || true
    yes '>' | head -n $n | tr -d '\n' || true
    echo ' x;'
  } | fold -w 80 >"$1"
}
if [ "$1" = --write ]; then
  hostile "$2"
  exit 0
fi

bin=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
shift
w=$(mktemp -d)
trap 'rm -rf "$w" 2>/dev/null || true' EXIT
mkdir -p "$w/without/repo"
for i in 1 2 3 4; do
  printf 'int f%s(int a) { return a + 1; }\nint g%s() { return f%s(1); }\n' $i $i $i >"$w/without/repo/ok$i.cpp"
done
cp -R "$w/without" "$w/with"
hostile "$w/with/repo/hostile.cpp"

for memory in "$@"; do
  for d in without with; do
    docker run --rm --memory "$memory" --memory-swap "$memory" -v "$bin:/ctx-optimize:ro" -v "$w/$d:/w" alpine:3.21 sh -c \
      'rm -rf /w/store && HOME=/tmp CTX_OPTIMIZE_STORE=/w/store /ctx-optimize add /w/repo --path /w/repo >/w/out 2>/w/err; rc=$?; chmod -R a+rwX /w; exit $rc' || {
      rc=$?
      cat "$w/$d/out" "$w/$d/err"
      echo "FAIL: exit $rc with $memory, $d the hostile file"
      exit 1
    }
  done
  grep -E 'skip .*hostile.cpp: needs more than [0-9]+ MB to parse' "$w/with/err" || {
    cat "$w/with/err"
    echo "FAIL: the hostile file was not reported with $memory" && exit 1
  }
  for f in nodes edges; do
    cmp "$w/without/store/repo/graph/$f.ndjson" "$w/with/store/repo/graph/$f.ndjson"
  done
  echo "ok: $memory"
done
