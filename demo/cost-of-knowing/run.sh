#!/usr/bin/env bash
# Reproduces steps 1-4 of the Cost of Knowing demo OFFLINE: no network, no model. Temp store, temp HOME, owner's real config untouched.
# usage: bash run.sh [--fallback]     OUT=<dir> to choose the results folder (default results/live; --fallback writes ./fallback)
set -u
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
OUT=${OUT:-$HERE/results/live}; [ "${1:-}" = --fallback ] && OUT="$HERE/fallback"
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-demo.XXXXXX"); WORK=$(cd "$WORK" && pwd -P); export WORK
. "$REPO/e2e/lib/guard.sh"; trap 'ctxo_guard_finish $?' EXIT
SHA=828a97be0f8d58108b140b77df8dc76b657f4a87
SRC=${CORPUS_SRC:-$HOME/ctx-bench-arena/multilang/corpora/java-gson}
H="$WORK/home"; X="$WORK/xdg"; ST="$WORK/store"; C="$WORK/gson"
mkdir -p "$H" "$X" "$ST"; ctxo_pin_claude_dir "$H/.claude"
export HOME="$H" XDG_CONFIG_HOME="$X" CTX_OPTIMIZE_STORE="$ST"
ctxo_inside CTX_OPTIMIZE_STORE "$ST" || exit 2
rm -rf "$OUT"; mkdir -p "$OUT/baseline" "$OUT/graph"; export OUT
cp -R "$SRC" "$C" || exit 2
[ "$(git -C "$C" rev-parse HEAD)" = "$SHA" ] || { echo "corpus is not at $SHA" >&2; exit 2; }
{ echo "corpus: google/gson @ $SHA ($(find "$C" -name '*.java' | wc -l | tr -d ' ') java files)"; ctx-optimize version; uptime; date -u +%FT%TZ; } | tee "$OUT/environment.txt"
step() { printf '\n== %s ==\n' "$*"; }
cd "$C"

step "0. switch compression ON in a TEMP config (hooks go to the temp HOME, never ~/.claude*)"
ctx-optimize config input-compress on 2>&1 | tee "$OUT/config-on.log" | tail -3

step "1. BASELINE: what an agent pulls in without ctx-optimize"
G=gson/src/main/java/com/google/gson/Gson.java
cat -n "$G" > "$OUT/baseline/read_Gson.java.txt"
rg -n toJson --glob '*.java' . > "$OUT/baseline/grep_toJson.txt"
find . -type f -not -path './.git/*' -exec ls -l {} \; > "$OUT/baseline/shell_find_ls.txt"
STUBS="$REPO/demo/cost-of-knowing/experiment/harness/stubs"; mkdir -p "$WORK/jc"
javac -Xlint:all -proc:none --release 11 -d "$WORK/jc" $(find gson/src/main/java "$STUBS" -name '*.java' -not -name module-info.java) > "$OUT/baseline/shell_javac_lint.txt" 2>&1 || true
cp "$HERE/fixtures/screenshot-1920x1080.png" "$OUT/baseline/screenshot-1920x1080.png"
cat > "$OUT/baseline/COMMANDS.txt" <<EOF
read_Gson.java.txt      cat -n $G                      (what a whole-file Read returns)
grep_toJson.txt         rg -n toJson --glob '*.java' .
shell_find_ls.txt       find . -type f -not -path './.git/*' -exec ls -l {} \;
shell_javac_lint.txt    javac -Xlint:all ... all gson main sources + 2 annotation stubs (no Maven on the build machine); output captured, exit code 0 required for the host to let a hook replace it
screenshot-1920x1080.png  generated, synthetic: gson's Gson.java rendered on a dark 1920x1080 canvas (magick), grayscale
EOF
python3 "$HERE/lib/measure.py" baseline read_Gson.java.txt grep_toJson.txt shell_find_ls.txt shell_javac_lint.txt

step "3. TEXT COMPRESSION: the real hook (ctx-optimize hook post-tool) on Claude-shaped payloads, then recover a line"
python3 "$HERE/lib/measure.py" hook "$C" read_Gson.java.txt:Read grep_toJson.txt:Grep shell_find_ls.txt:Bash shell_javac_lint.txt:Bash

step "4. IMAGE: the real pre-tool hook redirects the read to a shrunk copy"
python3 "$HERE/lib/measure.py" image "$OUT/baseline/screenshot-1920x1080.png" "$C"

step "2. CODE GRAPH: build once, then exact queries"
( time ctx-optimize up >/dev/null 2>&1 ) 2> "$OUT/graph/up.time.txt"; grep real "$OUT/graph/up.time.txt" | sed 's/^/graph build wall: /'
python3 "$HERE/lib/measure.py" graph "$C"

step "RESULTS"
python3 "$HERE/lib/table.py" "$OUT"
mkdir -p "$OUT/compress/artifact-copies"; cp "$ST"/artifacts/*.txt "$OUT/compress/artifact-copies/" 2>/dev/null || true
echo; echo "results folder: $OUT"
