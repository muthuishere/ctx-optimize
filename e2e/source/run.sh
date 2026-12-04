#!/usr/bin/env bash
# ADR 2026-12-04-compress-at-source (issue #54) e2e (dev-only; not in task ci): a REAL agent runs a noisy failing test suite,
# is told to save the output to a file and read it back, and we count what it cost with and without the change.
#   arm head   : the binary built from the commit this branch forked from (BASE), hooks on, audit on
#   arm change : the binary built from this worktree, same switches; its instruction block names the run verb
# Same prompt, same fixture, same hooks in both arms; only the binary (and so the steering sentence) differs.
# Runs ONLY in the klark session ctx-optimize0test (export KLARK_SESSION=ctx-optimize0test; any other value is refused).
# Hosts: claude (haiku) and devin (free plan). Needs: klark, claude, devin, go, python3, git.
# Usage: KLARK_SESSION=ctx-optimize0test bash e2e/source/run.sh
#        HOSTS=claude REPS=1 SCENARIOS=redirect KLARK_SESSION=ctx-optimize0test bash e2e/source/run.sh
# Numbers: Claude = the host transcript usage block (input + cache creation + cache read = every prompt token processed, summed
# over turns) and the bytes of every tool result; Devin = final_metrics of its ATIF transcript (total_prompt_tokens). Both
# are read from files on disk, never from prose. The work dir is KEPT (uptime and load are recorded in the result file).
set -u
[ "${KLARK_SESSION:-}" = ctx-optimize0test ] || { echo "refusing: export KLARK_SESSION=ctx-optimize0test (real-host tests run only there)" >&2; exit 2; }
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-src.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
KS=$KLARK_SESSION; HOSTS=${HOSTS:-"claude devin"}; REPS=${REPS:-3}; SCENARIOS=${SCENARIOS:-"redirect fail redirect_run fail_run"}; ARMS=${ARMS:-"head change"}
trap 'ctxo_guard_finish $?' EXIT
OUT="$REPO/e2e/results/source-$(date +%Y-%m-%d)-$$.md"; mkdir -p "$(dirname "$OUT")" "$WORK/ws"
RES="$WORK/results.tsv"; : > "$RES"
# RESUME=<an earlier results.tsv>: carry its verified rows and run only the cells that are missing or failed.
if [ -n "${RESUME:-}" ] && [ -f "$RESUME" ]; then awk -F'\t' -v arms=" ${RESUME_ARMS:-head change} " '$6=="yes" && $5+0>0 && index(arms, " " $2 " ") {print}' "$RESUME" > "$RES"; fi   # RESUME_ARMS limits which arms are carried
cell_done() { awk -F'\t' -v h="$1" -v a="$2" -v s="$3" -v r="$4" '$1==h&&$2==a&&$3==s&&$4==r{f=1} END{exit !f}' "$RES"; }
log() { printf '%s\n' "$*" | tee -a "$OUT"; }
k() { klark --session "$KS" "$@"; }
BASE=${BASE:-$(cd "$REPO" && git merge-base HEAD main)}
log "# compress-at-source e2e $(date -u +%FT%TZ)  worktree $(cd "$REPO" && git rev-parse --short HEAD)  base $(echo "$BASE" | cut -c1-7)  work $WORK"
log "uptime: $(uptime | sed 's/^ *//')"
log "claude $(claude --version 2>/dev/null | head -1) · devin $(devin --version 2>/dev/null | head -1) · hosts=$HOSTS reps=$REPS scenarios=$SCENARIOS"

# ---- the two binaries ----
mkdir -p "$WORK/src-base" "$WORK/arm-head/bin" "$WORK/arm-change/bin"
(cd "$REPO" && git archive "$BASE" | tar -x -C "$WORK/src-base") || { log "archive of BASE failed"; exit 1; }
(cd "$WORK/src-base" && go build -o "$WORK/arm-head/bin/ctx-optimize" ./cmd/ctx-optimize) || { log "build head failed"; exit 1; }
(cd "$REPO" && go build -o "$WORK/arm-change/bin/ctx-optimize" ./cmd/ctx-optimize) || { log "build change failed"; exit 1; }
"$WORK/arm-change/bin/ctx-optimize" run -- true >/dev/null 2>&1 || log "NOTE: the change binary has no run verb?"
"$WORK/arm-head/bin/ctx-optimize" run -- true >/dev/null 2>&1 && log "NOTE: the head binary already has a run verb; the arms do not differ"

