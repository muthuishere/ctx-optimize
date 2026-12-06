#!/usr/bin/env bash
# ADR 2026-12-06-shunt-gate benchmark (dev-only; not in task ci): the SAME real task on Claude haiku, with and without the gate.
#   arm off  : ctx-scout installed (delegate claude on), routing pointer on, shunt-mode off  (the model MAY delegate, nothing makes it)
#   arm gate : identical, plus  config input-compress shunt-mode route  (the first whole read of a big file is denied -> route to ctx-scout)
# Same binary, same fixture (a pristine copy of this repo's HEAD with the instruction files removed so a store/CLAUDE.md cannot
# shortcut the reads), same prompt; only the shunt-mode setting differs.
# Runs ONLY in the klark session ctx-optimize0test (export KLARK_SESSION=ctx-optimize0test; any other value is refused).
# Needs: klark, claude, go, python3, git. The session must be RUNNING: this script never starts it.
# Usage: KLARK_SESSION=ctx-optimize0test bash e2e/shunt/run.sh
#        REPS=1 KLARK_SESSION=ctx-optimize0test bash e2e/shunt/run.sh
#        SETUP_ONLY=1 KLARK_SESSION=ctx-optimize0test bash e2e/shunt/run.sh    # builds + sets up both arms, touches no host, no klark
# Numbers, read from the host's transcript files (never from prose): PRIMARY = the lead session's assistant messages
# (input, cache write, cache read, output; one usage per message id, the last wins); WORKER = every assistant message in
# <session>/subagents/agent-*.jsonl (the ctx-scout runs). Cost = those tokens x the per-million prices below (list prices as
# configured, override with P_IN/P_OUT/P_CW/P_CR; cache write 1.25x and read 0.1x of P_IN by default); both roles run haiku, so
# the worker is NOT cheaper per token here: what the gate changes is how many tokens the PRIMARY carries, and the extra cost of
# the worker. Latency = wall seconds from prompt to idle. Best of REPS = the lowest total cost among reps whose answer verified.
set -u
[ "${KLARK_SESSION:-}" = ctx-optimize0test ] || { echo "refusing: export KLARK_SESSION=ctx-optimize0test (real-host tests run only there)" >&2; exit 2; }
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-shunt.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
TASK=${TASK:-lookup}   # bigenum = list every cmd* function of the 167 KB app.go (a whole read is about 42k tokens); lookup = three grep-able questions (a lead can answer with grep/ranged reads); enumerate = list every row of a table in a 560-line file (invites a whole read)
KS=$KLARK_SESSION; REPS=${REPS:-3}; ARMS=${ARMS:-"off gate"}
P_IN=${P_IN:-1.0}; P_OUT=${P_OUT:-5.0}; P_CW=${P_CW:-}; P_CR=${P_CR:-}
trap 'ctxo_guard_finish $?' EXIT
OUT="$REPO/e2e/results/shunt-$TASK-$(date +%Y-%m-%d)-$$.md"; mkdir -p "$(dirname "$OUT")" "$WORK/ws"
RES="$WORK/results.tsv"; : > "$RES"
log() { printf '%s\n' "$*" | tee -a "$OUT"; }
k() { klark --session "$KS" "$@"; }
log "# shunt gate benchmark $(date -u +%FT%TZ)  worktree $(cd "$REPO" && git rev-parse --short HEAD)  work $WORK"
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
    [ "$a" = gate ] && ctxo_run "$ST" "$H" "$X" "$B" config input-compress shunt-mode route
  } > "$d/install.log" 2>&1
  sed "s#ctx-optimize hook #env CTX_OPTIMIZE_STORE=${ST} $B hook #g" "$d/ccd/settings.json" > "$d/claude-settings.json"
  local gate_in=no; grep -q 'hook shunt' "$d/claude-settings.json" && gate_in=yes
  local mode; mode=$(ctxo_run "$ST" "$H" "$X" "$B" config input-compress shunt-mode 2>/dev/null | tr -d ' \n')
  [ -f "$d/ccd/agents/ctx-scout.md" ] && [ -s "$d/claude-settings.json" ] \
    && log "- arm $a: ctx-scout installed, gate hook in settings=$gate_in, shunt-mode=${mode:-?}" || log "- arm $a: SETUP FAILED: $(head -3 "$d/install.log")"
  [ "$a" = gate ] && [ "$gate_in" != yes ] && log "  !! the gate arm has no gate hook"
  [ "$a" = off ] && [ "$gate_in" = yes ] && log "  !! the off arm has a gate hook"
}
for a in $ARMS; do setup_arm "$a"; done
if [ "${SETUP_ONLY:-}" = 1 ]; then log "SETUP_ONLY: stopping before any host run. work dir: $WORK"; exit 0; fi
k workspace list >/dev/null 2>&1 || { log "BLOCKER: klark session $KS is not running (this script never starts it): $(k workspace list 2>&1 | head -c 300)"; exit 4; }

PROMPT="Answer three questions about this Go repo by reading its source files, then write the answers to answer.txt, one per line as 'Q1: ...', 'Q2: ...', 'Q3: ...'. Q1. In internal/app/hook.go, which function does the 'hook pre-tool' event call? Q2. In internal/app/config_switches.go, what is the default timeout in milliseconds of the image-ocr-timeout-ms setting? Q3. In internal/app/app.go, which function does the config command call when its first argument is input-compress? Reply with only DONE."

