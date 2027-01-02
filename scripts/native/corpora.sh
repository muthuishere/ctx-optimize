#!/usr/bin/env bash
# corpora.sh DIR NAME...: shallow clones of public repos at fixed tags, what the
# release's graph check compares the two engines on. "pack" is made here: a
# Kotlin file with its grammar pack, which loads through WebAssembly in both.
set -euo pipefail
here=$(cd "$(dirname "$0")/../.." && pwd)
dir=$1
shift
mkdir -p "$dir"
for n in "$@"; do
  case "$n" in
    pack)
      mkdir -p "$dir/pack/.ctxoptimize/grammars"
      cp "$here/grammars/kotlin.wasm" "$here/grammars/kotlin.json" "$dir/pack/.ctxoptimize/grammars/"
      printf 'class Cart {\n    fun total(): Int { return tax(10) }\n}\n\nfun tax(v: Int): Int = v\n' >"$dir/pack/cart.kt"
      continue
      ;;
    gin) repo=gin-gonic/gin tag=v1.10.0 ;;
    flask) repo=pallets/flask tag=3.0.3 ;;
    postgres) repo=postgres/postgres tag=REL_17_0 ;;
    spring) repo=spring-projects/spring-framework tag=v6.1.0 ;;
    efcore) repo=dotnet/efcore tag=v8.0.0 ;;
    kubernetes) repo=kubernetes/kubernetes tag=v1.31.0 ;;
    linux) repo=torvalds/linux tag=v6.9 ;;
    newtonsoft) repo=JamesNK/Newtonsoft.Json tag=13.0.3 ;;
    *) echo "corpora.sh: unknown $n" >&2 && exit 1 ;;
  esac
  git -c core.autocrlf=false clone -q --depth 1 --branch "$tag" "https://github.com/$repo.git" "$dir/$n"
done