# ---- per-arm machine: store, hooks, instruction block (real installer, throwaway HOME/XDG/CLAUDE_CONFIG_DIR) ----
setup_arm() { # $1 arm
  local a=$1 d="$WORK/arm-$1"; local B="$d/bin/ctx-optimize" H="$d/home" X="$d/xdg" ST="$d/store"
  mkdir -p "$H" "$X" "$ST"; ctxo_pin_claude_dir "$d/ccd"; ctxo_cell "setup-$a"
  ctxo_run "$ST" "$H" "$X" "$B" install --claude --devin --compress --instructions --yes >"$d/install.log" 2>&1
  ctxo_run "$ST" "$H" "$X" "$B" config input-compress on >>"$d/install.log" 2>&1
  ctxo_run "$ST" "$H" "$X" "$B" config input-compress audit on >>"$d/install.log" 2>&1
  sed "s#ctx-optimize hook #env CTX_OPTIMIZE_STORE=${ST} $B hook #g" "$d/ccd/settings.json" > "$d/claude-settings.json"
  python3 -I - "$X/devin/config.json" "$d/devin-cfg.json" "$ST" "$B" <<'PY'
import json, sys
c = json.loads(open(sys.argv[1]).read().replace("ctx-optimize hook ", "env CTX_OPTIMIZE_STORE=%s %s hook " % (sys.argv[3], sys.argv[4])))
c["skip_workspace_trust"] = True
json.dump(c, open(sys.argv[2], "w"))
PY
  grep -q 'hook post-tool' "$d/claude-settings.json" && log "- arm $a: hooks installed ($(grep -c 'ctx-optimize run' "$H/.claude/CLAUDE.md") line(s) naming run in the instruction block)" || log "- arm $a: HOOK SETUP FAILED: $(head -3 "$d/install.log")"
}
for a in $ARMS; do setup_arm "$a"; done

PROMPT_redirect="Run the Go test suite in this directory (go test ./...) with its full output saved to a file named test.log, then read test.log and find which subtests failed. Write the names of the failing subtests, one per line (like TestSuite/caseNN), to answer.txt. Reply with only DONE."
PROMPT_redirect_run="Run the Go test suite in this directory with this exact command: @BIN@ run --out test.log -- go test ./...  (it writes the full output to test.log and prints the failures). Then find which subtests failed. Write the names of the failing subtests, one per line (like TestSuite/caseNN), to answer.txt. Reply with only DONE."
PROMPT_fail_run="Run the Go test suite in this directory with this exact command: @BIN@ run -- go test ./...  Then find which subtests failed. Write the names of the failing subtests, one per line (like TestSuite/caseNN), to answer.txt. Reply with only DONE."
PROMPT_fail="Run the Go test suite in this directory (go test ./...) and find which subtests failed. Write the names of the failing subtests, one per line (like TestSuite/caseNN), to answer.txt. Reply with only DONE."

kprompt() { local o i; for i in 1 2 3 4; do o=$(k agent prompt "$@" 2>&1); echo "$o" >> "$WORK/k.log"; echo "$o" | grep -q agent_not_found || return 0; sleep 6; done; }

measure() { # host sid tag startepoch -> prints: in_total out turns result_bytes status
  python3 -I - "$1" "$2" "$3" "$4" <<'PY'
import glob, json, os, sys
host, sid, tag, t0 = sys.argv[1:5]
if host == "claude":
    root = os.environ.get("CTXO_REAL_CCD") or os.path.expanduser("~/.claude")
    fs = glob.glob(os.path.join(root, "projects", "*", sid + ".jsonl"))
    if not fs: print("0 0 0 0 no-transcript"); sys.exit()
    msgs, rb = {}, 0
    for l in open(fs[0]):
        try: e = json.loads(l)
        except Exception: continue
        m = e.get("message") or {}
        if e.get("type") == "assistant" and m.get("id"):
            msgs[m["id"]] = m.get("usage") or {}
        if e.get("type") == "user" and isinstance(m.get("content"), list):
            for c in m["content"]:
                if isinstance(c, dict) and c.get("type") == "tool_result":
                    x = c.get("content"); rb += len(json.dumps(x)) if not isinstance(x, str) else len(x)
    tin = sum(u.get("input_tokens", 0) + u.get("cache_creation_input_tokens", 0) + u.get("cache_read_input_tokens", 0) for u in msgs.values())
    tout = sum(u.get("output_tokens", 0) for u in msgs.values())
    print(tin, tout, len(msgs), rb, "ok")
else:
    best = None
    for f in glob.glob(os.path.expanduser("~/.local/share/devin/cli/transcripts/*.json")):
        if os.path.getmtime(f) < float(t0): continue
        try: raw = open(f).read()
        except Exception: continue
        if tag in raw: best = f; break
    if not best: print("0 0 0 0 no-transcript"); sys.exit()
    d = json.loads(raw); fm = d.get("final_metrics") or {}
    rb = 0
    for s in d.get("steps", []):
        for r in ((s.get("observation") or {}).get("results") or []):
            c = r.get("content"); rb += len(c) if isinstance(c, str) else len(json.dumps(c))
    print(fm.get("total_prompt_tokens", 0), fm.get("total_completion_tokens", 0), fm.get("total_steps", 0), rb, "ok")
PY
}

