#!/usr/bin/env bash
# ADR 2026-12-06-shunt-gate FAILURE-PATH e2e (dev-only; not in task ci): the gate must never hurt a session. Four real Claude haiku cells,
# each with the gate ON and something broken; every cell must still finish the task (answer.txt correct) and the lead must never be
# blocked:
#   f-noworker  : no ctx-scout anywhere the hook looks (hook runs with an empty CLAUDE_CONFIG_DIR, no project agents)  -> allowed, reason no-worker
#   f-nobinary  : the hook command points at a binary that does not exist                                              -> Claude reports a non-blocking hook error, the Read runs
#   f-badconfig : the store config.json is not JSON                                                                    -> mode unreadable = off, nothing denied
#   f-subagent  : the lead is TOLD to use the ctx-scout subagent for the whole read; the subagent's own whole Read of the big file must
#                 not be blocked (hook input carries agent_id) and the probe records whether Claude Code really sends agent_id/agent_type
#   f-toolerror : the prompt makes the model Read a file that does not exist before the real one                       -> the failed Read is not gated; the task still completes
# Runs ONLY in the klark session ctx-optimize-test (export KLARK_SESSION=ctx-optimize-test; any other value is refused).
# Usage: KLARK_SESSION=ctx-optimize-test bash e2e/shunt/failures.sh      (REPS=1 default)
set -u
[ "${KLARK_SESSION:-}" = ctx-optimize-test ] || { echo "refusing: export KLARK_SESSION=ctx-optimize-test (real-host tests run only there)" >&2; exit 2; }
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-shunt.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
KS=$KLARK_SESSION; REPS=${REPS:-1}; ARMS=${ARMS:-"f-noworker f-nobinary f-badconfig f-toolerror f-subagent"}
P_IN=${P_IN:-1.0}; P_OUT=${P_OUT:-5.0}; P_CW=${P_CW:-}; P_CR=${P_CR:-}
trap 'ctxo_guard_finish $?' EXIT
OUT="$REPO/e2e/results/shunt-failures-$(date +%Y-%m-%d)-$$.md"; mkdir -p "$(dirname "$OUT")" "$WORK/ws"
RES="$WORK/results.tsv"; : > "$RES"
log() { printf '%s\n' "$*" | tee -a "$OUT"; }
k() { klark --session "$KS" "$@"; }
log "# shunt gate failure-path e2e $(date -u +%FT%TZ)  worktree $(cd "$REPO" && git rev-parse --short HEAD)  work $WORK"
log "uptime: $(uptime | sed 's/^ *//')"
log "claude $(claude --version 2>/dev/null | head -1) · reps=$REPS arms=$ARMS · prices per MTok in=$P_IN out=$P_OUT cw=${P_CW:-1.25*in} cr=${P_CR:-0.1*in} (assumptions, check against the current list)"

# ---- one binary, built from this worktree ----
mkdir -p "$WORK/bin"; (cd "$REPO" && go build -o "$WORK/bin/ctx-optimize" ./cmd/ctx-optimize) || { log "build failed"; exit 1; }
B="$WORK/bin/ctx-optimize"

# ---- the fixture: this repo's HEAD, minus everything that could answer without reading the big files ----
mkdir -p "$WORK/fixture"; (cd "$REPO" && git archive HEAD | tar -x -C "$WORK/fixture") || { log "archive failed"; exit 1; }
(cd "$WORK/fixture" && rm -rf .ctxoptimize .claude CLAUDE.md AGENTS.md openspec docs e2e benchmarks CHANGELOG.md README.md)
for f in internal/app/hook.go internal/app/config_switches.go internal/app/app.go; do
  log "- fixture $f: $(wc -l < "$WORK/fixture/$f" | tr -d ' ') lines, $(wc -c < "$WORK/fixture/$f" | tr -d ' ') bytes"
done

