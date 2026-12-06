---
name: ctx-optimize-delegate-host
description: >-
  Configure, inspect, or audit host-native subagent/model routing for the active
  coding agent (Claude Code, Devin, etc.) via ctx-optimize delegate <host>.
---

# ctx-optimize Host Delegation Router

Do **NOT** load instructions for other agent CLIs. Detect the active host first, then read **only** that host's reference file.

## Step 1 — Identify the active host
1. If the user explicitly named a host (e.g. "for devin", "for claude"), use that host.
2. Otherwise detect from the runtime environment:
   - `CLAUDECODE` or `CLAUDE_CODE_ENTRYPOINT` set → **`claude`**
   - `DEVIN_SESSION_ID` or `DEVIN_CLI` set → **`devin`**
   - Or run `ctx-optimize delegate hosts` to see detected CLIs.

## Step 2 — Load ONLY the matching host file
- If `claude` → read `./references/hosts/claude.md`
- If `devin` → read `./references/hosts/devin.md`
- Any other host → tell the user which hosts `ctx-optimize delegate hosts` supports; do not guess config paths.

## Step 3 — Always honor restart reporting
After any `on` or `off` run, check `restart_required` in the command output:
- `restart_required=true` → explicitly tell the user to restart their active agent session.
- `restart_required=false` → explicitly confirm no restart is needed.
