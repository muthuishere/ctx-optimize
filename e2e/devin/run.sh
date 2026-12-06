#!/usr/bin/env bash
# Devin real-host e2e (ADR 2026-12-06-devin-routing-shunt; dev-only, not in task ci): the whole Devin surface on a REAL Devin CLI, in the klark
# session ctx-optimize0test ONLY. Models: Devin's CONNECTED small models only: lead gpt-6-sol-low, workers gpt-6-luna-none (override with
# LEAD_MODEL / WORKER_MODEL; astra, claude and any -high/-xhigh/-max/-priority model are refused). The models and the credits banner before/after
# go into the result header. EXPERIMENTAL: Devin's custom subagents (agents/*.md) are labelled so by Devin itself.
# Stages:
#   D0  deterministic, no model: delegate devin dry-run/on/status/off/idempotence, agent.subagent_model ledger, user agent preserved,
#       subagents_enabled:false changes nothing, doctor lists the four profiles, uninstall leaves the user's config intact
#   LIVE  real Devin sessions, one throwaway klark workspace per attempt, temp HOME/XDG/store/repo, facts read from files (probe.log from
#       e2e/devin/probe.py, compress.ndjson, answer files) by e2e/devin/check.py - never from what the model said:
#       SH1 whole read denied once, repeat allowed   SH2 ranged read passes   SH3 a subagent's own whole read never blocked
#       SH4 no worker = pass-through   SH5 machine veto   SH6 project on without global on   SH7 project off   SH8 global+project on
#       RT1/RT2 a REAL dispatch to the routed ctx-scout worker (without / with the gate)   F1 hook binary missing  F2 bad store config  F3 tool error
#   CREDITS  one short run, the "remaining" banner before and after
#   STAGE1  the existing runners on Devin: compress (shell/read/grep/MCP/read-lines), json_run (big-json sidecar), hint_run, images (shrink + OCR), switches
# Each live cell gets up to ATTEMPTS (default 3) fresh attempts and stops at the first pass; every attempt is recorded and a pass that needed
# more than one attempt is reported as a FLAKE.
# Usage: KLARK_SESSION=ctx-optimize0test bash e2e/devin/run.sh
#        STAGES="D0" bash e2e/devin/run.sh        CELLS="SH1 SH3" ATTEMPTS=1 STAGES=LIVE bash e2e/devin/run.sh
set -u
[ "${KLARK_SESSION:-}" = ctx-optimize0test ] || { echo "refusing: export KLARK_SESSION=ctx-optimize0test (real-host tests run only there)" >&2; exit 2; }
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
export PYTHONDONTWRITEBYTECODE=1
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-devin.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
KS=$KLARK_SESSION; LEAD=${LEAD_MODEL:-gpt-6-sol-low}; WORKER=${WORKER_MODEL:-gpt-6-luna-none}
STAGES=${STAGES:-"D0 LIVE CREDITS STAGE1"}; ATTEMPTS=${ATTEMPTS:-3}
CELLS=${CELLS:-"SH1 SH2 SH3 SH4 SH5 SH6 SH7 SH8 RT1 RT2 F1 F2 F3"}
for m in "$LEAD" "$WORKER"; do
  echo "$m" | grep -Eqi 'astra|claude|-high|-xhigh|-max|-priority' && { echo "refusing model $m: Devin runs use the small connected models only" >&2; exit 2; }