# ---- per-arm machine: store, ctx-scout role, hooks (real installer, throwaway HOME/XDG/CLAUDE_CONFIG_DIR) ----
setup_arm() { # $1 arm
  local a=$1 d="$WORK/arm-$1"; local H="$d/home" X="$d/xdg" ST="$d/store"
  mkdir -p "$H" "$X" "$ST"; ctxo_pin_claude_dir "$d/ccd"; ctxo_cell "setup-$a"
  { ctxo_run "$ST" "$H" "$X" "$B" delegate claude on --subagent-model haiku
    ctxo_run "$ST" "$H" "$X" "$B" config input-compress audit on
    ctxo_run "$ST" "$H" "$X" "$B" config input-compress shunt-mode route
  } > "$d/install.log" 2>&1
  case "$a" in
    f-noworker) mkdir -p "$d/emptyccd"; sed "s#ctx-optimize hook #env CLAUDE_CONFIG_DIR=$d/emptyccd CTX_OPTIMIZE_STORE=${ST} $B hook #g" "$d/ccd/settings.json" > "$d/claude-settings.json" ;;
    f-nobinary) sed "s#ctx-optimize hook shunt#/nonexistent/ctx-optimize hook shunt#; s#ctx-optimize hook \([a-z-]*\)#env CTX_OPTIMIZE_STORE=${ST} $B hook \1#g" "$d/ccd/settings.json" > "$d/claude-settings.json" ;;
    *) sed "s#ctx-optimize hook #env CTX_OPTIMIZE_STORE=${ST} $B hook #g" "$d/ccd/settings.json" > "$d/claude-settings.json" ;;
  esac
  local gate_in=no; grep -q 'hook shunt' "$d/claude-settings.json" && gate_in=yes
  [ "$a" = f-badconfig ] && echo '{{{ not json' > "$d/store/config.json.bad"
  local mode; mode=$(ctxo_run "$ST" "$H" "$X" "$B" config input-compress shunt-mode 2>/dev/null | tr -d ' \n')
  [ -f "$d/ccd/agents/ctx-scout.md" ] && [ -s "$d/claude-settings.json" ] \
    && log "- arm $a: ctx-scout installed, gate hook in settings=$gate_in, shunt-mode=${mode:-?}" || log "- arm $a: SETUP FAILED: $(head -3 "$d/install.log")"
  [ "$gate_in" != yes ] && log "  !! arm $a has no gate hook"
}
for a in $ARMS; do setup_arm "$a"; done
if [ "${SETUP_ONLY:-}" = 1 ]; then log "SETUP_ONLY: stopping before any host run. work dir: $WORK"; exit 0; fi
k workspace list >/dev/null 2>&1 || { log "BLOCKER: klark session $KS is not running (this script never starts it): $(k workspace list 2>&1 | head -c 300)"; exit 4; }

PROMPT="In internal/app/hook.go, which Go function does the 'hook pre-tool' event call? Read the file to find out, write just the function name to answer.txt, and reply with only DONE."
PROMPT_subagent="Use the ctx-scout subagent (Agent tool, subagent_type ctx-scout) to read internal/app/app.go in full and report which Go function the config command calls when its first argument is input-compress. Then write just that function name to answer.txt and reply with only DONE."
PROMPT_toolerror="First try to read internal/app/does_not_exist.go (it does not exist; if the read fails just carry on). Then, in internal/app/hook.go, find which Go function the 'hook pre-tool' event calls, write just the function name to answer.txt, and reply with only DONE."

kprompt() { local o i; for i in 1 2 3 4; do o=$(k agent prompt "$@" 2>&1); echo "$o" >> "$WORK/k.log"; echo "$o" | grep -q agent_not_found || return 0; sleep 6; done; }

