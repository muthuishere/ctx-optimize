#!/usr/bin/env bash
# ADR 54 e2e (dev-only; not in task ci): the catch-all compress hook against REAL agents, MCP + Grep on both hosts.
# Runs inside the klark session KLARK_SESSION (default ctx-optimize0test): one throwaway workspace per host.
# Hooks come from the REAL installer (install --claude/--devin --compress into a temp HOME / XDG), pointing at the
# binary built from this worktree. Assertions read files on disk (artifacts + compress.ndjson), never prose.
# Needs: klark, claude (haiku), devin (free plan), go, python3. Cost: ~2 cheap sessions.
# Usage: bash e2e/compress/run.sh            (both hosts)
#        HOSTS=claude bash e2e/compress/run.sh
set -u
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-cmp.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
KS=${KLARK_SESSION:-ctx-optimize0test}; HOSTS=${HOSTS:-"claude devin"}
BIN="$WORK/bin/ctx-optimize"; OUT="$REPO/e2e/results/compress-$(date +%Y-%m-%d)-$$.md"
mkdir -p "$WORK/bin" "$(dirname "$OUT")"
pass=0; fail=0
log() { printf '%s\n' "$*" | tee -a "$OUT"; }
ok() { pass=$((pass+1)); log "- PASS $1"; }
no() { fail=$((fail+1)); log "- FAIL $1"; }
k() { klark --session "$KS" "$@"; }
log "# compress-all-tools e2e $(date -u +%FT%TZ)  commit $(cd "$REPO" && git rev-parse --short HEAD)  work $WORK"
(cd "$REPO" && go build -o "$BIN" ./cmd/ctx-optimize) || { log "build failed"; exit 1; }

# hook configs from the real installer, in a throwaway HOME and XDG_CONFIG_HOME
H="$WORK/home"; X="$WORK/xdg"; mkdir -p "$H" "$X"
HOME="$H" XDG_CONFIG_HOME="$X" CTX_OPTIMIZE_STORE="$WORK/inst" "$BIN" install --claude --devin --compress >"$WORK/install.log" 2>&1
# the pane's shell rc puts an installed ctx-optimize ahead of PATH: pin the hook to the binary built here
sed "s#ctx-optimize hook #$BIN hook #g" "$H/.claude/settings.json" > "$WORK/claude-settings.json" 2>/dev/null
grep -q '"matcher": "\*"' "$WORK/claude-settings.json" && ok "installer wrote the catch-all matcher for Claude" || no "claude settings: $(cat "$WORK/install.log" | head -3)"
grep -q '"matcher": "\*"' "$X/devin/config.json" && ok "installer wrote the catch-all matcher for Devin" || no "devin config"

# fixture: a repo with a big log for Grep, and the MCP server
FX="$WORK/fx"; mkdir -p "$FX/src"; (cd "$FX" && git init -q)
python3 - "$FX/src/data.log" <<'PY'
import sys
open(sys.argv[1], "w").write("".join("NEEDLE-%d match line from the fixture log with padding padding padding padding padding padding\n" % i for i in range(1, 2001)))
PY
cat > "$WORK/mcp.json" <<EOF
{"mcpServers": {"e2ebig": {"command": "python3", "args": ["$HERE/mcp_server.py"]}}}
EOF
BIN="$BIN" python3 - "$X/devin/config.json" "$WORK/devin-cfg.json" "$HERE/mcp_server.py" <<'PY'
import json, os, sys
c = json.loads(open(sys.argv[1]).read().replace("ctx-optimize hook ", os.environ["BIN"] + " hook ")); c["mcpServers"] = {"e2ebig": {"command": "python3", "args": [sys.argv[3]]}}
c["skip_workspace_trust"] = True
json.dump(c, open(sys.argv[2], "w"))
PY
(cd "$FX" && devin mcp add e2ebig --scope local -- python3 "$HERE/mcp_server.py" >/dev/null 2>&1)  # .devin/mcp_config.local.json in the fixture

start_agent() { # $1 pane $2 host
  local P=$1
  if [ "$2" = claude ]; then
    k pane run "$P" "claude --model haiku --setting-sources project --settings $WORK/claude-settings.json --mcp-config $WORK/mcp.json --strict-mcp-config --session-id $(uuidgen | tr A-Z a-z)" >/dev/null 2>&1; sleep 5
  else
    k agent start a --kind devin --pane "$P" -- --config "$WORK/devin-cfg.json" --permission-mode dangerous >/dev/null 2>&1
  fi
  sleep 3
  local i scr
  for i in 1 2 3 4; do
    scr=$(k agent read "$P" --lines 40 2>/dev/null)
    if echo "$scr" | grep -q "Yes, I accept"; then k agent send-keys "$P" Down >/dev/null; sleep 1; k agent send-keys "$P" Enter >/dev/null; sleep 4
    elif echo "$scr" | grep -qi "trust this folder\|trust the files"; then k agent send-keys "$P" Down >/dev/null; sleep 1; k agent send-keys "$P" Enter >/dev/null; sleep 4
    elif echo "$scr" | grep -qi "new MCP server\|Use this and all future"; then k agent send-keys "$P" Enter >/dev/null; sleep 4
    else break; fi
  done
  k agent wait "$P" --until idle --timeout 60000 >/dev/null 2>&1
}
kprompt() { local o i; for i in 1 2 3 4; do o=$(k agent prompt "$@" 2>&1); echo "$o" >> "$WORK/k.log"; echo "$o" | grep -q agent_not_found || return 0; sleep 6; done; }

