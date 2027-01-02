#!/usr/bin/env bash
# Fetches the exact parser sources ctx-optimize ships (scripts/wasm/grammars.lock) into app/vendor.
set -euo pipefail
cd "$(dirname "$0")"
LOCK=../../scripts/wasm/grammars.lock
mkdir -p app/vendor
while read -r n sha; do
  case "$n" in
    '#'*|'') continue ;;
    tree-sitter-zig) u=https://github.com/tree-sitter-grammars/$n.git ;;
    tree-sitter-sql) u=https://github.com/DerekStride/$n.git ;;
    tree-sitter-blood) u=https://github.com/anomalyco/$n.git ;;
    *) u=https://github.com/tree-sitter/$n.git ;;
  esac
  d=app/vendor/$n
  [ -d "$d" ] || { git init -q "$d"; git -C "$d" fetch -q --depth 1 "$u" "${sha%$'\r'}"; git -C "$d" checkout -q FETCH_HEAD; }
done < "$LOCK"
# sql does not commit its parser: generate it with the CLI version build.sh pins.
if [ ! -f app/vendor/tree-sitter-sql/src/parser.c ]; then
  case "$(uname -sm)" in
    "Darwin arm64") a=macos-arm64 ;; "Darwin x86_64") a=macos-x64 ;;
    "Linux x86_64") a=linux-x64 ;; "Linux aarch64") a=linux-arm64 ;; *) a=windows-x64 ;;
  esac
  t=$(mktemp -d)
  curl -fsSL "https://github.com/tree-sitter/tree-sitter/releases/download/v0.25.10/tree-sitter-$a.gz" | gunzip > "$t/ts.exe"
  chmod +x "$t/ts.exe"
  (cd app/vendor/tree-sitter-sql && "$t/ts.exe" generate)
fi
echo "parsers: $(ls -d app/vendor/*/ | wc -l | tr -d ' ')"