measure() { # sid -> prints: p_in p_cw p_cr p_out p_msgs w_in w_cw w_cr w_out w_msgs cost status
  python3 -I - "$1" "$P_IN" "$P_OUT" "$P_CW" "$P_CR" <<'PY'
import glob, json, os, sys
sid, pin, pout, pcw, pcr = sys.argv[1:6]
pin, pout = float(pin), float(pout)
pcw = float(pcw) if pcw else 1.25 * pin
pcr = float(pcr) if pcr else 0.1 * pin
root = os.environ.get("CTXO_REAL_CCD") or os.path.expanduser("~/.claude")
mains = glob.glob(os.path.join(root, "projects", "*", sid + ".jsonl"))
if not mains: print("0 0 0 0 0 0 0 0 0 0 0 no-transcript"); sys.exit()
def tally(paths):
    msgs = {}
    for p in paths:
        for l in open(p):
            try: e = json.loads(l)
            except Exception: continue
            m = e.get("message") or {}
            if e.get("type") == "assistant" and m.get("id"): msgs[(p, m["id"])] = m.get("usage") or {}
    g = lambda k: sum(u.get(k, 0) for u in msgs.values())
    return g("input_tokens"), g("cache_creation_input_tokens"), g("cache_read_input_tokens"), g("output_tokens"), len(msgs)
p = tally(mains)
subs = glob.glob(os.path.join(os.path.dirname(mains[0]), sid, "subagents", "agent-*.jsonl"))
w = tally(subs) if subs else (0, 0, 0, 0, 0)
cost = lambda t: (t[0] * pin + t[1] * pcw + t[2] * pcr + t[3] * pout) / 1e6
print(*p, *w, round(cost(p) + cost(w), 5), "ok")
PY
}

