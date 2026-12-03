#!/bin/sh
# Install tesseract (English) for ctx-optimize image OCR on Linux, then point ctx-optimize at it.
# macOS and Windows need nothing: they use the OS's own OCR.
# Usage: sh install-ocr.sh            (asks sudo only for the package install)
#        OCR_LANGS="eng deu" sh install-ocr.sh
set -eu
LANGS=${OCR_LANGS:-eng}
say() { printf 'ctx-optimize ocr: %s\n' "$*"; }
SUDO=""; [ "$(id -u)" -eq 0 ] || SUDO="sudo"

case "$(uname -s)" in
  Darwin) say "macOS uses Apple Vision OCR built in; nothing to install."; exit 0 ;;
  Linux) ;;
  *) say "unsupported OS $(uname -s); on Windows nothing is needed"; exit 1 ;;
esac
if grep -qi microsoft /proc/version 2>/dev/null && [ -z "${OCR_FORCE_TESSERACT:-}" ]; then
  say "WSL detected: ctx-optimize uses WINDOWS OCR here (through aos.exe on the Windows side); nothing to install in Linux."
  say "check it with: ctx-optimize config input-compress image ocr-check   (OCR_FORCE_TESSERACT=1 to install tesseract anyway)"
  exit 0
fi

if command -v tesseract >/dev/null 2>&1; then
  say "tesseract already installed: $(tesseract --version 2>&1 | head -1)"
else
  pk=""
  if command -v apt-get >/dev/null 2>&1; then
    pk="apt"; $SUDO apt-get update -qq
    $SUDO env DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends tesseract-ocr $(for l in $LANGS; do printf 'tesseract-ocr-%s ' "$l"; done)
  elif command -v dnf >/dev/null 2>&1; then
    pk="dnf"; $SUDO dnf install -y -q tesseract $(for l in $LANGS; do [ "$l" = eng ] && printf 'tesseract-langpack-eng ' || printf 'tesseract-langpack-%s ' "$l"; done)
  elif command -v yum >/dev/null 2>&1; then
    pk="yum"; $SUDO yum install -y -q tesseract
  elif command -v apk >/dev/null 2>&1; then
    pk="apk"; $SUDO apk add --no-cache -q tesseract-ocr $(for l in $LANGS; do printf 'tesseract-ocr-data-%s ' "$l"; done)
  elif command -v pacman >/dev/null 2>&1; then
    pk="pacman"; $SUDO pacman -Sy --noconfirm --needed tesseract $(for l in $LANGS; do printf 'tesseract-data-%s ' "$l"; done)
  elif command -v zypper >/dev/null 2>&1; then
    pk="zypper"; $SUDO zypper -n -q install tesseract-ocr $(for l in $LANGS; do printf 'tesseract-ocr-traineddata-%s ' "$(echo "$l" | sed 's/eng/english/')"; done)
  else
    say "no supported package manager (apt, dnf, yum, apk, pacman, zypper); install tesseract yourself"; exit 1
  fi
  say "installed with $pk: $(tesseract --version 2>&1 | head -1)"
fi

for l in $LANGS; do
  tesseract --list-langs 2>/dev/null | grep -qx "$l" || { say "language '$l' missing after install"; exit 1; }
done

if command -v ctx-optimize >/dev/null 2>&1; then
  ctx-optimize config compress.image_ocr_command "tesseract {{file}} - tsv" >/dev/null 2>&1 \
    && ctx-optimize config compress.image_ocr_format tesseract-tsv >/dev/null 2>&1 \
    && { [ -z "${OCR_FORCE_TESSERACT:-}" ] || ctx-optimize config compress.image_ocr_engine command >/dev/null 2>&1; } \
    && ctx-optimize config input-compress image ocr-check \
    || say "ctx-optimize is older than image OCR; after upgrading run: ctx-optimize config input-compress image ocr-check"
else
  say "done. Install ctx-optimize, then run: ctx-optimize config input-compress image ocr-check"
fi