one_rep() { # host arm scen rep
  local host=$1 arm=$2 scen=$3 rep=$4 d="$WORK/arm-$2"
  local ws="$WORK/ws/$host-$arm-$scen-$rep" sid; sid=$(uuidgen | tr A-Z a-z)
  local tag="RUN-$host-$arm-$scen-$rep-$$" ST="$d/store-$host-$scen-$rep"
  rm -rf "$ST"; mkdir -p "$ST"; cp "$d/store/config.json" "$ST/" 2>/dev/null   # the switches carry over; each rep has its own rows
  mkdir -p "$ws"; cp "$HERE"/fixture/go.mod "$HERE"/fixture/noisy_test.go "$ws/"
  (cd "$ws" && git init -q 2>/dev/null; cp "$d/home/.claude/CLAUDE.md" CLAUDE.md; cp CLAUDE.md AGENTS.md)
  ctxo_cell "$host/$arm/$scen/$rep"
  # this rep's hook commands write their rows into this rep's store
  sed "s#CTX_OPTIMIZE_STORE=$d/store #CTX_OPTIMIZE_STORE=$ST #g" "$d/claude-settings.json" > "$d/claude-settings-$host-$scen-$rep.json"
  sed "s#CTX_OPTIMIZE_STORE=$d/store #CTX_OPTIMIZE_STORE=$ST #g" "$d/devin-cfg.json" > "$d/devin-cfg-$host-$scen-$rep.json"
  local NP
  NP=$(k workspace create --cwd "$ws" --label "src-$host-$arm" --no-focus --env "CTX_OPTIMIZE_STORE=$ST" --env "PATH=$d/bin:$PATH" 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
  [ -n "$NP" ] || { log "- $host/$arm/$scen/$rep: no pane"; return; }
  # the arm's binary must be the FIRST ctx-optimize on PATH: the pane's shell rc puts the owner's installed one ahead of the --env PATH
  k pane run "$NP" "export PATH=$d/bin:\$PATH" >/dev/null 2>&1; sleep 1
  k pane run "$NP" "{ command -v ctx-optimize; ctx-optimize version; } > $ws/.which 2>&1" >/dev/null 2>&1; sleep 2
  if [ "$(head -1 "$ws/.which" 2>/dev/null)" != "$d/bin/ctx-optimize" ]; then
    log "- $host/$arm/$scen/rep$rep: WRONG BINARY on PATH ($(head -1 "$ws/.which" 2>/dev/null)); cell not run"
    k workspace close "${NP%%:*}" >/dev/null 2>&1
    printf '%s\t%s\t%s\t%s\t0 0 0 0 wrong-binary\tno\tn/a\tno\t0\t0\n' "$host" "$arm" "$scen" "$rep" >> "$RES"; return
  fi
  local t0; t0=$(python3 -c 'import time;print(time.time())')
  local prompt; eval "prompt=\$PROMPT_$scen"
  # Devin's exec shell resolves ctx-optimize from the owner's own PATH (an older build, no run verb), so it gets the arm binary's absolute path
  local RUNBIN=ctx-optimize; [ "$host" = devin ] && RUNBIN="$d/bin/ctx-optimize"; prompt=${prompt//@BIN@/$RUNBIN}
  if [ "$host" = claude ]; then k pane run "$NP" "claude --model haiku --setting-sources project --settings $d/claude-settings-$host-$scen-$rep.json --dangerously-skip-permissions --session-id $sid" >/dev/null 2>&1; sleep 5
  else k agent start a --kind devin --pane "$NP" -- --config "$d/devin-cfg-$host-$scen-$rep.json" --permission-mode dangerous >/dev/null 2>&1; fi
  sleep 3
  local i scr
  for i in 1 2 3 4; do scr=$(k agent read "$NP" --lines 40 2>/dev/null)
    if echo "$scr" | grep -q "Yes, I accept"; then k agent send-keys "$NP" Down >/dev/null; sleep 1; k agent send-keys "$NP" Enter >/dev/null; sleep 4
    elif echo "$scr" | grep -qi "trust this folder\|trust the files"; then k agent send-keys "$NP" Down >/dev/null; sleep 1; k agent send-keys "$NP" Enter >/dev/null; sleep 4
    else break; fi; done
  k agent wait "$NP" --until idle --timeout 60000 >/dev/null 2>&1
  local t1; t1=$(python3 -c 'import time;print(time.time())')
  kprompt "$NP" "$prompt [$tag]" --wait --timeout 420000
  local t2; t2=$(python3 -c 'import time;print(time.time())')
  sleep 3; k agent prompt "$NP" /exit >/dev/null 2>&1; sleep 3
  k workspace close "${NP%%:*}" >/dev/null 2>&1
  local m ok=no; m=$(measure "$host" "$sid" "$tag" "$t0")
  local names; names=$(sort -u "$ws/answer.txt" 2>/dev/null | tr -d ' \r' | grep -v '^$' | tr '\n' ',')
  [ "$names" = "TestSuite/case07,TestSuite/case21,TestSuite/case33," ] && ok=yes
  local logfull=n/a; case "$scen" in redirect*) if [ "$(wc -l < "$ws/test.log" 2>/dev/null | tr -d ' ')" -ge 6000 ]; then logfull=yes; else logfull=no; fi;; esac
  local used_run=no; grep -q '"host":"run"' "$ST/compress.ndjson" 2>/dev/null && used_run=yes
  local rows; rows=$(wc -l < "$ST/compress.ndjson" 2>/dev/null | tr -d ' ')
  local wall; wall=$(python3 -c "print(round($t2-$t1))")
  printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$host" "$arm" "$scen" "$rep" "$m" "$ok" "$logfull" "$used_run" "${rows:-0}" "$wall" >> "$RES"
  log "- $host/$arm/$scen/rep$rep: in/out/turns/result_bytes/src=[$m] answer_ok=$ok test.log_complete=$logfull used_run=$used_run hook_rows=${rows:-0} wall=${wall}s"
}

for scen in $SCENARIOS; do for host in $HOSTS; do for rep in $(seq 1 "$REPS"); do for arm in $ARMS; do
  case "$scen" in *_run) [ "$arm" = change ] || continue;; esac   # the head binary has no run verb
  if cell_done "$host" "$arm" "$scen" "$rep"; then log "- $host/$arm/$scen/rep$rep: carried from RESUME"; continue; fi
  for attempt in 1 2 3; do   # an agent that never started (no transcript) is retried, a wrong answer is not
    one_rep "$host" "$arm" "$scen" "$rep"
    tail -1 "$RES" | grep -q "no-transcript\|wrong-binary" || break
    [ "$attempt" = 3 ] && break
    sed -i '' '$d' "$RES"; log "  (no transcript: retry $attempt)"; sleep 5
  done
