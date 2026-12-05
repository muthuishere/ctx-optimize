#!/usr/bin/env bash
# ADR 56 OCR card on WINDOWS (dev-only, not in task ci): the PRODUCT binary (windows/amd64) with Claude Code haiku, through agentbus.
# Nothing is installed on the Windows machine and nothing is deleted there: windows_case.py works in one temp dir and never touches the
# user's real Claude settings or ctx-optimize store. Needs: agentbus (node alive), magick, go, python3.
# Usage: bash e2e/images/run-windows.sh          NODE=muthukumara7b6b KINDS="code color full" REPEAT=3
set -u
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
NODE=${NODE:-muthukumara7b6b}; KINDS=${KINDS:-code color full}; ARCH=${ARCH:-amd64}
W=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-win-e2e.XXXXXX"); OUT="$REPO/e2e/results/images-windows-$(date +%Y-%m-%d)-$$"; RES="$OUT.ndjson"; mkdir -p "$(dirname "$OUT")"; : > "$RES"
agentbus ping "$NODE" >/dev/null 2>&1 || { echo "agentbus node $NODE is not reachable: nothing run"; exit 2; }
( cd "$REPO" && CGO_ENABLED=0 GOOS=windows GOARCH=$ARCH go build -o "$W/ctx-optimize.exe" ./cmd/ctx-optimize ) || exit 1
cp "$HERE/windows_case.py" "$W/"
for rep in $(seq 1 "${REPEAT:-1}"); do for kind in $KINDS; do
  code=$((RANDOM + 1000)); d="$W/$kind-r$rep"; mkdir -p "$d"; cp "$W/ctx-optimize.exe" "$W/windows_case.py" "$d/"
  magick -size 1920x1080 xc:white -fill black -font /System/Library/Fonts/Supplemental/Arial.ttf -pointsize 150 -gravity center -annotate 0 "IMG-$code" \
    -fill red -draw "circle 200,200 260,260" "$d/img.png"
  ( cd "$d" && agentbus run --node "$NODE" --shell python --file ctx-optimize.exe --file img.png --file windows_case.py --script windows_case.py \
      --env KIND=$kind --env CODE=$code --timeout 400 > out.txt 2>&1 )
  python3 - "$d" <<'PY'
import sys, re, os
d = sys.argv[1]; t = open(d + "/out.txt", errors="replace").read()
sec = lambda n: (re.search(r"===%s===\n(.*?)(?====|\Z)" % n, t, re.S) or [None, ""])[1]
os.makedirs(d + "/store", exist_ok=True)
open(d + "/answer.txt", "w").write(sec("ANSWER")); open(d + "/store/compress.ndjson", "w").write(sec("ROWS"))
PY
  python3 "$HERE/ocr_assert.py" windows-claude "$kind" "$d/store" "$code" "$d/answer.txt" "[]" "" >> "$RES" || true
  { echo "== windows $kind"; cat "$d/out.txt"; } >> "$OUT.out.txt"
  echo "done windows $kind (run $rep): $(tail -1 "$RES")"
done; done
python3 - "$RES" <<'PY' | tee "$OUT.md"
import json, sys
print("| host | case | verdict | card rows | variants read | OCR lines | recommended % | engine | OCR ms | failures |")
print("|---|---|---|---|---|---|---|---|---|---|")
for l in open(sys.argv[1]):
    r = json.loads(l)
    print("| %s | %s | %s | %d | %s | %s | %s | %s | %s | %s |" % (r["host"], r["case"], "PASS" if r["pass"] else "FAIL", r["card_rows"], r["variants_read"], r["ocr_lines"], r["rec_pct"], r["engine"], r["ms"], "; ".join(r["fails"]) or "-"))
PY
echo "full output: $OUT.out.txt"
