# Sourced FIRST by every e2e runner (. "$(dirname "$0")/../lib/guard.sh"). Two jobs.
#
# 1) Keep host-side ctx-optimize commands (install, config, uninstall) off the owner's machine. They resolve Claude's settings at
#    $CLAUDE_CONFIG_DIR/settings.json when that variable is set, else $HOME/.claude/settings.json; a runner that only swapped HOME
#    while the shell still carried the owner's CLAUDE_CONFIG_DIR wrote the owner's REAL settings (2026-11-29 incident). So
#    ctxo_pin_claude_dir pins CLAUDE_CONFIG_DIR under the runner's temp tree and refuses a real config dir.
# 2) Make "a test touched the owner's real config" impossible to miss and impossible to cause by an empty variable
#    (2026-11-30 incident: the real ~/ctxoptimize/config.json flipped to off during a run; an unset or EMPTY CTX_OPTIMIZE_STORE
#    silently falls back to ~/ctxoptimize). Every binary call goes through ctxo_run / ctxo_store_run, which refuse an
#    empty store or one outside the runner's temp tree. A tripwire records the real files at start, watches them while the run
#    goes on (naming the cell that was running when one moved) and fails the run at exit if any changed.
#
# Runners: call ctxo_cell "<name>" when a cell starts, and end their EXIT trap with: ctxo_guard_finish "$ctxo_rc" (take ctxo_rc=$?
# as the FIRST statement of the trap). A runner with no trap of its own uses: trap 'ctxo_guard_finish $?' EXIT
CTXO_REAL_HOME="$HOME"
CTXO_REAL_CCD="${CLAUDE_CONFIG_DIR:-}"
CTXO_REAL_COPILOT="${COPILOT_HOME:-$HOME/.copilot}"
CTXO_GUARD_DIR=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-guard.XXXXXX") || exit 2
CTXO_PARENT=$$
: > "$CTXO_GUARD_DIR/cell"

