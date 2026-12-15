#!/usr/bin/env bash
# Image-interception e2e (dev-only spike; not in task ci). Same pattern as e2e/aos/run.sh:
# everything runs inside the klark session KLARK_SESSION (default ctx-optimize0test),
# one throwaway workspace per case, real INTERACTIVE agents (Claude haiku, Devin free plan).
# Per case: logging hook on UserPromptSubmit/PreToolUse/PostToolUse/PostToolUseFailure(Claude)/Stop/SessionStart,
# then the final dims the host stored (Claude transcript IHDR / Devin sessions.db) and whether the
# original file came back byte-for-byte (sha256 + mtime). Never stores base64.
# Needs: klark, claude, devin, magick, osascript, python3. Cost: ~24 sessions, haiku ~0.003 USD each, Devin free.
# Techs "product" (ADR 55) use the REAL binary: it is built, `install --claude --devin --compress` writes the hook entries
# into a throwaway HOME, and those are merged with the logging hook; expected final dims 1024x576 on both hosts.
# Usage: bash e2e/images/run.sh               (whole matrix)
#        CASES='claude-tool-.*' bash e2e/images/run.sh   (regex over host-arrival-tech)
set -u
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-img.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
KS=${KLARK_SESSION:-ctx-optimize0test}; CASES=${CASES:-.*}
OUT="$REPO/e2e/results/images-$(date +%Y-%m-%d)-$$"; RES="$OUT.ndjson"; mkdir -p "$(dirname "$OUT")"; : > "$RES"
k() { klark --session "$KS" "$@"; }
log() { printf '%s\n' "$*"; }

# --- clipboard: aos clipboard is text-only (copy/paste/history), so PNG goes through osascript «class PNGf»
CLIP="$WORK/clip"; mkdir -p "$CLIP"
osascript -e 'write (the clipboard as «class PNGf») to (open for access POSIX file "'"$CLIP/orig.png"'" with write permission)' >/dev/null 2>&1
pbpaste > "$CLIP/orig.txt" 2>/dev/null
restore_clip() {
  if [ -s "$CLIP/orig.png" ]; then osascript -e 'set the clipboard to (read (POSIX file "'"$CLIP/orig.png"'") as «class PNGf»)' >/dev/null 2>&1
  else pbcopy < "$CLIP/orig.txt"; fi
}
set_clip_png() { osascript -e 'set the clipboard to (read (POSIX file "'"$1"'") as «class PNGf»)'; }
WSLIST=""
cleanup() { restore_clip; for w in $WSLIST; do k workspace close "$w" >/dev/null 2>&1; done; }
trap 'ctxo_rc=$?; cleanup; ctxo_guard_finish "$ctxo_rc"' EXIT
log "work dir: $WORK"

# --- the REAL product hook (ADR 55): build the binary, let `install --compress` write the hook entries into a
# throwaway HOME / XDG_CONFIG_HOME, and merge them with the logging hook below. Techs named "product" use these.
mkdir -p "$WORK/bin" "$WORK/home" "$WORK/xdg" "$WORK/store"
( cd "$REPO" && go build -o "$WORK/bin/ctx-optimize" ./cmd/ctx-optimize ) || { log "go build failed"; exit 1; }
ctxo_pin_claude_dir "$WORK/home/.claude"
ctxo_run "$WORK/store" "$WORK/home" "$WORK/xdg" "$WORK/bin/ctx-optimize" install --claude --devin --compress --yes >"$WORK/install.log" 2>&1 \
  || { log "install failed:"; cat "$WORK/install.log"; exit 1; }
PRODPATH="$WORK/bin:$PATH"

# --- hook configs (one hook script, every event; Devin has no PostToolUseFailure event)
HOOK="python3 $HERE/hook.py"
python3 - "$WORK" "$HOOK" <<'PY'
import json, sys
w, h = sys.argv[1:3]
def cfg(events): return {e: [{"matcher": "", "hooks": [{"type": "command", "command": h, "timeout": 10}]}] for e in events}
ev = ["UserPromptSubmit", "PreToolUse", "PostToolUse", "Stop", "SessionStart"]
json.dump({"hooks": cfg(ev + ["PostToolUseFailure"])}, open(w + "/claude-settings.json", "w"))
json.dump({"hooks": cfg(ev), "version": 1, "skip_workspace_trust": True}, open(w + "/devin-cfg.json", "w"))
def merged(base, prod_path, dst):  # logging hooks + the hook entries the product's own install wrote
    b = json.load(open(base)); p = json.load(open(prod_path)).get("hooks", {})
    for e, entries in p.items():
        for en in entries:  # the pane's rc files reorder PATH, so pin the freshly built binary by absolute path
            for h in en.get("hooks", []): h["command"] = h["command"].replace("ctx-optimize hook", w + "/bin/ctx-optimize hook", 1)
        b["hooks"].setdefault(e, []).extend(entries)
    json.dump(b, open(dst, "w"))