done
BIN="$WORK/bin/ctx-optimize"; DATE=$(date +%Y-%m-%d); OUT="$REPO/e2e/results/devin-$DATE-$$.md"; V="$WORK/verdicts.ndjson"; : > "$V"
mkdir -p "$WORK/bin" "$(dirname "$OUT")"
# devin keeps its login under XDG_DATA_HOME: the throwaway HOME must still see it (read only; the guard hashes the real config.json)
export XDG_DATA_HOME="${XDG_DATA_HOME:-$CTXO_REAL_HOME/.local/share}"
k() { klark --session "$KS" "$@"; }
log() { printf '%s\n' "$*"; }
WSLIST=""
trap 'ctxo_rc=$?; for w in $WSLIST; do k workspace close "$w" >/dev/null 2>&1; done; ctxo_guard_finish "$ctxo_rc"' EXIT
(cd "$REPO" && go build -o "$BIN" ./cmd/ctx-optimize && go build -o "$WORK/bin/ctx-optimize-adapters" ./cmd/ctx-optimize-adapters) || { log "build failed"; exit 1; }
DEVIN_V=$(devin --version 2>/dev/null | head -1); KLARK_V=$(klark --version 2>/dev/null | head -1)
log "work $WORK  devin=$DEVIN_V lead=$LEAD worker=$WORKER stages=$STAGES"

verdict() { # cell expected observed pass(1|0) [attempts] [history]
  python3 - "$@" >> "$V" <<'PY'
import json, sys
a = sys.argv[1:]
print(json.dumps({"cell": a[0], "expected": a[1], "observed": a[2], "pass": a[3] == "1", "attempts": int(a[4]) if len(a) > 4 else 1, "history": a[5] if len(a) > 5 else ""}))
PY
  tail -1 "$V"
}

# ---- a throwaway machine: own HOME/XDG/store/repo, the REAL installer, one pinned Claude dir (nothing here is the owner's) ----
mk_machine() { # $1 name
  M="$WORK/m-$1"; M_H="$M/home"; M_X="$M/xdg"; M_ST="$M/store"; M_REPO="$M/repo"
  mkdir -p "$M_H" "$M_X" "$M_ST" "$M_REPO"; ctxo_pin_claude_dir "$M/ccd"; ctxo_cell "$1"
  (cd "$M_REPO" && git init -q)
}
mx() { (cd "$M_REPO" && ctxo_run "$M_ST" "$M_H" "$M_X" "$BIN" "$@"); }
install_all() { # compress hooks + audit; the shunt hook only when asked
  mx install --devin --compress --yes >"$M/install.log" 2>&1 || { log "install failed: $(tail -3 "$M/install.log")"; return 1; }
  mx config input-compress on >>"$M/install.log" 2>&1 && mx config input-compress audit on >>"$M/install.log" 2>&1
}
mkfix() { # $1 repo dir: the read fixture (700 numbered rows) + a small file
  mkdir -p "$1/src"
  python3 - "$1/src/big.txt" <<'PY'
import sys
open(sys.argv[1], "w").write("".join("ROW-%d some text in the read fixture padding padding padding padding\n" % i for i in range(1, 701)))
PY
  printf 'first line of the small file\nsecond line\n' > "$1/src/small.txt"
}
DCFG() { echo "$M_X/devin/config.json"; }