ctxo_pin_claude_dir() { # $1 = directory under the runner's temp HOME (the same place the default would resolve to)
  local d=$1 rd
  mkdir -p "$d" || exit 2
  case "$d" in "${WORK:-/nonexistent}"/*) ;; *) echo "guard: $d is not under the runner's temp dir ${WORK:-<unset>}; refusing to start" >&2; exit 2;; esac
  for rd in "$CTXO_REAL_CCD" "$HOME/.claude" "$HOME/.claude-cys"; do
    [ -n "$rd" ] && [ -e "$rd" ] && [ "$d" -ef "$rd" ] && { echo "guard: CLAUDE_CONFIG_DIR $d is a real Claude config dir ($rd); refusing to start" >&2; exit 2; }
    [ -n "$rd" ] && [ "$d" = "$rd" ] && { echo "guard: CLAUDE_CONFIG_DIR $d equals a real config dir; refusing to start" >&2; exit 2; }
  done
  export CLAUDE_CONFIG_DIR="$d"
}

# ctxo_pin_copilot_dir: the same pin for GitHub Copilot CLI. `install --copilot`, `config input-compress on`, `delegate copilot on` and
# `uninstall` write under $COPILOT_HOME/{hooks,agents} (default $HOME/.copilot); a shell that exports COPILOT_HOME would send them to the
# owner's real Copilot config. Pins it under the runner's temp tree and refuses a real one.
ctxo_pin_copilot_dir() { # $1 = directory under the runner's temp HOME
  local d=$1
  mkdir -p "$d" || exit 2
  case "$d" in "${WORK:-/nonexistent}"/*) ;; *) echo "guard: $d is not under the runner's temp dir ${WORK:-<unset>}; refusing to start" >&2; exit 2;; esac
  [ -e "$CTXO_REAL_COPILOT" ] && [ "$d" -ef "$CTXO_REAL_COPILOT" ] && { echo "guard: COPILOT_HOME $d is the real Copilot config dir ($CTXO_REAL_COPILOT); refusing to start" >&2; exit 2; }
  export COPILOT_HOME="$d"
}

# ctxo_inside LABEL PATH: PATH must be non-empty and under the runner's temp dir $WORK (and never the real home's ctxoptimize).
ctxo_inside() {
  local label=$1 p=${2:-}
  [ -n "${WORK:-}" ] || { echo "guard: WORK is not set before $label was used; refusing" >&2; return 97; }
  [ -n "$p" ] || { echo "guard: $label is EMPTY (an empty CTX_OPTIMIZE_STORE falls back to the real ~/ctxoptimize); refusing: cell=$(cat "$CTXO_GUARD_DIR/cell" 2>/dev/null)" >&2; return 97; }
  case "$p" in "$WORK"/*) ;; *) echo "guard: $label=$p is outside the runner's temp dir $WORK; refusing: cell=$(cat "$CTXO_GUARD_DIR/cell" 2>/dev/null)" >&2; return 97;; esac
  case "$p" in "$CTXO_REAL_HOME/ctxoptimize"|"$CTXO_REAL_HOME/ctxoptimize"/*) echo "guard: $label=$p is the real store; refusing" >&2; return 97;; esac
}
# ctxo_store_check STORE: the check for a call that only needs a store (read-lines, usage, status)
ctxo_store_check() { ctxo_inside "CTX_OPTIMIZE_STORE" "${1:-}"; }
# ctxo_run STORE HOME XDG CMD...: the ONE way a runner calls the binary with a pinned machine (install, config, uninstall).
ctxo_run() {
  local st=${1:-} hm=${2:-} xd=${3:-}; [ $# -ge 4 ] || { echo "guard: ctxo_run needs STORE HOME XDG CMD" >&2; return 97; }
  shift 3
  ctxo_inside CTX_OPTIMIZE_STORE "$st" && ctxo_inside HOME "$hm" && ctxo_inside XDG_CONFIG_HOME "$xd" || return 97
  printf '%s run store=%s %s\n' "$(cat "$CTXO_GUARD_DIR/cell" 2>/dev/null)" "$st" "${*:2:2}" >> "$CTXO_GUARD_DIR/calls.log"
  [ -z "${CLAUDE_CONFIG_DIR:-}" ] || ctxo_inside CLAUDE_CONFIG_DIR "$CLAUDE_CONFIG_DIR" || return 97
  [ -z "${COPILOT_HOME:-}" ] || ctxo_inside COPILOT_HOME "$COPILOT_HOME" || return 97
  env HOME="$hm" XDG_CONFIG_HOME="$xd" CTX_OPTIMIZE_STORE="$st" "$@"
}
# ctxo_store_run STORE CMD...: same, store only (HOME stays as the runner has it)
ctxo_store_run() {
  local st=${1:-}; [ $# -ge 2 ] || { echo "guard: ctxo_store_run needs STORE CMD" >&2; return 97; }
  shift
  ctxo_store_check "$st" || return 97
  printf '%s store-run store=%s %s\n' "$(cat "$CTXO_GUARD_DIR/cell" 2>/dev/null)" "$st" "${*:2:2}" >> "$CTXO_GUARD_DIR/calls.log"
  env CTX_OPTIMIZE_STORE="$st" "$@"
}

ctxo_cell() { printf '%s' "$*" > "$CTXO_GUARD_DIR/cell"; }

# What "the owner's real machine" is, as one comparable text: hashes of the global config and every real host config ctx-optimize can
# write (Claude, Devin, Codex hooks, Copilot hooks, OpenCode, the unannounced host's config; `config input-compress on` writes several),
# and the line count of the audit log (it is append-only, so a growing count means a mutation landed).
ctxo_snap() {
  local f s
  for f in "$CTXO_REAL_HOME/ctxoptimize/config.json" "${CTXO_REAL_CCD:+$CTXO_REAL_CCD/settings.json}" "$CTXO_REAL_HOME/.claude/settings.json" \
           "$CTXO_REAL_HOME/.claude-cys/settings.json" "$CTXO_REAL_HOME/.config/devin/config.json" "$CTXO_REAL_HOME/.codex/config.toml" \
           "$CTXO_REAL_HOME/.codex/hooks.json" "$CTXO_REAL_HOME/.karya/karya.json" \
           "$CTXO_REAL_HOME/.copilot/hooks" "$CTXO_REAL_HOME/.config/opencode"; do
    [ -n "$f" ] || continue
    # a directory (copilot hooks, opencode config) hashes its regular files' names and contents, sorted; symlinks are not followed
    if [ -d "$f" ]; then s=$(cd "$f" && find . -type f -not -path '*/node_modules/*' -print 2>/dev/null | LC_ALL=C sort | while IFS= read -r x; do printf '%s ' "$x"; shasum -a 256 < "$x"; done | shasum -a 256 | cut -c1-16)
    elif [ -e "$f" ]; then s=$(shasum -a 256 < "$f" | cut -c1-16); else s=absent; fi
    printf '%s %s\n' "$f" "$s"
  done
  # Copilot CLI: hook and agent files we may write (the research found this gap, G3), by content hash
  for f in "$CTXO_REAL_COPILOT/hooks" "$CTXO_REAL_COPILOT/agents"; do
    if [ -d "$f" ]; then s=$(find "$f" -type f -exec shasum -a 256 {} + 2>/dev/null | sort | shasum -a 256 | cut -c1-16); else s=absent; fi
    printf '%s %s\n' "$f" "$s"
  done
  printf 'audit-lines %s\n' "$(wc -l < "$CTXO_REAL_HOME/ctxoptimize/audit.ndjson" 2>/dev/null | tr -d ' ')"
}
ctxo_snap > "$CTXO_GUARD_DIR/snap0"
CTXO_AUDIT0=$(sed -n 's/^audit-lines //p' "$CTXO_GUARD_DIR/snap0")

# Tripwire: while the runner lives, compare every second; the first change names the cell that was running and the new audit lines.
(
  while kill -0 "$CTXO_PARENT" 2>/dev/null; do
    ctxo_snap > "$CTXO_GUARD_DIR/snapN"
    if ! cmp -s "$CTXO_GUARD_DIR/snap0" "$CTXO_GUARD_DIR/snapN" && ! cmp -s "$CTXO_GUARD_DIR/snapN" "$CTXO_GUARD_DIR/seen" 2>/dev/null; then
      cp "$CTXO_GUARD_DIR/snapN" "$CTXO_GUARD_DIR/seen"
      { printf 'TRIPWIRE %s cell=%s\n' "$(date -u +%FT%TZ)" "$(cat "$CTXO_GUARD_DIR/cell")"; diff "$CTXO_GUARD_DIR/snap0" "$CTXO_GUARD_DIR/snapN"
        tail -n +$((CTXO_AUDIT0 + 1)) "$CTXO_REAL_HOME/ctxoptimize/audit.ndjson" 2>/dev/null | cut -c1-240; } >> "$CTXO_GUARD_DIR/trip.log"
    fi
    sleep 1
  done
) &
CTXO_TRIP=$!

# ctxo_guard_finish [RC]: last thing an EXIT trap does. Prints the verdict; turns a clean exit into exit 3 if the real machine moved.
ctxo_guard_finish() {
  local rc=${1:-0}
  kill "$CTXO_TRIP" 2>/dev/null
  ctxo_snap > "$CTXO_GUARD_DIR/snapN"
  if cmp -s "$CTXO_GUARD_DIR/snap0" "$CTXO_GUARD_DIR/snapN" && [ ! -s "$CTXO_GUARD_DIR/trip.log" ]; then
    echo "guard: real ~/ctxoptimize config, audit log, Claude and Devin settings UNCHANGED ($(sed -n 's/^audit-lines //p' "$CTXO_GUARD_DIR/snapN") audit lines)" >&2
    rm -rf "$CTXO_GUARD_DIR"; return "$rc"
  fi
  echo "guard: FAIL — the owner's REAL machine changed during this run (last cell: $(cat "$CTXO_GUARD_DIR/cell"))" >&2
  diff "$CTXO_GUARD_DIR/snap0" "$CTXO_GUARD_DIR/snapN" >&2
  cat "$CTXO_GUARD_DIR/trip.log" 2>/dev/null >&2
  # Attribution: every binary call THIS run made went through ctxo_run/ctxo_store_run and is listed (with its store) in calls.log,
  # so "not ours" is checkable. On a shared machine other agents also run `ctx-optimize config` (2026-11-30: several agents toggled
  # input-compress off/on around their reads); match the audit timestamps above against their transcripts before blaming the run.
  echo "guard: this run made $(wc -l < "$CTXO_GUARD_DIR/calls.log" 2>/dev/null | tr -d ' ') pinned binary calls; every store they used was under $WORK (refused otherwise): $CTXO_GUARD_DIR/calls.log" >&2
  echo "guard: evidence kept in $CTXO_GUARD_DIR" >&2
  exit 3
}
