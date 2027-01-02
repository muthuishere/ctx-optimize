#!/usr/bin/env bash
# compare.sh WASM_BINARY NATIVE_BINARY DIR...: gathers each DIR with both and
# fails unless the graph files are the same bytes and the same files were
# skipped. DIR is not written to.
set -euo pipefail
abs() { echo "$(cd "$(dirname "$1")" && pwd)/$(basename "$1")"; }
wasm=$(abs "$1")
native=$(abs "$2")
shift 2
w=$(mktemp -d)
trap 'rm -rf "$w"' EXIT
mkdir "$w/home"
for dir in "$@"; do
  dir=$(cd "$dir" && pwd)
  for e in wasm native; do
    bin=$wasm
    [ $e = native ] && bin=$native
    rm -rf "$w/st-$e"
    HOME="$w/home" CLAUDE_CONFIG_DIR="$w/home/claude" CTX_OPTIMIZE_STORE="$w/st-$e" CTX_OPTIMIZE_CACHE_DIR="$w/cache" \
      CTX_TS_TRACE=1 "$bin" add repo --path "$dir" >"$w/$e.out" 2>"$w/$e.err" || {
      cat "$w/$e.out" "$w/$e.err"
      exit 1
    }
  done
  if grep -q 'parser engine: native' "$w/wasm.err"; then
    echo "FAIL: $1 is not a WebAssembly build" && exit 1
  fi
  grep -q 'parser engine: native' "$w/native.err" || {
    echo "FAIL: the native binary did not run the native parsers" && exit 1
  }
  for f in nodes edges; do
    cmp "$w/st-wasm/repo/graph/$f.ndjson" "$w/st-native/repo/graph/$f.ndjson"
  done
  diff <(grep ' skip ' "$w/wasm.err" || true) <(grep ' skip ' "$w/native.err" || true)
  echo "same graph: $dir, $(wc -l <"$w/st-wasm/repo/graph/nodes.ndjson" | tr -d ' ') nodes, $(wc -l <"$w/st-wasm/repo/graph/edges.ndjson" | tr -d ' ') edges"
done