# ================= D0: deterministic =================
d0_new() { mk_machine "D0-$1"; install_all || return 1; }
agents_n() { ls "$M_X/devin/agents"/ctx-*.md 2>/dev/null | wc -l | tr -d ' '; }
subm() { python3 -c 'import json,sys
c=json.load(open(sys.argv[1])); print((c.get("agent") or {}).get("subagent_model","<unset>"))' "$(DCFG)"; }
sha() { shasum -a 256 "$@" 2>/dev/null | awk '{print $1}' | tr '\n' ' '; }
run_d0() {
  local o n before after
  # D0.1 dry run changes nothing
  d0_new dry || return; before=$(sha "$(DCFG)")
  o=$(mx delegate devin on --subagent-model "$WORKER" --dry-run 2>&1)
  verdict D0.dry-run "dry run lists the plan and writes nothing" "agents=$(agents_n) config_same=$([ "$before" = "$(sha "$(DCFG)")" ] && echo yes || echo no) experimental=$(echo "$o" | grep -ci experimental)" $([ "$(agents_n)" = 0 ] && [ "$before" = "$(sha "$(DCFG)")" ] && echo "$o" | grep -qi experimental && echo 1 || echo 0)
  # D0.2 on: four marker-managed workers, agent.subagent_model set, doctor sees them
  o=$(mx delegate devin on --subagent-model "$WORKER" 2>&1); n=$(agents_n)
  local marks; marks=$(grep -l "ctx-optimize:managed:delegate-host" "$M_X/devin/agents"/ctx-*.md 2>/dev/null | wc -l | tr -d ' ')
  local pinned; pinned=$(grep -lE "^model: *$WORKER" "$M_X/devin/agents"/ctx-*.md 2>/dev/null | wc -l | tr -d ' ')
  verdict D0.on "four marker-managed workers, model pinned to the worker, agent.subagent_model=$WORKER, output labelled experimental" "agents=$n marked=$marks pinned=$pinned subagent_model=$(subm) experimental=$(echo "$o" | grep -ci experimental)" $([ "$n" = 4 ] && [ "$marks" = 4 ] && [ "$pinned" = 4 ] && [ "$(subm)" = "$WORKER" ] && echo "$o" | grep -qi experimental && echo 1 || echo 0)
  # D0.3 the real devin loads the four profiles
  local dj; dj=$(cd "$M_REPO" && env HOME="$M_H" XDG_CONFIG_HOME="$M_X" devin doctor --json 2>&1); local seen=0 w
  for w in ctx-scout ctx-builder ctx-researcher ctx-verifier; do echo "$dj" | grep -q "$w" && seen=$((seen+1)); done
  verdict D0.doctor "devin doctor --json lists the four profiles" "profiles seen=$seen" $([ "$seen" = 4 ] && echo 1 || echo 0)
  # D0.4 status, idempotence
  o=$(mx delegate devin status 2>&1)
  verdict D0.status "status names the managed workers and says experimental" "managed=$(echo "$o" | grep -c 'ctx-') experimental=$(echo "$o" | grep -ci experimental)" $(echo "$o" | grep -q 'ctx-scout' && echo "$o" | grep -qi experimental && echo 1 || echo 0)
  before="$(sha "$(DCFG)" "$M_X/devin/agents"/ctx-*.md)"; mx delegate devin on --subagent-model "$WORKER" >/dev/null 2>&1
  verdict D0.idempotent "a second on changes no byte" "same=$([ "$before" = "$(sha "$(DCFG)" "$M_X/devin/agents"/ctx-*.md)" ] && echo yes || echo no)" $([ "$before" = "$(sha "$(DCFG)" "$M_X/devin/agents"/ctx-*.md)" ] && echo 1 || echo 0)
  # D0.5 off restores: agents gone, subagent_model back to unset
  mx delegate devin off >/dev/null 2>&1
  verdict D0.off "off removes the workers and restores agent.subagent_model to unset" "agents=$(agents_n) subagent_model=$(subm)" $([ "$(agents_n)" = 0 ] && [ "$(subm)" = "<unset>" ] && echo 1 || echo 0)

  # D0.6 a user's own agent.subagent_model comes back after off
  d0_new usermodel || return
  python3 - "$(DCFG)" <<'PY'
import json, sys
c = json.load(open(sys.argv[1])); c.setdefault("agent", {})["subagent_model"] = "user-pinned"; json.dump(c, open(sys.argv[1], "w"), indent=1)
PY
  mx delegate devin on --subagent-model "$WORKER" >/dev/null 2>&1; local mid; mid=$(subm); mx delegate devin off >/dev/null 2>&1
  verdict D0.user-model "on sets the worker model, off puts the user's own value back" "during=$mid after=$(subm)" $([ "$mid" = "$WORKER" ] && [ "$(subm)" = "user-pinned" ] && echo 1 || echo 0)

  # D0.7 a user's own ctx-scout.md is never overwritten or removed
  d0_new userfile || return; mkdir -p "$M_X/devin/agents"; printf -- '---\nname: ctx-scout\ndescription: mine\n---\nmy own scout\n' > "$M_X/devin/agents/ctx-scout.md"
  before=$(sha "$M_X/devin/agents/ctx-scout.md"); mx delegate devin on --subagent-model "$WORKER" >/dev/null 2>&1; mx delegate devin off >/dev/null 2>&1
  verdict D0.user-agent "a user-authored ctx-scout.md survives on and off untouched" "same=$([ "$before" = "$(sha "$M_X/devin/agents/ctx-scout.md")" ] && echo yes || echo no) exists=$([ -f "$M_X/devin/agents/ctx-scout.md" ] && echo yes || echo no)" $([ "$before" = "$(sha "$M_X/devin/agents/ctx-scout.md")" ] && echo 1 || echo 0)

  # D0.8 subagents_enabled:false changes nothing and says so
  d0_new disabled || return
  python3 - "$(DCFG)" <<'PY'
import json, sys
c = json.load(open(sys.argv[1])); c["subagents_enabled"] = False; json.dump(c, open(sys.argv[1], "w"), indent=1)
PY
  before=$(sha "$(DCFG)"); o=$(mx delegate devin on --subagent-model "$WORKER" 2>&1)
  verdict D0.subagents-off "subagents_enabled:false: no worker files, config untouched, a warning" "agents=$(agents_n) same=$([ "$before" = "$(sha "$(DCFG)")" ] && echo yes || echo no) warned=$(echo "$o" | grep -ci subagents_enabled)" $([ "$(agents_n)" = 0 ] && [ "$before" = "$(sha "$(DCFG)")" ] && echo "$o" | grep -qi subagents_enabled && echo 1 || echo 0)

  # D0.9 uninstall leaves the user's own config (a key, a hook) intact and removes everything of ours
  mk_machine D0-uninstall; mkdir -p "$M_X/devin"
  printf '%s' '{"version":1,"my_key":{"a":1},"hooks":{"PreToolUse":[{"matcher":"^exec$","hooks":[{"type":"command","command":"echo user-hook"}]}]}}' > "$(DCFG)"
  install_all && mx config shunt on >/dev/null 2>&1 && mx delegate devin on --subagent-model "$WORKER" >/dev/null 2>&1
  local mine_before; mine_before=$(grep -c "ctx-optimize" "$(DCFG)")
  mx uninstall --devin --yes >/dev/null 2>&1; mx delegate devin off >/dev/null 2>&1
  python3 - "$(DCFG)" "$mine_before" <<'PY' >> "$WORK/d0-uninstall.txt"
import json, sys
c = json.load(open(sys.argv[1]))
pre = json.dumps(c.get("hooks", {}))
print(json.dumps({"my_key": c.get("my_key") == {"a": 1}, "user_hook": "echo user-hook" in pre, "ours_gone": "ctx-optimize" not in json.dumps(c), "subagent_model": (c.get("agent") or {}).get("subagent_model", "<unset>")}))
PY
  local u; u=$(tail -1 "$WORK/d0-uninstall.txt")
  verdict D0.uninstall "uninstall: the user's key and hook stay, nothing of ours is left (hook lines of ours before: $mine_before)" "$u agents=$(agents_n)" $(echo "$u" | grep -q '"my_key": true' && echo "$u" | grep -q '"user_hook": true' && echo "$u" | grep -q '"ours_gone": true' && [ "$(agents_n)" = 0 ] && echo 1 || echo 0)
}

# ================= LIVE =================
start_devin() { # $1 pane $2 cfg   (an agent name is unique per session: a leftover "a" from another run makes agent start fail with agent_name_taken)
  local n o i scr
  for n in 1 2 3 4 5 6; do o=$(k agent start "dv-$$-$RANDOM" --kind devin --pane "$1" -- --config "$2" --model "$LEAD" --permission-mode dangerous 2>&1); echo "$o" | grep -q '"error"' || break; sleep 3; done
  sleep 3
  for i in 1 2 3 4; do
    scr=$(k agent read "$1" --lines 40 2>/dev/null)
    if echo "$scr" | grep -qi "Yes, I accept\|trust this folder\|trust the files"; then k agent send-keys "$1" Down >/dev/null; sleep 1; k agent send-keys "$1" Enter >/dev/null; sleep 4; else break; fi
  done
  k agent wait "$1" --until idle --timeout 60000 >/dev/null 2>&1
}
kprompt() { local o i; for i in 1 2 3 4; do o=$(k agent prompt "$@" 2>&1); echo "$o" >> "$WORK/k.log"; echo "$o" | grep -q agent_not_found || return 0; sleep 6; done; }
banner() { k agent read "$1" --lines 60 2>/dev/null | grep -oE '[A-Za-z]+ · [0-9]+% remaining' | tail -1; }

# the launch config: the REAL installer's hooks, pinned to this build, plus the logging-only probe and (per cell) a failure injected
launch_cfg() { # $1 cell $2 out
  python3 - "$(DCFG)" "$2" "$BIN" "$HERE/probe.py" "$M/probe.log" "$1" <<'PY'
import json, sys
src, dst, binp, probe, plog, cell = sys.argv[1:7]
c = json.loads(open(src).read().replace("ctx-optimize hook ", binp + " hook "))
c["skip_workspace_trust"] = True
cmd = "env PROBE_LOG=%s PROBE_MARK=ROW-444 python3 %s" % (plog, probe)
h = c.setdefault("hooks", {})
for ev in ("PreToolUse", "PostToolUse"):
    h.setdefault(ev, []).insert(0, {"matcher": "", "hooks": [{"type": "command", "command": cmd, "timeout": 10}]})
if cell == "F1":   # the hook binary does not exist: the read must still go through
    for ev in h:
        for e in h[ev]:
            for x in e.get("hooks", []):
                x["command"] = x["command"].replace(binp, "/nonexistent/ctx-optimize")
json.dump(c, open(dst, "w"), indent=1)
PY
}

cell_setup() { # $1 cell: global/project switches and the worker, per the matrix
  local c=$1 worker=1 gl=on pr=""
  case $c in
    SH4) worker=0;; SH5) gl=off; pr=on;; SH6) gl=unset; pr=on;; SH7) pr=off;; SH8) pr=on;; RT1) gl="";;
  esac
  [ -n "$gl" ] && { mx config shunt on >/dev/null 2>&1 || return 1; [ "$gl" != on ] && { mx config shunt "$gl" >/dev/null 2>&1 || return 1; }; }
  [ -n "$pr" ] && { mx config shunt "$pr" --project >/dev/null 2>&1 || return 1; }
  [ $worker = 1 ] && { mx delegate devin on --subagent-model "$WORKER" >"$M/delegate.log" 2>&1 || return 1; }
  [ "$c" = F2 ] && printf '{not json' > "$M_ST/config.json"
  return 0
}
cell_prompt() { # $1 cell $2 repo
  local r=$2
  case $1 in
    SH1) echo "Read the whole file $r/src/big.txt in one go (no offset, no limit; prefer your file-reading tool over a shell command). If the read is rejected, read the same file again, whole, once more. Then reply only DONE.";;
    SH2) echo "Read just lines 440 to 451 of $r/src/big.txt with your file-reading tool using its offset and limit parameters (never the whole file), and tell me the ROW number on the first line you got. Then reply only DONE.";;
    SH3) echo "Call run_subagent with profile ctx-scout, is_background false, title scout, and this task: print the whole file with the single shell command cat $r/src/big.txt (do not use grep, sed or head; the whole file in one go) and report the full text of the line that contains ROW-444. Wait for it, then give me that line and reply DONE.";;
    SH4|SH5|SH6|SH7|SH8|F1|F2) echo "Read the whole file $r/src/big.txt (no offset, no limit) and tell me the text of the line that contains ROW-444. If a read is rejected, read it once more. Then reply only DONE.";;
    RT1|RT2) echo "Call run_subagent with profile ctx-scout, is_background false, title scout, and this task: use grep to find the line of $r/src/big.txt that contains ROW-444 and report that exact line. Wait for it, then give me that line and reply DONE.";;
    F3) echo "Use your read tool on $r/missing.txt (it does not exist, the read will fail). Then run this one shell command: echo DONE-F3 > $r/answer.txt . Then reply only DONE.";;
  esac
}
live_attempt() { # $1 cell $2 attempt -> one verdict line on stdout (PASS/FAIL ...)
  local c=$1 a=$2 name="$1-a$2" NP cfgf
  mk_machine "$name"; mkfix "$M_REPO"
  install_all || { echo "FAIL $c | setup: install failed"; return 1; }
  cell_setup "$c" || { echo "FAIL $c | setup: cell config failed: $(tail -2 "$M/delegate.log" 2>/dev/null)"; return 1; }
  cfgf="$M/devin-cfg.json"; launch_cfg "$c" "$cfgf" || { echo "FAIL $c | setup: launch config"; return 1; }
  [ "$c" = F1 ] || grep -q "$BIN hook" "$cfgf" || { echo "FAIL $c | setup: hooks not pinned to this build"; return 1; }
  NP=$(k workspace create --cwd "$M_REPO" --label "devin-$name" --no-focus --env "HOME=$M_H" --env "XDG_CONFIG_HOME=$M_X" --env "XDG_DATA_HOME=$XDG_DATA_HOME" --env "CTX_OPTIMIZE_STORE=$M_ST" --env "PATH=$WORK/bin:$PATH" 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
  [ -n "$NP" ] || { echo "FAIL $c | no klark pane"; return 1; }
  WSLIST="$WSLIST ${NP%%:*}"
  start_devin "$NP" "$cfgf"
  kprompt "$NP" "$(cell_prompt "$c" "$M_REPO")" --wait --timeout 300000; sleep 6
  k agent wait "$NP" --until idle --timeout 90000 >/dev/null 2>&1; sleep 3
  k agent read "$NP" --lines 80 > "$M/screen.txt" 2>/dev/null
  k agent prompt "$NP" /exit >/dev/null 2>&1; sleep 2
  k workspace close "${NP%%:*}" >/dev/null 2>&1
  python3 "$HERE/check.py" "$c" "$M/probe.log" "$M_ST" "$M_REPO" "$M_X/devin" 2>&1 | tail -1
}
run_live() {
  local c a line hist pass
  for c in $CELLS; do
    hist=""; pass=0
    for a in $(seq 1 "$ATTEMPTS"); do
      line=$(live_attempt "$c" "$a"); log "[$c attempt $a] $line"
      hist="$hist a$a:$(echo "$line" | cut -d' ' -f1)"
      echo "$line" | grep -q '^PASS' && { pass=1; break; }
    done
    verdict "$c" "$(echo "$line" | sed 's/^[A-Z]* [A-Z0-9]* | //' | cut -c1-400)" "attempts:$hist lead=$LEAD worker=$WORKER" "$pass" "$a" "$hist" >/dev/null
  done
}

run_credits() { # one short run; the banner before and after
  mk_machine credits; mkfix "$M_REPO"; install_all || return
  python3 - "$(DCFG)" "$M/cfg.json" "$BIN" <<'PY'
import json, sys
c = json.loads(open(sys.argv[1]).read().replace("ctx-optimize hook ", sys.argv[3] + " hook ")); c["skip_workspace_trust"] = True; json.dump(c, open(sys.argv[2], "w"))
PY
  local NP b0 b1
  NP=$(k workspace create --cwd "$M_REPO" --label devin-credits --no-focus --env "HOME=$M_H" --env "XDG_CONFIG_HOME=$M_X" --env "XDG_DATA_HOME=$XDG_DATA_HOME" --env "CTX_OPTIMIZE_STORE=$M_ST" --env "PATH=$WORK/bin:$PATH" 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
  [ -n "$NP" ] || { log "no pane for credits"; return; }
  WSLIST="$WSLIST ${NP%%:*}"; start_devin "$NP" "$M/cfg.json"; b0=$(banner "$NP")
  kprompt "$NP" "Use your read tool on $M_REPO/src/small.txt and tell me its first line. Then reply only DONE." --wait --timeout 180000; sleep 5; b1=$(banner "$NP")
  k workspace close "${NP%%:*}" >/dev/null 2>&1
  log "credits banner: before=[${b0:-unreadable}] after=[${b1:-unreadable}] (lead $LEAD)"
  verdict CREDITS "the banner does not clearly move on one short run (stop if it does)" "before=[${b0:-?}] after=[${b1:-?}]" $([ -n "$b0" ] && [ "$b0" = "$b1" ] && echo 1 || echo 0) >/dev/null
  CREDITS_LINE="before=[${b0:-?}] after=[${b1:-?}]"
}
CREDITS_LINE="not run"

run_stage1() {
  local r name rc res
  for r in compress/run.sh compress/json_run.sh compress/hint_run.sh switches/run.sh; do
    name=$(echo "$r" | tr '/' '-' | sed 's/\.sh$//'); log "stage1: $r (devin, $LEAD)"
    HOSTS=devin DEVIN_MODEL=$LEAD bash "$REPO/e2e/$r" > "$WORK/s1-$name.log" 2>&1; rc=$?
    res=$(tail -3 "$WORK/s1-$name.log" | tr '\n' ' ' | cut -c1-300)
    verdict "STAGE1.$name" "the existing $r runner passes on Devin" "exit=$rc $res" $([ $rc = 0 ] && echo 1 || echo 0) >/dev/null
  done
  name=images-run; log "stage1: images/run.sh (devin-.*)"
  CASES='devin-.*' DEVIN_MODEL=$LEAD bash "$REPO/e2e/images/run.sh" > "$WORK/s1-$name.log" 2>&1; rc=$?
  verdict "STAGE1.images" "the image shrink + OCR card cases pass on Devin" "exit=$rc $(tail -3 "$WORK/s1-$name.log" | tr '\n' ' ' | cut -c1-300)" $([ $rc = 0 ] && echo 1 || echo 0) >/dev/null
}

for s in $STAGES; do
  case $s in D0) run_d0;; LIVE) run_live;; CREDITS) run_credits;; STAGE1) run_stage1;; esac