merged(w + "/claude-settings.json", w + "/home/.claude/settings.json", w + "/claude-settings-product.json")
merged(w + "/devin-cfg.json", w + "/xdg/devin/config.json", w + "/devin-cfg-product.json")
PY

new_pane() { # $1 cwd $2 label, rest = --env args; sets global NP (a subshell would lose WSLIST)
  local cwd=$1 label=$2; shift 2
  NP=$(k workspace create --cwd "$cwd" --label "$label" --no-focus "$@" 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
  WSLIST="$WSLIST ${NP%%:*}"
}
start_agent() { # $1 pane $2 host $3 session-id-or-cfgcopy
  local P=$1
  if [ "$2" = claude ]; then
    # not 'agent start': it drops the agent when a one-time dialog blocks startup; detection happens once the UI is up
    k pane run "$P" "claude --model haiku --setting-sources project --settings $CSET --session-id $3" >/dev/null 2>&1; sleep 4
  else
    # a fresh pane's shell is not ready at once: klark answers agent_pane_busy and starts nothing (the 2026-12-04 Devin "never ran" flakes were
    # exactly this, swallowed by a >/dev/null). Retry the start until it is accepted. The agent name is unique per start: a fixed "a" collides
    # (agent_name_taken) with any other test run in the same klark session.
    local o j; for j in $(seq 1 20); do
      o=$(k agent start "img$$-$RANDOM" --kind devin --pane "$P" -- --config "$3" ${DEVIN_MODEL:+--model "$DEVIN_MODEL"} --permission-mode dangerous 2>&1); echo "$o" >> "$WORK/k.log"
      echo "$o" | grep -q 'agent_pane_busy' || break; sleep 3
    done
  fi
  sleep 3
  local i scr
  for i in 1 2 3 4; do # one-time dialogs (option 1 is "No, exit", so Down+Enter): folder trust, Bypass Permissions accept
    scr=$(k agent read "$P" --lines 40 2>/dev/null)
    if echo "$scr" | grep -q "Yes, I accept"; then k agent send-keys "$P" Down >/dev/null; sleep 1; k agent send-keys "$P" Enter >/dev/null; sleep 4
    elif echo "$scr" | grep -qi "trust this folder\|trust the files"; then k agent send-keys "$P" Down >/dev/null; sleep 1; k agent send-keys "$P" Enter >/dev/null; sleep 4
    else break; fi
  done
  k agent wait "$P" --until idle --timeout 60000 >/dev/null 2>&1
}
kprompt() { # agent detection can lag right after start: retry on agent_not_found; 1 = the agent never accepted the prompt (a harness flake)
  local o i; for i in 1 2 3 4 5 6 7 8; do o=$(k agent prompt "$@" 2>&1); echo "$o" >> "$WORK/k.log"; echo "$o" | grep -q agent_not_found || return 0; sleep 6; done
  return 1
}
fsig() { echo "$(shasum -a 256 "$1" | cut -c1-16)/$(stat -f %m "$1")"; }
wait_event() { # $1 evfile $2 regex $3 secs
  local i; for i in $(seq 1 "$3"); do grep -q "$2" "$1" 2>/dev/null && return 0; sleep 1; done; return 1
}

run_case() { # host arrival tech
  local host=$1 arrival=$2 tech=$3 name="$1-$2-$3"
  echo "$name" | grep -Eq -e "$CASES" || return 0
  local dir="$WORK/cases/$name" ev="$WORK/ev/$name" mode=$tech subst sid cfg key
  mkdir -p "$dir" "$ev"; (cd "$dir" && git init -q 2>/dev/null)
  local sz=1920x1080; [ "$tech" = base_small ] && sz=800x400
  magick -size $sz xc:white -fill black -font /System/Library/Fonts/Supplemental/Arial.ttf -pointsize 150 -gravity center -annotate 0 "IMG-$RANDOM" "$dir/img.png"
  case $tech in pre_card*) magick "$dir/img.png" -fill red -draw "circle 200,200 260,260" "$dir/img.png";; esac
  magick "$dir/img.png" -resize 50% "$WORK/half-$name.png"; echo "not an image" > "$WORK/garbage.txt"
  case $tech in base|base_small|clip_resize|product) mode=none;; esac
  CSET="$WORK/claude-settings.json"; DSET="$WORK/devin-cfg.json"
  [ "$tech" = product ] && { CSET="$WORK/claude-settings-product.json"; DSET="$WORK/devin-cfg-product.json"; }
  subst="$WORK/half-$name.png"; [ "$tech" = swap_fail ] && { subst="$WORK/garbage.txt"; mode=swap; }
  sid=$(uuidgen | tr A-Z a-z); cfg="$WORK/devin-cfg-$name.json"; cp "$DSET" "$cfg"
  key=$sid; [ "$host" = devin ] && key=$cfg
  ctxo_cell "$name"; ctxo_store_check "$WORK/store" || return
  # compression ships dark since v0.18.0: the product cells must opt this throwaway store in or the hook is a pass-through
  [ "$tech" = product ] && { ctxo_run "$WORK/store" "$WORK/home" "$WORK/xdg" "$WORK/bin/ctx-optimize" config input-compress on >>"$WORK/product-optin.log" 2>&1 || log "product opt-in failed: $(head -2 "$WORK/product-optin.log")"; }
  local before; before=$(fsig "$dir/img.png")
  local P; new_pane "$dir" "img-$name" --env "IMG_CASE_DIR=$ev" --env "IMG_MODE=$mode" --env "IMG_SUBST=$subst" --env "IMG_HOST=$host" --env "PATH=$PRODPATH" --env "CTX_OPTIMIZE_STORE=$WORK/store"; P=$NP
  [ -n "$P" ] || { log "SKIP $name (no pane)"; return; }
  start_agent "$P" "$host" "$key"
  local prompt
  case $arrival in
    tool)   prompt="Use your read tool on $dir/img.png and reply with the text in it, briefly.";;
    atpath) prompt="What text is in @$dir/img.png ? Reply briefly.";;
    paste)  prompt="What text is in the pasted image? Reply briefly."
            if [ "$tech" = clip_resize ]; then set_clip_png "$WORK/half-$name.png"; else set_clip_png "$dir/img.png"; fi
            k pane send-keys "$P" ctrl+v >/dev/null; sleep 2;;
  esac
  case $tech in
    pre_card)     prompt="Use your read tool on $dir/img.png and reply with the code written in it, briefly.";;
    pre_card_vis) prompt="Use your read tool on $dir/img.png and tell me the colour of the circle in it, briefly.";;
  esac
  local leftover=n/a
  if [ "$tech" = swap_kill ]; then
    kprompt "$P" "$prompt"
    wait_event "$ev/swapped.flag" 1 90
    pkill -9 -f "$key" 2>/dev/null; sleep 2
    [ "$(fsig "$dir/img.png")" = "$before" ] && leftover=no || leftover=YES
    # sweep: next session of the same host; its SessionStart restores any leftover backup
    if [ "$host" = claude ]; then start_agent "$P" claude "$(uuidgen | tr A-Z a-z)"; else start_agent "$P" devin "$key"; fi; sleep 2
  else
    kprompt "$P" "$prompt" --wait --timeout 150000
    wait_event "$ev/events.ndjson" '"ev": "Stop"' 30
  fi
  local after; after=$(fsig "$dir/img.png")
  if [ "$host" = claude ]; then DIMS=$(python3 "$HERE/dims.py" claude "$sid"); else DIMS=$(python3 "$HERE/dims.py" devin "$dir"); fi
  case $tech in pre_card*) { echo "== $name"; k agent read "$P" --lines 25 2>/dev/null | tail -15; } >> "$OUT.answers.txt";; esac
  k agent prompt "$P" /exit >/dev/null 2>&1; sleep 2
  ORIG=$(magick identify -format "%wx%h" "$WORK/cases/$name/img.png") HOST=$host ARR=$arrival TECH=$tech BEFORE=$before AFTER=$after LEFT=$leftover DIMS="$DIMS" EVF="$ev/events.ndjson" python3 - >> "$RES" <<'PY'
