#!/usr/bin/env bash
# go.sh OS ARCH build|test [go flags and packages]: go with the C parsers linked
# in (ADR 2027-01-02-native-parsers), the way the release builds each target.
#
#   darwin   Apple's clang
#   linux    zig, static musl
#   windows  zig (mingw)
#
# Run fetch.sh first. NATIVE_CC replaces the compiler (the AddressSanitizer
# run); LDFLAGS is added to the linker flags.
set -euo pipefail
os=$1 arch=$2 verb=$3
shift 3
case "$arch" in
  amd64) zarch=x86_64 carch=x86_64 ;;
  arm64) zarch=aarch64 carch=arm64 ;;
  *) echo "go.sh: unknown arch $arch" >&2 && exit 1 ;;
esac
tags=nativets ld=${LDFLAGS:-} flags=-O2
case "$os" in
  darwin)
    cc="clang -arch $carch"
    # Without this the binary asks for the macOS of the build machine.
    flags="-O2 -mmacosx-version-min=12.0"
    ;;
  linux)
    cc="zig cc -target $zarch-linux-musl"
    tags=nativets,netgo,osusergo
    ld="$ld -linkmode external -extldflags -static"
    ;;
  windows) cc="zig cc -target $zarch-windows-gnu" ;;
  *) echo "go.sh: unknown os $os" >&2 && exit 1 ;;
esac
# char is signed in wasm and unsigned on arm64 Linux. cgo does not allow this
# flag in the source (shim.c refuses to build without it).
CGO_ENABLED=1 GOOS=$os GOARCH=$arch CC=${NATIVE_CC:-$cc} CGO_CFLAGS="$flags -fsigned-char" CGO_LDFLAGS="$flags" \
  exec go "$verb" -tags "$tags" -ldflags "$ld" "$@"