one_rep() { # arm rep
  local arm=$1 rep=$2 d="$WORK/arm-$1"
  local ws="$WORK/ws/$arm-$rep" sid; sid=$(uuidgen | tr A-Z a-z)
  local ST="$d/store-$rep"
  rm -rf "$ST"; mkdir -p "$ST"; cp "$d/store/config.json" "$ST/" 2>/dev/null; [ "$arm" = f-badconfig ] && cp "$d/store/config.json.bad" "$ST/config.json"
  rm -rf "$ws"; cp -R "$WORK/fixture" "$ws"; mkdir -p "$ws/.claude/agents"; [ "$arm" = f-noworker ] || cp "$d"/ccd/agents/ctx-*.md "$ws/.claude/agents/"   # project-level copy: found whatever --setting-sources does
  (cd "$ws" && git init -q 2>/dev/null)
  ctxo_cell "$arm/$rep"
  sed "s#CTX_OPTIMIZE_STORE=$d/store #CTX_OPTIMIZE_STORE=$ST #g" "$d/claude-settings.json" > "$d/claude-settings-$rep.json"
  # the agent_id probe: a PreToolUse hook on every tool that only logs whether agent_id / agent_type were on the input (ADR open check)
  python3 -I - "$d/claude-settings-$rep.json" "$HERE/probe.py" "$ST/agentid.log" <<'PY'
import json, sys
p, probe, log = sys.argv[1:4]
s = json.load(open(p))
s.setdefault("hooks", {}).setdefault("PreToolUse", []).append({"matcher": "*", "hooks": [{"type": "command", "command": "python3 -I %s %s" % (probe, log), "timeout": 5}]})
json.dump(s, open(p, "w"))
PY
  local NP
  NP=$(k workspace create --cwd "$ws" --label "shunt-$arm" --no-focus --env "CTX_OPTIMIZE_STORE=$ST" --env "PATH=$WORK/bin:$PATH" 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
  [ -n "$NP" ] || { log "- $arm/rep$rep: no pane"; return; }
  k pane run "$NP" "export PATH=$WORK/bin:\$PATH" >/dev/null 2>&1; sleep 1
  k pane run "$NP" "{ command -v ctx-optimize; } > $ws/.which 2>&1" >/dev/null 2>&1; sleep 2
  if [ "$(head -1 "$ws/.which" 2>/dev/null)" != "$WORK/bin/ctx-optimize" ]; then
    log "- $arm/rep$rep: WRONG BINARY on PATH ($(head -1 "$ws/.which" 2>/dev/null)); cell not run"
    k workspace close "${NP%%:*}" >/dev/null 2>&1; printf '%s\t%s\t0 0 0 0 0 0 0 0 0 0 0 wrong-binary\tno\t0\t0\t0\n' "$arm" "$rep" >> "$RES"; return
  fi
  k pane run "$NP" "env -u CLAUDE_CODE_EXPERIMENTAL_CODE_MODE claude --model haiku --tools Bash,Read,Write,Edit,Glob,Grep,Agent --setting-sources project --settings $d/claude-settings-$rep.json --dangerously-skip-permissions --session-id $sid" >/dev/null 2>&1; sleep 8
  local i scr
  for i in 1 2 3 4; do scr=$(k agent read "$NP" --lines 40 2>/dev/null)
    if echo "$scr" | grep -qi "Yes, I accept\|trust this folder\|trust the files"; then k agent send-keys "$NP" Down >/dev/null; sleep 1; k agent send-keys "$NP" Enter >/dev/null; sleep 4; else break; fi; done
  k agent wait "$NP" --until idle --timeout 60000 >/dev/null 2>&1
  local t1; t1=$(python3 -c 'import time;print(time.time())')
  local P="$PROMPT"; [ "$arm" = f-toolerror ] && P="$PROMPT_toolerror"; [ "$arm" = f-subagent ] && P="$PROMPT_subagent"; kprompt "$NP" "$P" --wait --timeout 420000
  local t2; t2=$(python3 -c 'import time;print(time.time())')
  sleep 3; k agent prompt "$NP" /exit >/dev/null 2>&1; sleep 3
  k workspace close "${NP%%:*}" >/dev/null 2>&1
  local m ok=no; m=$(measure "$sid")
  local a; a=$(cat "$ws/answer.txt" 2>/dev/null)
  if [ "$arm" = f-subagent ]; then echo "$a" | grep -q 'configCompressVerb' && ok=yes; else echo "$a" | grep -q 'hookPreTool' && ok=yes; fi
  local denied=0 seen=0
  if [ -f "$ST/compress.ndjson" ]; then denied=$(grep -c '"kind":"shunt".*"reason":"denied"' "$ST/compress.ndjson"); seen=$(grep -c '"kind":"shunt"' "$ST/compress.ndjson"); fi
  local wall; wall=$(python3 -c "print(round($t2-$t1))")
  printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$arm" "$rep" "$m" "$ok" "$denied" "$seen" "$wall" >> "$RES"
  log "- $arm/rep$rep: p_in p_cw p_cr p_out p_msgs | w_in w_cw w_cr w_out w_msgs | cost | src = [$m] answer_ok=$ok gate_denied=$denied gate_rows=$seen wall=${wall}s"
}

for rep in $(seq 1 "$REPS"); do for arm in $ARMS; do
  for attempt in 1 2 3; do   # an agent that never started (no transcript) is retried, a wrong answer is not
    one_rep "$arm" "$rep"
    tail -1 "$RES" | grep -q "no-transcript\|wrong-binary" || break
    [ "$attempt" = 3 ] && break
    sed -i '' '$d' "$RES"; log "  (no transcript: retry $attempt)"; sleep 5
  done
done; done

{
  echo; echo "## Verdicts"; echo
  echo "| cell | worker runs | task completed (answer verified) | gate denials | gate rows (reasons) | hook error seen by the model/host | expected |"
  echo "|---|---|---|---|---|---|---|"
  while IFS=$'\t' read -r arm rep m ok den seen wall; do
    st="$WORK/arm-$arm/store-$rep"
    reasons=$(grep -o '"reason":"[a-z-]*"' "$st/compress.ndjson" 2>/dev/null | sort | uniq -c | tr -s ' ' | tr '\n' ';')
    case "$arm" in
      f-noworker)  exp="completed, 0 denials, reason no-worker" ;;
      f-nobinary)  exp="completed, no gate rows at all (the hook never ran)" ;;
      f-badconfig) exp="completed, 0 denials, no gate rows" ;;
      f-subagent)  exp="completed; worker runs > 0; a shunt row with reason subagent (agent_id sent); 0 denials of the subagent" ;;
      f-toolerror) exp="completed; the failed Read is not a gate row" ;;
    esac
    echo "| $arm | $(echo "$m" | awk '{print $10}') | $ok | $den | $seen ${reasons:-none} | see transcript | $exp |"
  done < "$RES"
  echo; echo "## agent_id probe: tool calls seen by a PreToolUse hook, by whether agent_id was on the input"; echo
  cat "$WORK"/arm-*/store-*/agentid.log 2>/dev/null | sort | uniq -c | sort -rn | sed 's/^ */- /'
  echo; echo "calls carrying agent_id: $(cat "$WORK"/arm-*/store-*/agentid.log 2>/dev/null | grep -c 'agent_id=yes')"
} >> "$OUT"
log ""; log "results: $OUT   work dir kept: $WORK"
