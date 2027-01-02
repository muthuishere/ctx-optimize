#!/usr/bin/env bash
# build.sh OUT: libts.a from the sources in ../app/package.blood, then the cgo program.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
o=$(mktemp -d)
cd "$here/../app"
n=0
for s in $(grep -oE '"(native|vendor)/[^"]*\.c"' package.blood | tr -d '"'); do
  cc -O2 -std=c11 -D_DEFAULT_SOURCE -D_DARWIN_C_SOURCE -Ivendor/tree-sitter/lib/include -Ivendor/tree-sitter/lib/src -Ivendor/tree-sitter-typescript/typescript/src -c "$s" -o "$o/$n.o" &
  n=$((n + 1))
done
wait
ar rcs "$here/libts.a" "$o"/*.o
cd "$here" && CGO_ENABLED=1 go build -tags spike_native -ldflags '-s -w' -o "$1" .