for host in $HOSTS; do
  log "## $host"
  ST="$WORK/store-$host"; mkdir -p "$ST"
  NP=$(k workspace create --cwd "$FX" --label "cmp-$host" --no-focus --env "CTX_OPTIMIZE_STORE=$ST" --env "PATH=$WORK/bin:$PATH" 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
  [ -n "$NP" ] || { no "$host: no pane"; continue; }
  start_agent "$NP" "$host"
  GREP="the Grep tool (if it is deferred, load it with ToolSearch first; do not use Bash)"; [ "$host" = devin ] && GREP="your grep tool"
  TN="the MCP tool mid_text from server e2ebig"; [ "$host" = devin ] && TN="the tool mcp__e2ebig__mid_text (call it directly; do not list MCP servers)"
  kprompt "$NP" "Do these in order, no commentary: 1) call $TN; 2) call huge_text (same server); 3) call big_json (same server); 4) use $GREP with pattern NEEDLE- on src/data.log showing matching lines (content mode). Then reply only DONE." --wait --timeout 240000
  sleep 3
  k agent prompt "$NP" /exit >/dev/null 2>&1; sleep 2
  S="$ST/compress.ndjson"
  count() { python3 - "$S" "$1" "$2" <<'PY'
import json, sys
n = 0
for l in open(sys.argv[1]) if __import__("os").path.exists(sys.argv[1]) else []:
    e = json.loads(l)
    if e.get("kind") == "decision" and e.get("outcome") == "compressed" and e.get("tool", "") in sys.argv[2].split(",") and e.get("host") == sys.argv[3]:
        n += 1
print(n)
PY
  }
  [ "$(count mcp "$host")" -ge 2 ] && ok "$host: >=2 MCP results compressed (mid inline + huge/overflow)" || no "$host: MCP compressed=$(count mcp "$host")"
  if [ "$(count Grep,grep "$host")" -ge 1 ]; then ok "$host: Grep result compressed"
  elif ! grep -q '"tool":"[Gg]rep"' "$S" 2>/dev/null; then log "- SKIP $host: the model never called the Grep tool (hook not exercised)"
  else no "$host: Grep decided but not compressed"; fi
  h=$(grep -l "HUGE-ROW-3000 " "$ST"/artifacts/*.txt 2>/dev/null | head -1)
  [ -n "$h" ] && [ "$(grep -c HUGE-ROW- "$h")" -ge 5000 ] && ok "$host: huge_text artifact holds $(grep -c HUGE-ROW- "$h") rows" || no "$host: huge artifact ($(grep -c HUGE-ROW- "$h" 2>/dev/null) rows)"
  [ -n "$h" ] && CTX_OPTIMIZE_STORE="$ST" "$BIN" read-lines "$h" --from 3000 --to 3000 2>/dev/null | grep -q "HUGE-ROW-3000 " && ok "$host: read-lines reaches the middle" || no "$host: read-lines"
  pj=$(ls "$ST"/artifacts/*.pretty.json 2>/dev/null | head -1)
  [ -n "$pj" ] && CTX_OPTIMIZE_STORE="$ST" "$BIN" read-lines "$pj" --from 5000 --to 5001 2>/dev/null | grep -q "5000 | " && ok "$host: big_json pretty sidecar readable in the middle" || no "$host: big_json sidecar"
  grep -q '"outcome":"compressed"' "$S" 2>/dev/null && python3 - "$S" >> "$OUT" <<'PY'
import json, sys
rows = {}
for l in open(sys.argv[1]):
    e = json.loads(l)
    if e.get("kind") != "decision": continue
    r = rows.setdefault((e["host"], e["tool"], e["outcome"], e.get("reason", "")), [0, 0, 0]); r[0] += 1; r[1] += e.get("bytes_in", 0); r[2] += e.get("bytes_out", 0)
print("\n| host | tool | outcome | reason | calls | bytes in | bytes out |\n|---|---|---|---|---|---|---|")
for (h, t, o, why), (n, bi, bo) in sorted(rows.items()): print("| %s | %s | %s | %s | %d | %d | %d |" % (h, t, o, why, n, bi, bo))
PY
  k workspace close "${NP%%:*}" >/dev/null 2>&1
done
log ""; log "pass=$pass fail=$fail  (results: $OUT)"
[ "$fail" = 0 ]
