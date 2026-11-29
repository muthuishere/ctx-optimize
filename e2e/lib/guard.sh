# Sourced FIRST by every e2e runner (. "$(dirname "$0")/../lib/guard.sh"). Host-side ctx-optimize commands (install, config, uninstall)
# resolve Claude's settings at $CLAUDE_CONFIG_DIR/settings.json when that variable is set, else $HOME/.claude/settings.json. A runner
# that only swaps HOME while the shell still carries the owner's CLAUDE_CONFIG_DIR would write the owner's REAL settings (2026-11-29
# incident). So: remember the inherited value, then pin CLAUDE_CONFIG_DIR to a directory under the runner's temp tree and refuse to
# start if that directory is, or is the same inode as, a real config directory.
CTXO_REAL_CCD="${CLAUDE_CONFIG_DIR:-}"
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
