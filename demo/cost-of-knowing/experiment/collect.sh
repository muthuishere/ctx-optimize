#!/usr/bin/env bash
# After an arm finished (or while it runs, via --poll): grade its worktree and write the usage report from the transcript.
# collect.sh <pair> <A|B>     env: EXP_ROOT, CLAUDE_CONFIG_DIR (where the transcript was written; default as in the coordinator's shell)
set -eu
PAIR=${1:?}; ARM=${2:?}; HERE=$(cd "$(dirname "$0")" && pwd); EXP_ROOT=${EXP_ROOT:-$HOME/ctxo-ab-exp}
WT="$EXP_ROOT/wt/pair$PAIR-arm$ARM"; RAW="$HERE/raw/pair$PAIR"; SID=$(cat "$RAW/arm$ARM.session")
git -C "$WT" diff > "$RAW/arm$ARM.diff.patch"; git -C "$WT" status --short > "$RAW/arm$ARM.status.txt"
TASK=${TASK:-2} bash "$HERE/grader/grade.sh" "$WT" "$RAW/arm$ARM.grade.json" > "$RAW/arm$ARM.grade.log" 2>&1 || true
python3 "$HERE/usage-report/usage_report.py" --session "$SID" ${CLAUDE_CONFIG_DIR:+--config-dir "$CLAUDE_CONFIG_DIR"} --label "pair$PAIR arm$ARM" \
  --grade "$RAW/arm$ARM.grade.json" --json "$RAW/arm$ARM.usage.json" --md "$RAW/arm$ARM.usage.md"
