#!/bin/sh
# Spike #35: log every hook payload (stdin) to $HOOKLOG, then run the real hook unchanged.
# usage: hookwrap.sh <ctx-optimize hook args...>
in=$(cat)
printf '{"_hook":"%s","p":%s}\n' "$1" "${in:-null}" >> "${HOOKLOG:-/dev/null}"
printf '%s' "$in" | ctx-optimize hook "$@"