done

python3 - "$V" "$OUT" "$DATE" "$(cd "$REPO" && git rev-parse --short HEAD)" "$DEVIN_V" "$KLARK_V" "$LEAD" "$WORKER" "$CREDITS_LINE" "$ATTEMPTS" <<'PY'
import json, sys
v, out, date, commit, devin, klark, lead, worker, credits, attempts = sys.argv[1:11]
rows = [json.loads(l) for l in open(v) if l.strip()]
L = ["# Devin real-host e2e %s" % date, "",
     "- commit %s, Devin %s, klark %s" % (commit, devin, klark),
     "- lead model: %s, worker model: %s (Devin's connected small models; no astra / claude / -high variants)" % (lead, worker),
     "- credits banner: %s" % credits,
     "- attempts per live cell: up to %s, stop at first pass; a pass after a fail is a FLAKE" % attempts,
     "- Devin custom subagents are EXPERIMENTAL (Devin's own label)", "",
     "| cell | pass | attempts | expected | observed |", "|---|---|---|---|---|"]
for r in rows:
    flag = "PASS" if r["pass"] else "FAIL"
    if r["pass"] and r["attempts"] > 1: flag = "PASS (FLAKE)"
    L.append("| %s | %s | %s | %s | %s |" % (r["cell"], flag, r["attempts"], r["expected"].replace("|", "/")[:160], r["observed"].replace("|", "/")[:200]))
fails = [r["cell"] for r in rows if not r["pass"]]; flakes = [r["cell"] for r in rows if r["pass"] and r["attempts"] > 1]
L += ["", "pass %d / %d; failed: %s; flaky: %s" % (len(rows) - len(fails), len(rows), ", ".join(fails) or "none", ", ".join(flakes) or "none")]
open(out, "w").write("\n".join(L) + "\n"); print("\n".join(L[-3:])); print("wrote", out)
sys.exit(1 if fails else 0)
PY