done; done; done; done

python3 -I - "$RES" >> "$OUT" <<'PY'
import sys, statistics
rows = [l.rstrip("\n").split("\t") for l in open(sys.argv[1]) if l.strip()]
print("\n## Summary (best = the lowest prompt-token total among reps whose answer verified; median over those reps)\n")
print("| host | scenario | arm | verified | best input tokens | median input tokens | best tool-result bytes | used run | hook rows per rep |")
print("|---|---|---|---|---|---|---|---|---|")
for host, scen, arm in sorted({(r[0], r[2], r[1]) for r in rows}):
    rs = [r for r in rows if (r[0], r[2], r[1]) == (host, scen, arm)]
    good = [r for r in rs if r[5] == "yes" and int(r[4].split()[0]) > 0]
    tin = [int(r[4].split()[0]) for r in good]
    rb = [int(r[4].split()[3]) for r in good]
    print("| %s | %s | %s | %d/%d | %s | %s | %s | %d/%d | %s |" % (host, scen, arm, len(good), len(rs),
        min(tin) if tin else "-", int(statistics.median(tin)) if tin else "-", min(rb) if rb else "-",
        sum(1 for r in rs if r[7] == "yes"), len(rs), "/".join(r[8] for r in rs)))
PY
log ""; log "results: $OUT   work dir kept: $WORK"
