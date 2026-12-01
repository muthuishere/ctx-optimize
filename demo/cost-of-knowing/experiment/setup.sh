#!/usr/bin/env bash
# Build one matched pair of arms: two klark worktrees of the SAME pinned gson commit, one OFF and one ON.
# usage: setup.sh <pair-number>      env: EXP_ROOT (default ~/ctxo-ab-exp)  ARENA (default the pinned local gson clone)
# Never touches the owner's real ~/.claude*, ~/.config/devin, ~/ctxoptimize: every ctx-optimize call goes through the e2e guard
# with HOME / XDG_CONFIG_HOME / CLAUDE_CONFIG_DIR / CTX_OPTIMIZE_STORE pinned under EXP_ROOT.
set -eu
PAIR=${1:?pair number}
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../../.." && pwd)
EXP_ROOT=${EXP_ROOT:-$HOME/ctxo-ab-exp}; mkdir -p "$EXP_ROOT"; WORK=$(cd "$EXP_ROOT" && pwd -P); export WORK
ARENA=${ARENA:-$HOME/ctx-bench-arena/multilang/corpora/java-gson}
SHA=828a97be0f8d58108b140b77df8dc76b657f4a87
. "$REPO/e2e/lib/guard.sh"; trap 'ctxo_guard_finish $?' EXIT
CLONE="$WORK/gson-origin"
if [ ! -d "$CLONE/.git" ]; then git clone -q --no-hardlinks "$ARENA" "$CLONE"; fi
[ "$(git -C "$CLONE" rev-parse "$SHA^{commit}")" = "$SHA" ] || { echo "pinned commit missing in clone" >&2; exit 2; }
# neutral tools dir both arms may use (compile-with-javac helper); lives outside every worktree
rm -rf "$WORK/tools"; mkdir -p "$WORK/tools"; cp -R "$HERE/harness/." "$WORK/tools/"
mkdir -p "$WORK/cfg" "$WORK/store" "$HERE/raw/pair$PAIR"

for ARM in A B; do
  BR="pair$PAIR-arm$ARM-$([ $ARM = A ] && echo off || echo on)"; WT="$WORK/wt/pair$PAIR-arm$ARM"
  klark worktree create --cwd "$CLONE" --branch "$BR" --base "$SHA" --path "$WT" --label "gson A/B pair$PAIR arm$ARM" --no-focus --trust-repository
  [ "$(git -C "$WT" rev-parse HEAD)" = "$SHA" ] || { echo "arm $ARM not at $SHA" >&2; exit 2; }
done

# ---- ARM A: OFF. No graph store, no hooks, and the store path is a FILE so any ctx-optimize call an agent tries fails loudly.
: > "$WORK/store/pair$PAIR-A.NOT-A-DIRECTORY"
echo '{}' > "$WORK/cfg/pair$PAIR-A.settings.json"

# ---- ARM B: ON. Graph store via ctx-optimize up; text+image compression on for THIS repo only (--project); hooks installed into a
# throwaway config dir, then lifted into the arm's --settings file (the owner's global setting and settings.json stay untouched).
WTB="$WORK/wt/pair$PAIR-armB"; CFG="$WORK/cfg/pair$PAIR-B"; STORE="$WORK/store/pair$PAIR-B"
mkdir -p "$CFG/home" "$CFG/xdg" "$STORE"; ctxo_pin_claude_dir "$CFG/home/.claude"
( cd "$WTB"
  ctxo_run "$STORE" "$CFG/home" "$CFG/xdg" ctx-optimize up
  ctxo_run "$STORE" "$CFG/home" "$CFG/xdg" ctx-optimize config input-compress on --project
  ctxo_run "$STORE" "$CFG/home" "$CFG/xdg" ctx-optimize config
  ctxo_run "$STORE" "$CFG/home" "$CFG/xdg" ctx-optimize status | head -12 )  > "$HERE/raw/pair$PAIR/armB-setup.log" 2>&1
python3 - "$CFG/home/.claude/settings.json" "$WORK/cfg/pair$PAIR-B.settings.json" <<'PY'
import json, sys
s = json.load(open(sys.argv[1])); json.dump({"hooks": s.get("hooks", {})}, open(sys.argv[2], "w"), indent=1)
PY
grep -c ctx-optimize "$WORK/cfg/pair$PAIR-B.settings.json" | sed 's/^/hook entries mentioning ctx-optimize: /'
git -C "$WTB" status --short | sed 's/^/arm B untracked-or-changed: /'
git -C "$WORK/wt/pair$PAIR-armA" status --short | sed 's/^/arm A untracked-or-changed: /'
echo "pair $PAIR ready under $WORK"
