#!/usr/bin/env bash
# Puts the C parser sources a native build links into
# internal/extract/code/nativets/_src (not committed, ADR 2027-01-02-native-parsers):
# the commits in scripts/wasm/grammars.lock, and only their .c and .h files.
# Every file is then checked against scripts/native/sources.sha256.
#
#   scripts/native/fetch.sh            fetch what is missing, verify
#   scripts/native/fetch.sh --update   after a grammar bump: rewrite the checksums
set -euo pipefail
cd "$(dirname "$0")/../.."
dst=internal/extract/code/nativets/_src
sums=$PWD/scripts/native/sources.sha256
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

sha() { if command -v sha256sum >/dev/null; then sha256sum "$@"; else shasum -a 256 "$@"; fi; }

# sql does not commit its parser: generate it with the CLI version
# scripts/wasm/build.sh pins.
generate_sql() {
  case "$(uname -sm)" in
    "Darwin arm64") a=macos-arm64 s= ;;
    "Darwin x86_64") a=macos-x64 s= ;;
    "Linux x86_64") a=linux-x64 s= ;;
    "Linux aarch64") a=linux-arm64 s= ;;
    *) a=windows-x64 s=.exe ;;
  esac
  curl -fsSL "https://github.com/tree-sitter/tree-sitter/releases/download/v0.25.10/tree-sitter-$a.gz" | gunzip >"$tmp/tree-sitter$s"
  chmod +x "$tmp/tree-sitter$s"
  (cd "$1" && "$tmp/tree-sitter$s" generate)
}

while read -r name commit; do
  case "$name" in
    '#'* | '') continue ;;
    tree-sitter-zig) url=https://github.com/tree-sitter-grammars/$name.git ;;
    tree-sitter-sql) url=https://github.com/DerekStride/$name.git ;;
    tree-sitter-blood) url=https://github.com/anomalyco/$name.git ;;
    *) url=https://github.com/tree-sitter/$name.git ;;
  esac
  [ -d "$dst/$name" ] && continue
  src=$tmp/$name
  git init -q "$src"
  git -C "$src" config core.autocrlf false
  git -C "$src" fetch -q --depth 1 "$url" "${commit%$'\r'}"
  git -C "$src" checkout -q FETCH_HEAD
  case "$name" in
    tree-sitter) dirs="lib/include lib/src" ;;
    tree-sitter-typescript) dirs="common typescript/src tsx/src" ;;
    tree-sitter-sql)
      dirs=src
      [ -f "$src/src/parser.c" ] || generate_sql "$src"
      ;;
    *) dirs=src ;;
  esac
  (cd "$src" && find $dirs -type f \( -name '*.c' -o -name '*.h' \)) | while read -r f; do
    mkdir -p "$dst/$name/$(dirname "$f")"
    cp "$src/$f" "$dst/$name/$f"
  done
done <scripts/wasm/grammars.lock

listing() { (cd "$dst" && find . -type f | LC_ALL=C sort | while read -r f; do sha "$f"; done | sed 's/ \*/  /'); }
if [ "${1:-}" = --update ]; then
  listing >"$sums"
elif ! listing | diff "$sums" - >&2; then
  echo "fetch.sh: the parser sources differ from scripts/native/sources.sha256 (delete $dst and fetch again)" >&2
  exit 1
fi
echo "parser sources ok: $(wc -l <"$sums" | tr -d ' ') files"
