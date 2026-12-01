#!/usr/bin/env bash
# Print (default) or run the exact command for one arm.   TASK=2 launch.sh <pair> <A|B> [--run]
# Same model, flags, prompt and settings source for both arms; only (a) the --settings file and (b) CTX_OPTIMIZE_STORE differ.
# Run it from the coordinator's normal shell (it needs the owner's CLAUDE_CONFIG_DIR for login). One headless run per arm.
# TASK=1 is the easy pilot (PROMPT.md, flags as used for pair 1: no --tools/--strict-mcp-config); TASK=2 is the hardened task.
set -eu
PAIR=${1:?pair}; ARM=${2:?A|B}; MODE=${3:---print}; TASK=${TASK:-2}
HERE=$(cd "$(dirname "$0")" && pwd)
EXP_ROOT=${EXP_ROOT:-$HOME/ctxo-ab-exp}
WT="$EXP_ROOT/wt/pair$PAIR-arm$ARM"; RAW="$HERE/raw/pair$PAIR"; mkdir -p "$RAW"
SID_FILE="$RAW/arm$ARM.session"; [ -s "$SID_FILE" ] || uuidgen | tr A-Z a-z > "$SID_FILE"; SID=$(cat "$SID_FILE")
if [ "$ARM" = A ]; then STORE="$EXP_ROOT/store/pair$PAIR-A.NOT-A-DIRECTORY"; else STORE="$EXP_ROOT/store/pair$PAIR-B"; fi
SETTINGS="$EXP_ROOT/cfg/pair$PAIR-$ARM.settings.json"
PROMPT_FILE="$RAW/PROMPT.sent.txt"
if [ "$TASK" = 2 ]; then SRC="$HERE/PROMPT-task2.md"; TOOLS="--tools Bash,Read,Edit,Write,Grep,Glob --strict-mcp-config"; else SRC="$HERE/PROMPT.md"; TOOLS=""; fi
awk '/^---$/{n++; next} n==1' "$SRC" > "$PROMPT_FILE"
CMD="cd '$WT' && env EXP_TOOLS='$EXP_ROOT/tools' CTX_OPTIMIZE_STORE='$STORE' command claude -p \"\$(cat '$PROMPT_FILE')\" --model sonnet --setting-sources project --settings '$SETTINGS' $TOOLS --dangerously-skip-permissions --session-id $SID --output-format stream-json --verbose < /dev/null > '$RAW/arm$ARM.stream.jsonl' 2> '$RAW/arm$ARM.stderr.txt'; echo \"arm $ARM exit=\$?\" >> '$RAW/launch.log'"
if [ "$MODE" = --run ]; then date -u +"%FT%TZ arm $ARM start (task $TASK)" >> "$RAW/launch.log"; exec bash -c "$CMD"; else echo "$CMD"; fi
