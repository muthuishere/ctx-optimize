#!/usr/bin/env bash
# Gap 4 live proof (ADR 2026-11-28-image-status): Claude haiku and Devin read a 1920x1080 PNG.
# Claude gets the Claude-only product hooks; Devin runs under a throwaway HOME whose ~/.claude/settings.json holds ONLY the
# Claude entry (Devin's own config has no ctx-optimize hook), so its shrink must come from the Read|read matcher.
# Runs only inside the klark session ctx-optimize0test. Same pane helpers as run.sh.
set -u
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-gap4.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
KS=${KLARK_SESSION:-ctx-optimize0test}
k() { klark --session "$KS" "$@"; }
mkdir -p "$WORK/bin" "$WORK/home/.local/share" "$WORK/xdg" "$WORK/store" "$WORK/case"
( cd "$REPO" && go build -o "$WORK/bin/ctx-optimize" ./cmd/ctx-optimize ) || exit 1
# Claude-only install into the throwaway HOME (no --devin: Devin's own config stays free of ctx-optimize)
ctxo_pin_claude_dir "$WORK/home/.claude"
ctxo_run "$WORK/store" "$WORK/home" "$WORK/xdg" "$WORK/bin/ctx-optimize" install --claude --compress --yes >"$WORK/install.log" 2>&1 || { cat "$WORK/install.log"; exit 1; }
sed -i '' "s#ctx-optimize hook#$WORK/bin/ctx-optimize hook#g" "$WORK/home/.claude/settings.json"
ln -s "$HOME/.local/share/devin" "$WORK/home/.local/share/devin"
echo '{"version":1,"skip_workspace_trust":true}' > "$WORK/devin-cfg.json"
magick -size 1920x1080 xc:white -fill black -font /System/Library/Fonts/Supplemental/Arial.ttf -pointsize 150 -gravity center -annotate 0 "IMG-$RANDOM" "$WORK/case/img.png"
(cd "$WORK/case" && git init -q 2>/dev/null)
WSL=""
new_pane() { NP=$(k workspace create --cwd "$1" --label "$2" --no-focus "${@:3}" 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1); WSL="$WSL ${NP%%:*}"; }
trap 'ctxo_rc=$?; for w in $WSL; do k workspace close "$w" >/dev/null 2>&1; done; ctxo_guard_finish "$ctxo_rc"' EXIT
dialogs() { local P=$1 i scr; for i in 1 2 3 4; do scr=$(k agent read "$P" --lines 40 2>/dev/null)
  if echo "$scr" | grep -q "Yes, I accept" || echo "$scr" | grep -qi "trust this folder\|trust the files"; then k agent send-keys "$P" Down >/dev/null; sleep 1; k agent send-keys "$P" Enter >/dev/null; sleep 4; else break; fi; done
  k agent wait "$P" --until idle --timeout 60000 >/dev/null 2>&1; }
kprompt() { local o i; for i in 1 2 3 4; do o=$(k agent prompt "$@" 2>&1); echo "$o" | grep -q agent_not_found || return 0; sleep 6; done; }
PROMPT="Use your read tool on $WORK/case/img.png and reply with the text in it, briefly."
SID=$(uuidgen | tr A-Z a-z)
# --- Claude haiku
new_pane "$WORK/case" gap4-claude --env "PATH=$WORK/bin:$PATH" --env "CTX_OPTIMIZE_STORE=$WORK/store"; P=$NP
k pane run "$P" "claude --model haiku --setting-sources project --settings $WORK/home/.claude/settings.json --session-id $SID" >/dev/null 2>&1; sleep 7; dialogs "$P"
kprompt "$P" "$PROMPT" --wait --timeout 150000; sleep 3
echo "CLAUDE host dims: $(python3 "$HERE/dims.py" claude "$SID")"
k agent prompt "$P" /exit >/dev/null 2>&1; sleep 2
# --- Devin, Claude-only hooks (throwaway HOME)
new_pane "$WORK/case" gap4-devin --env "HOME=$WORK/home" --env "PATH=$WORK/bin:$PATH" --env "CTX_OPTIMIZE_STORE=$WORK/store"; P=$NP
k agent start a --kind devin --pane "$P" -- --config "$WORK/devin-cfg.json" --permission-mode dangerous >/dev/null 2>&1; sleep 4; dialogs "$P"
kprompt "$P" "$PROMPT" --wait --timeout 150000; sleep 3
echo "DEVIN host dims: $(python3 "$HERE/dims.py" devin "$WORK/case")"
k agent prompt "$P" /exit >/dev/null 2>&1; sleep 2
echo "--- copies"; ls -l "$WORK/store/artifacts/images"
echo "--- usage --compress"; ctxo_store_run "$WORK/store" "$WORK/bin/ctx-optimize" usage --compress
echo "--- status"; ctxo_store_run "$WORK/store" "$WORK/bin/ctx-optimize" status 2>&1 | grep -i 'shrunk\|saved outputs'
echo "--- raw rows"; grep '"image"' "$WORK/store/compress.ndjson"
echo "work: $WORK"
