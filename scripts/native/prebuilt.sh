#!/usr/bin/env bash
# goreleaser runs this as its go command for ctx-optimize (.goreleaser.yaml).
# The native binaries need a compiler per system and are built and checked
# before goreleaser runs, so "build" only puts the checked file in place.
#
#   CTX_PREBUILT=DIR   holds OS-ARCH/ctx-optimize[.exe] (release-build.sh)
#   CTX_PREBUILT=none  build with go, WebAssembly parsers (a local snapshot;
#                      also the way back from native parsers)
set -euo pipefail
if [ "${1:-}" != build ] || [ "${CTX_PREBUILT:-}" = none ]; then
  exec go "$@"
fi
: "${CTX_PREBUILT:?set it to the directory of prebuilt binaries, or to none}"
while [ $# -gt 0 ] && [ "$1" != -o ]; do shift; done
out=$2
x=
[ "$GOOS" = windows ] && x=.exe
# an artifact download drops the executable bit, which npm packs as it is
install -m 755 "$CTX_PREBUILT/$GOOS-$GOARCH/ctx-optimize$x" "$out"
