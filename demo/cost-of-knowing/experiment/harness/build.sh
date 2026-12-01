#!/usr/bin/env bash
# Compile gson main sources with javac (no Maven in this environment) and optionally run single-file Java checks.
# usage: build.sh <gson-checkout> [Check.java ...]      env: BUILD_OUT (default: a fresh dir under /tmp)
# The stubs stand in for the two error-prone annotations the sources import (annotation-only, no runtime effect).
set -eu
WT=${1:?checkout dir}; shift || true
HERE=$(cd "$(dirname "$0")" && pwd)
OUT=${BUILD_OUT:-$(mktemp -d /tmp/gsonbuild.XXXXXX)}
SRC="$WT/gson/src/main/java"; [ -d "$SRC" ] || { echo "no $SRC" >&2; exit 2; }
GEN="$OUT/gen/com/google/gson/internal"; mkdir -p "$GEN" "$OUT/classes"
sed 's/${project.version}/0.0-harness/' "$WT/gson/src/main/java-templates/com/google/gson/internal/GsonBuildConfig.java" > "$GEN/GsonBuildConfig.java"
find "$SRC" -name '*.java' -not -name module-info.java > "$OUT/sources.txt"
find "$HERE/stubs" -name '*.java' >> "$OUT/sources.txt"
find "$OUT/gen" -name '*.java' >> "$OUT/sources.txt"
javac -nowarn -proc:none --release 11 -d "$OUT/classes" @"$OUT/sources.txt" 2> "$OUT/javac.log" || { cat "$OUT/javac.log" >&2; echo "COMPILE FAILED" >&2; exit 1; }
echo "compiled OK -> $OUT/classes"
for f in "$@"; do
  mkdir -p "$OUT/check"; javac -nowarn -proc:none -cp "$OUT/classes" -d "$OUT/check" "$f" && java -cp "$OUT/classes:$OUT/check" "$(basename "$f" .java)"
done