PROMPT_enumerate="Read internal/app/config_switches.go in full. Write to answer.txt the first string of every row of the tuningKeys table (the setting words, e.g. lines), one per line in file order, and nothing else. Reply with only DONE."
PROMPT_bigenum="Read internal/app/app.go in full. Write to answer.txt the name of every top-level Go function whose name starts with cmd (for example cmdAdd), one per line in file order, and nothing else. Reply with only DONE."
[ "$TASK" = enumerate ] && PROMPT=$PROMPT_enumerate
[ "$TASK" = bigenum ] && PROMPT=$PROMPT_bigenum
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
  rm -rf "$ST"; mkdir -p "$ST"; cp "$d/store/config.json" "$ST/" 2>/dev/null
  rm -rf "$ws"; cp -R "$WORK/fixture" "$ws"; mkdir -p "$ws/.claude/agents"; cp "$d"/ccd/agents/ctx-*.md "$ws/.claude/agents/"   # project-level copy: found whatever --setting-sources does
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
  kprompt "$NP" "$PROMPT" --wait --timeout 420000
  local t2; t2=$(python3 -c 'import time;print(time.time())')
  sleep 3; k agent prompt "$NP" /exit >/dev/null 2>&1; sleep 3
  k workspace close "${NP%%:*}" >/dev/null 2>&1
  local m ok=no; m=$(measure "$sid")
  local a; a=$(cat "$ws/answer.txt" 2>/dev/null)
  if [ "$TASK" = bigenum ]; then
    python3 -I - "$WORK/fixture/internal/app/app.go" "$ws/answer.txt" <<'PY' && ok=yes
import re, sys
want = re.findall(r'^func (cmd\w+)\(', open(sys.argv[1]).read(), re.M)
try: got = [l.strip() for l in open(sys.argv[2]) if l.strip()]
except Exception: sys.exit(1)
sys.exit(0 if want and got == want else 1)
PY
  elif [ "$TASK" = enumerate ]; then
    python3 -I - "$WORK/fixture/internal/app/config_switches.go" "$ws/answer.txt" <<'PY' && ok=yes
import re, sys
want = re.findall(r'^\t\{"([a-z0-9-]+)", "compress\.', open(sys.argv[1]).read(), re.M)
try: got = [l.strip() for l in open(sys.argv[2]) if l.strip()]
except Exception: sys.exit(1)
sys.exit(0 if want and got == want else 1)
PY
  else
    echo "$a" | grep -q 'hookPreTool' && echo "$a" | grep -q '5000' && echo "$a" | grep -q 'configCompressVerb' && ok=yes
  fi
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

python3 -I - "$RES" >> "$OUT" <<'PY'
import sys, statistics
rows = []
for l in open(sys.argv[1]):
    f = l.rstrip("\n").split("\t")
    if len(f) < 7: continue
    n = f[2].split()
    rows.append(dict(arm=f[0], rep=f[1], p=sum(int(x) for x in n[0:3]), pout=int(n[3]), pmsgs=int(n[4]),
                     w=sum(int(x) for x in n[5:8]), wout=int(n[8]), wmsgs=int(n[9]), cost=float(n[10]), st=n[11], ok=f[3], den=int(f[4]), wall=int(f[6])))
print("\n## Summary: best of reps (lowest total cost among verified reps), then the median of the verified reps\n")
print("| arm | verified | primary prompt tokens (in+cache) | primary output | worker prompt tokens | worker output | worker runs | total cost USD | wall s | gate denials |")
print("|---|---|---|---|---|---|---|---|---|---|")
best = {}
for arm in sorted({r["arm"] for r in rows}):
    rs = [r for r in rows if r["arm"] == arm]
    good = [r for r in rs if r["ok"] == "yes" and r["st"] == "ok"]
    if not good:
        print("| %s | 0/%d | - | - | - | - | - | - | - | - |" % (arm, len(rs))); continue
    b = min(good, key=lambda r: r["cost"]); best[arm] = b
    print("| %s (best) | %d/%d | %d | %d | %d | %d | %d | %.4f | %d | %d |" % (arm, len(good), len(rs), b["p"], b["pout"], b["w"], b["wout"], b["wmsgs"], b["cost"], b["wall"], b["den"]))
    med = lambda k: int(statistics.median(r[k] for r in good))
    print("| %s (median) | | %d | %d | %d | %d | %d | %.4f | %d | |" % (arm, med("p"), med("pout"), med("w"), med("wout"), med("wmsgs"), statistics.median(r["cost"] for r in good), med("wall")))
if "off" in best and "gate" in best:
    o, g = best["off"], best["gate"]
    pct = lambda a, b: "n/a" if not a else "%+.1f%%" % (100.0 * (b - a) / a)
    print("\ngate vs off (best of reps): primary tokens %s, total cost %s, wall %s" % (pct(o["p"], g["p"]), pct(o["cost"], g["cost"]), pct(o["wall"], g["wall"])))
PY
# ---- the agent_id check (reviewer item 4): does Claude Code send agent_id to hooks for a ctx-scout subagent? ----
{
  echo; echo "## agent_id probe: tool calls seen by a PreToolUse hook, by whether agent_id was on the input"; echo
  cat "$WORK"/arm-*/store-*/agentid.log 2>/dev/null | sort | uniq -c | sort -rn | sed 's/^ */- /'
  n_sub=$(cat "$WORK"/arm-*/store-*/agentid.log 2>/dev/null | grep -c 'agent_id=yes')
  if [ "$n_sub" -gt 0 ]; then echo; echo "agent_id WAS sent: $n_sub hook call(s) carried it (subagent tool calls). The gate's subagent pass-through is exercised."
  else echo; echo "agent_id was NEVER sent in this run: either no subagent ran (check worker runs above) or Claude Code does not send it for this subagent kind. If a subagent ran and this is 0, the ADR must say the gate relies on deny-once alone."; fi
} >> "$OUT"
log ""; log "results: $OUT   work dir kept: $WORK"
