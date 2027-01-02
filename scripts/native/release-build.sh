#!/usr/bin/env bash
# release-build.sh VERSION OS ARCH: the two binaries of one target, in
# prebuilt/OS-ARCH: ctx-optimize as it is released (native parsers) and
# ctx-optimize-wasm, what the graph check compares it with.
set -euo pipefail
cd "$(dirname "$0")/../.."
v=${1#v} os=$2 arch=$3 # goreleaser stamps the tag without its v
pkg=github.com/muthuishere/ctx-optimize/internal/version
stamp="-s -w -X $pkg.Version=$v -X $pkg.Commit=$(git rev-parse --short=7 HEAD) -X $pkg.Date=$(TZ=UTC git log -1 --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ)"
out=prebuilt/$os-$arch
x=
[ "$os" = windows ] && x=.exe
LDFLAGS=$stamp scripts/native/go.sh "$os" "$arch" build -o "$out/ctx-optimize$x" ./cmd/ctx-optimize
CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -ldflags "$stamp" -o "$out/ctx-optimize-wasm$x" ./cmd/ctx-optimize
