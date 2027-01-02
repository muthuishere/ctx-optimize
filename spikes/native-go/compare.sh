#!/usr/bin/env bash
# compare.sh OLD NATIVE REPO: gathers REPO with both and compares the graph
# files byte for byte. A Kotlin file and the Kotlin grammar pack are added to
# the copy it works on, so a pack (wasm) loads in both.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
abs() { echo "$(cd "$(dirname "$1")" && pwd)/$(basename "$1")"; }
old=$(abs "$1")
new=$(abs "$2")
w=$(mktemp -d)
cp -R "$3" "$w/repo"
mkdir -p "$w/repo/.ctxoptimize/grammars"
cp "$here/../../grammars/kotlin.wasm" "$here/../../grammars/kotlin.json" "$w/repo/.ctxoptimize/grammars/"
printf 'class Cart {\n    fun total(): Int { return tax(10) }\n}\n\nfun tax(v: Int): Int = v\n' >"$w/repo/zz_cart.kt"
cd "$w"
for e in old new; do
  bin=$old
  [ $e = new ] && bin=$new
  CTX_OPTIMIZE_STORE="$w/st-$e" CTX_OPTIMIZE_CACHE_DIR="$w/cache" CTX_TS_TRACE=1 "$bin" add repo --path repo >$e.out 2>$e.err || {
    cat $e.out $e.err
    exit 1
  }
done
if grep -q 'parser engine: native' old.err; then
  echo "FAIL: the old binary ran the native parsers"
  exit 1
fi
grep -q 'parser engine: native' new.err || {
  echo "FAIL: the native binary did not run the native parsers"
  exit 1
}
for f in nodes edges; do
  cmp "st-old/repo/graph/$f.ndjson" "st-new/repo/graph/$f.ndjson"
done
grep -q 'zz_cart.kt::Cart.total' st-new/repo/graph/nodes.ndjson
diff <(grep ' skip ' old.err || true) <(grep ' skip ' new.err || true)
echo "same graph: $(wc -l <st-old/repo/graph/nodes.ndjson | tr -d ' ') nodes, $(wc -l <st-old/repo/graph/edges.ndjson | tr -d ' ') edges, pack loaded"
cd / && rm -rf "$w"