import json, os
evs = []
if os.path.exists(os.environ["EVF"]):
    for l in open(os.environ["EVF"]):
        j = json.loads(l); evs.append(j["ev"] + ("(" + "+".join(j["actions"]) + ")" if j["actions"] else ""))
b, a = os.environ["BEFORE"], os.environ["AFTER"]
print(json.dumps({"host": os.environ["HOST"], "arrival": os.environ["ARR"], "tech": os.environ["TECH"], "orig": os.environ["ORIG"], "dims": json.loads(os.environ["DIMS"] or "[]"),
  "restored": ("yes" if a == b else "NO") + ("" if os.environ["LEFT"] == "n/a" else " (left dirty after kill: " + os.environ["LEFT"] + ")"), "events": evs}))
PY
  [ "$tech" = product ] && log "product copies in store: $(ls "$WORK/store/artifacts/images" 2>/dev/null | wc -l | tr -d ' ') ($(ls "$WORK/store/artifacts/images" 2>/dev/null | tr '\n' ' '))"
  log "done $name"
}

# --- ADR 56: the PRODUCT hook in image-mode ocr, real hosts. One store per case; rows come from the product's own compress.ndjson.
OCRRES="$OUT.ocr.ndjson"; : > "$OCRRES"
# One attempt of one case. rc 75 = HARNESS flake (the agent never took the prompt, so no hook ran): run_ocr_case retries it, because the
# product was never exercised and a FAIL row would blame it. Seen 2026-12-03: devin colour and devin full, 4x agent_not_found, no events at all.
run_ocr_attempt() { # host kind tag try
  local host=$1 kind=$2 name="$1-ocr-$2-$3" try=$4
  local dir="$WORK/cases/$name" ev="$WORK/ev/$name" st="$WORK/store-$name" code=$((RANDOM + 1000)) sid cfg key base
  rm -rf "$dir" "$ev" "$st"   # our own mktemp work dirs: a retry starts from nothing
  mkdir -p "$dir" "$ev" "$st"; (cd "$dir" && git init -q 2>/dev/null)
  magick -size 1920x1080 xc:white -fill black -font /System/Library/Fonts/Supplemental/Arial.ttf -pointsize 150 -gravity center -annotate 0 "IMG-$code" \
    -fill red -draw "circle 200,200 260,260" "$dir/img.png"
  ctxo_cell "$name"; ctxo_store_check "$st" || return
  # dev knob for wording experiments: an override template in THIS case's throwaway store (the product's own override path)
  [ -n "${CARD_TEMPLATE_FILE:-}" ] && cp "$CARD_TEMPLATE_FILE" "$st/image-card.md"
  for kv in "on" "audit on" "image-mode ocr"; do # image + text on, measurement rows on, OCR mode on, all in THIS case's store
    ctxo_run "$st" "$WORK/home" "$WORK/xdg" "$WORK/bin/ctx-optimize" config input-compress $kv >>"$WORK/ocr-config.log" 2>&1 || { log "config $kv failed"; cat "$WORK/ocr-config.log"; return; }
  done
  sid=$(uuidgen | tr A-Z a-z); cfg="$WORK/devin-cfg-$name.json"; cp "$WORK/devin-cfg-product.json" "$cfg"
  CSET="$WORK/claude-settings-product.json"; key=$sid; [ "$host" = devin ] && key=$cfg
  local before; before=$(fsig "$dir/img.png")
  local P; new_pane "$dir" "img-$name" --env "IMG_CASE_DIR=$ev" --env "IMG_MODE=none" --env "IMG_SUBST=" --env "IMG_HOST=$host" --env "PATH=$PRODPATH" --env "CTX_OPTIMIZE_STORE=$st"; P=$NP
  [ -n "$P" ] || { log "SKIP $name (no pane)"; return; }
  start_agent "$P" "$host" "$key"
  local prompt
  case $kind in
    code)  prompt="Use your read tool on $dir/img.png and reply with the code written in it, briefly.";;
    color) prompt="Use your read tool on $dir/img.png and tell me the colour of the circle in it, briefly.";;
    full)  prompt="Use your read tool on $dir/img.png. Then read the full-resolution version of it and reply with the code written in it, briefly.";;
  esac
  if ! kprompt "$P" "$prompt" --wait --timeout 180000 || ! grep -q '"ev": "UserPromptSubmit"' "$ev/events.ndjson" 2>/dev/null; then
    log "HARNESS FLAKE $name (try $try): the agent never ran the prompt"
    { echo "== $name try $try: pane $P"; k agent list 2>&1 | cut -c1-300 | head -12; k agent read "$P" --lines 30 2>&1 | tail -30; } >> "$WORK/flake.log"
    k agent prompt "$P" /exit >/dev/null 2>&1; return 75
  fi
  wait_event "$ev/events.ndjson" '"ev": "Stop"' 30
  if [ "$host" = claude ]; then DIMS=$(python3 "$HERE/dims.py" claude "$sid"); else DIMS=$(python3 "$HERE/dims.py" devin "$dir"); fi
  k agent read "$P" --lines 60 2>/dev/null > "$WORK/answer-$name.txt"; { echo "== $name"; tail -20 "$WORK/answer-$name.txt"; } >> "$OUT.answers.txt"
  k agent prompt "$P" /exit >/dev/null 2>&1; sleep 2
  base=1920; [ "$host" = devin ] && base=1344 # smallest width that still counts as full resolution (Devin caps what it stores itself)
  TRIES=$try python3 "$HERE/ocr_assert.py" "$host" "$kind" "$st" "$code" "$WORK/answer-$name.txt" "$DIMS" "$base" >> "$OCRRES" || true
  [ "$(fsig "$dir/img.png")" = "$before" ] || log "FAIL $name: the user's image changed"
  log "done $name: $(tail -1 "$OCRRES")"
}
run_ocr_case() { # host kind [repeat index]: up to 3 attempts while the harness (not the product) flakes
  local host=$1 kind=$2 rep=${3:-1} t rc=0
  echo "$host-ocr-$kind" | grep -Eq -e "$CASES" || return 0
  for t in 1 2 3; do run_ocr_attempt "$host" "$kind" "r$rep" "$t"; rc=$?; [ "$rc" -ne 75 ] && return 0; done
  python3 - "$host" "$kind" >> "$OCRRES" <<'PY'
import json, sys
print(json.dumps({"host": sys.argv[1], "case": sys.argv[2], "pass": False, "harness": True, "fails": ["HARNESS: the agent never ran the prompt in 3 attempts (not a product result)"],
  "card_rows": 0, "variants_read": [], "stored_dims": [], "ocr_lines": [], "rec_pct": [], "engine": [], "ms": [], "tries": 3}))
PY
}
ocr_table() { python3 - "$OCRRES" <<'PY'
import json, sys
print("| host | case | verdict | tries | card rows | variants read | stored dims | OCR lines | recommended % | engine | OCR ms | failures |")
print("|---|---|---|---|---|---|---|---|---|---|---|---|")
for l in open(sys.argv[1]):
    r = json.loads(l)
    print("| %s | %s | %s | %s | %d | %s | %s | %s | %s | %s | %s | %s |" % (r["host"], r["case"], "HARNESS" if r.get("harness") else "PASS" if r["pass"] else "FAIL", r.get("tries", 1), r["card_rows"], r["variants_read"], r["stored_dims"], r["ocr_lines"], r["rec_pct"], r["engine"], r["ms"], "; ".join(r["fails"]) or "-"))
PY
}
if [ -n "${OCR_ONLY:-}" ]; then
  for i in $(seq 1 "${REPEAT:-1}"); do for host in claude devin; do for kind in code color full; do run_ocr_case $host $kind "$i"; done; done; done
  ocr_table | tee "$OUT.ocr.md"; log "ocr results: $OUT.ocr.md (rows: $OCRRES, answers: $OUT.answers.txt)"; exit 0
fi
if [ -n "${CARD_ONLY:-}" ]; then
  for host in claude devin; do run_case $host tool pre_card; run_case $host tool pre_card_vis; done
  python3 "$HERE/matrix.py" "$RES" | tee "$OUT.md"; log "answers: $OUT.answers.txt"; exit 0
fi
for host in claude devin; do
  run_case $host tool product; run_case $host atpath product  # real product hook: expect 1024x576 (ADR 55)
  for t in base base_small pre_subst post_text pre_deny swap swap_fail swap_kill; do run_case $host tool $t; done
  for t in base base_small ups_swap pre_subst; do run_case $host atpath $t; done
  for t in base base_small clip_resize; do run_case $host paste $t; done
done
python3 "$HERE/matrix.py" "$RES" | tee "$OUT.md"
log "results: $OUT.md (ndjson: $RES)"
