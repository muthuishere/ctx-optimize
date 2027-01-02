#!/usr/bin/env bash
# build.sh OUTDIR TARGET...: release-style builds, from a Mac. Per target:
#   ctxo-old[.exe]     as released today (CGO_ENABLED=0)
#   ctxo-native[.exe]  the same with the C parsers linked in
#   trees.test[.exe]   the native-against-wasm tree comparison
# Targets: darwin-arm64 darwin-amd64 windows-amd64
#          linux-{amd64,arm64}-{musl,gnu217}
# Run spikes/blood/fetch.sh first. zig (0.16.0) is used for Linux and Windows.
set -euo pipefail
cd "$(dirname "$0")/../.."
out=$1
shift
for t in "$@"; do
  IFS=- read -r os arch libc <<<"$t"
  d=$out/$t
  mkdir -p "$d"
  x=
  ld='-s -w'
  tags=nativets
  flags='-O2'
  zarch=x86_64
  [ "$arch" = arm64 ] && zarch=aarch64
  case "$os" in
    darwin)
      carch=x86_64
      [ "$arch" = arm64 ] && carch=arm64
      cc="clang -arch $carch"
      # Without this the binary asks for the macOS of the build machine.
      flags="-O2 -mmacosx-version-min=12.0"
      ;;
    windows)
      cc="zig cc -target x86_64-windows-gnu"
      x=.exe
      ;;
    linux)
      if [ "$libc" = musl ]; then
        cc="zig cc -target $zarch-linux-musl"
        ld='-s -w -linkmode external -extldflags -static'
        tags=nativets,netgo,osusergo
      else
        cc="zig cc -target $zarch-linux-gnu.2.17"
      fi
      ;;
    *)
      echo "unknown target $t" >&2
      exit 1
      ;;
  esac
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -ldflags '-s -w' -o "$d/ctxo-old$x" ./cmd/ctx-optimize
  # char is signed in wasm and unsigned on arm64 Linux. cgo does not allow this
  # flag in the source, so a release build has to set it.
  export CGO_ENABLED=1 GOOS=$os GOARCH=$arch CC="$cc" CGO_CFLAGS="$flags -fsigned-char" CGO_LDFLAGS="$flags"
  go build -tags "$tags" -ldflags "$ld" -o "$d/ctxo-native$x" ./cmd/ctx-optimize
  go test -c -tags "$tags" -ldflags "$ld" -o "$d/trees.test$x" ./internal/extract/code
  unset CGO_ENABLED GOOS GOARCH CC CGO_CFLAGS CGO_LDFLAGS
  echo "built $t"
done
