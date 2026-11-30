#!/usr/bin/env bash
# Worktree-aware store e2e (openspec/changes/2026-11-29-worktree-aware-store; dev-only, not in task ci): REAL Claude Code
# (haiku) and REAL Devin (free plan) answer from the store of the checkout they run in. Scratch fixture repo with a pinned
# name and 2 modules; commit A has computeInvoiceTax, commit B renames it computeLineTax and adds a caller. Main checkout
# at B, worktree "old" at A, worktree "same" at B. Panes run ONLY inside klark session KLARK_SESSION (default
# ctx-optimize0test), one throwaway workspace per question, closed afterwards. Binaries are built from this tree into a
# scratch bin dir that is first on PATH for the panes only; CTX_OPTIMIZE_STORE is a scratch dir. Assertions read the CLI
# output, store files and the hosts' own transcripts (Claude jsonl, Devin sessions.db), never what a model said it did.
# Usage: bash e2e/worktree-store.sh            (HOSTS="claude devin" by default; HOSTS=claude to run one)
set -u
. "$(cd "$(dirname "$0")" && pwd)/lib/guard.sh"
export PYTHONDONTWRITEBYTECODE=1
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-wt.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
KS=${KLARK_SESSION:-ctx-optimize0test}; HOSTS=${HOSTS:-"claude devin"}
BIN="$WORK/bin/ctx-optimize"; DATE=$(date +%Y-%m-%d); OUT="$REPO/e2e/results/$DATE-worktree-store-$$.md"; V="$WORK/verdicts.ndjson"; : > "$V"
PY="$HERE/worktree-store.py"; ST="$WORK/store"; FX="$WORK/fx"; OLD="$WORK/old"; SAME="$WORK/same"
mkdir -p "$WORK/bin" "$ST" "$(dirname "$OUT")"
k() { klark --session "$KS" "$@"; }
log() { printf '%s\n' "$*"; }
rec() { python3 "$PY" rec "$V" "$1" "$2" "$3" "$4" "$5"; log "[$( [ "$3" = 1 ] && echo PASS || echo FAIL )] $1 $2: $4"; }
WSLIST=""
trap 'ctxo_rc=$?; for w in $WSLIST; do k workspace close "$w" >/dev/null 2>&1; done; ctxo_guard_finish "$ctxo_rc"' EXIT
# (the pane's shell rc re-prepends ~/.local/bin, so each pane re-exports PATH before its agent starts)
# Panes get a ZDOTDIR whose rc files source the real ones and then put a logging shim (SHIM, which execs the binary built
# here) first on PATH again, so login/interactive shells of BOTH hosts resolve it; shim.log is the proof which binary ran.
SHIM="$WORK/shim"; ZD="$WORK/zdot"; mkdir -p "$SHIM" "$ZD"
printf '#!/bin/sh\nprintf "%%s\\t%%s\\n" "$PWD" "$*" >> "%s/shim.log"\nexec "%s" "$@"\n' "$WORK" "$BIN" > "$SHIM/ctx-optimize"; chmod +x "$SHIM/ctx-optimize"; : > "$WORK/shim.log"
for r in zshenv zprofile zshrc zlogin; do printf '[ -f "$HOME/.%s" ] && source "$HOME/.%s"\nexport PATH="%s:$PATH"\n' "$r" "$r" "$SHIM" > "$ZD/.$r"; done
# every ctx-optimize call outside the panes: scratch store, no first-run auto-install into the real HOME
cx() { ctxo_store_run "$ST" env CTX_OPTIMIZE_NO_AUTO_INSTALL=1 PATH="$WORK/bin:$PATH" "$BIN" "$@"; }
gitq() { git -c user.email=e2e@example.com -c user.name=e2e "$@"; }

(cd "$REPO" && go build -o "$BIN" ./cmd/ctx-optimize && go build -o "$WORK/bin/ctx-optimize-adapters" ./cmd/ctx-optimize-adapters) || { log "build failed"; exit 1; }

# hook configs from the real installer in a throwaway HOME / XDG, pinned to the binary built here (as e2e/switches)
H="$WORK/home"; X="$WORK/xdg"; mkdir -p "$H" "$X"
ctxo_pin_claude_dir "$H/.claude"
ctxo_run "$WORK/inst" "$H" "$X" env CTX_OPTIMIZE_NO_AUTO_INSTALL=1 "$BIN" install --claude --devin --yes >"$WORK/install.log" 2>&1 || { log "install failed"; cat "$WORK/install.log"; exit 1; }
sed "s#ctx-optimize hook #$BIN hook #g" "$H/.claude/settings.json" > "$WORK/claude-settings.json"
python3 - "$X/devin/config.json" "$WORK/devin-cfg.json" "$BIN" <<'PYX'
import json, sys
c = json.loads(open(sys.argv[1]).read().replace("ctx-optimize hook ", sys.argv[3] + " hook ")); c["skip_workspace_trust"] = True
json.dump(c, open(sys.argv[2], "w"))
PYX
CLAUDE_V=$(claude --version 2>/dev/null | head -1); DEVIN_V=$(devin --version 2>/dev/null | head -1); KLARK_V=$(klark --version 2>/dev/null | head -1)
python3 - "$WORK/meta.json" "$DATE" "$(cd "$REPO" && git rev-parse --short HEAD)" "$CLAUDE_V" "$DEVIN_V" "$KLARK_V" "$$" <<'PYX'
import json, sys
json.dump(dict(zip(["date", "commit", "claude", "devin", "klark", "run"], sys.argv[2:])), open(sys.argv[1], "w"))
PYX
log "work $WORK  claude=$CLAUDE_V devin=$DEVIN_V"

# ---- fixture: scratch repo, pinned name, 2 modules; A has computeInvoiceTax, B renames it and adds a caller
mkdir -p "$FX/billing" "$FX/shipping" "$FX/.ctxoptimize"; cd "$FX" && gitq init -q -b main
cat > billing/tax.go <<'EOF'
package billing

// computeInvoiceTax returns the tax on an invoice total.
func computeInvoiceTax(total float64) float64 {
	return total * 0.2
}
EOF
cat > shipping/ship.go <<'EOF'
package shipping

// Quote returns the shipping cost.
func Quote(kg float64) float64 {
	return kg * 1.5
}
EOF
printf 'module billing\n\ngo 1.21\n' > billing/go.mod; printf 'module shipping\n\ngo 1.21\n' > shipping/go.mod
echo '{"name":"wtdemo","modules":[{"path":"billing"},{"path":"shipping"}]}' > .ctxoptimize/config.json
cx init >"$WORK/init.log" 2>&1 || { log "init failed"; cat "$WORK/init.log"; exit 1; }
gitq add -A && gitq commit -qm "A: computeInvoiceTax" && gitq tag A
cat > billing/tax.go <<'EOF'
package billing

// computeLineTax returns the tax on one invoice line.
func computeLineTax(total float64) float64 {
	return total * 0.2
}

// InvoiceTotal sums lines with tax.
func InvoiceTotal(lines []float64) float64 {
	t := 0.0
	for _, l := range lines {
		t += l + computeLineTax(l)
	}
	return t
}
EOF
gitq commit -qam "B: rename to computeLineTax, add a caller" && gitq tag B
gitq worktree add -q "$OLD" A && gitq worktree add -q "$SAME" B || { log "worktree add failed"; exit 1; }
sha_main() { (cd "$ST/wtdemo" && find . -type f ! -path './metrics/*' | sort | while read -r f; do shasum -a 256 "$f"; done); }

# ---- 1. up in main, wt-same (linked), wt-old (gather or copy, never fresh)
cd "$OLD"; F0=$(cx fresh 2>&1); S0=$(ls "$ST")
if echo "$S0" | grep -q 'wt-old'; then c=0; else c=1; fi
if ! echo "$F0" | grep -qiE 'up to date|fresh: fresh|^fresh$'; then d=1; else d=0; fi
rec s1-old-prefresh cli $((c & d)) "wt-old before any up: fresh does not claim up to date, and the read verb created no store dir" "fresh=$(echo "$F0" | head -2 | tr '\n' ' ') stores=$(echo $S0)"
cd "$FX"; UM=$(cx up 2>&1); echo "$UM" > "$WORK/up-main.log"
n=$(echo "$UM" | grep -c 'reused'); [ -f "$ST/wtdemo/billing/graph/nodes.ndjson" ] && g=1 || g=0
rec s1-main-up cli $(( (n == 0) & g )) "main up gathers from source (no reused line), billing + shipping + root stores written" "reused lines=$n; $(echo "$UM" | grep -E '^(code|added)' | head -3 | tr '\n' ' ')"
sha_main > "$WORK/main-hash-before.txt"
cd "$SAME"; US=$(cx up 2>&1); echo "$US" > "$WORK/up-same.log"; n=$(echo "$US" | grep -c 'reused (linked'); gl=$(echo "$US" | grep -c 'code: ')
i1=$(stat -f %i "$ST/wtdemo/billing/graph/nodes.ndjson"); i2=$(stat -f %i "$ST/wtdemo--wt-same/billing/graph/nodes.ndjson" 2>/dev/null)
[ "$i1" = "$i2" ] && hl=1 || hl=0
rec s1-same-up cli $(( (n >= 2) & (gl == 0) & hl )) "wt-same up prints 'reused (linked' for the modules, gathers nothing, billing nodes.ndjson is the same inode as main's" "linked lines=$n gathered=$gl inode main=$i1 same=$i2; $(echo "$US" | grep reused | sed 's#from .*/store/#from store/#' | tr '\n' ' ')"
cd "$OLD"; UO=$(cx up 2>&1); echo "$UO" > "$WORK/up-old.log"
nl=$(echo "$UO" | grep -c 'reused (linked'); nc=$(echo "$UO" | grep -c 'reused (copied'); gl=$(echo "$UO" | grep -c 'code: ')
if echo "$UO" | grep -qiE 'up to date|already fresh'; then fr=1; else fr=0; fi
rec s1-old-up cli $(( (nl == 0) & ((nc + gl) >= 1) & (fr == 0) & (gl >= 1) )) "wt-old (other commit) up never links or claims fresh: billing gathered (changed), unchanged modules copied" "linked=$nl copied=$nc gathered=$gl"
cd "$OLD"; FO=$(cx fresh 2>&1)
rec s1-old-fresh cli $(echo "$FO" | grep -qiE 'stale|not gathered|behind' && echo 0 || echo 1) "fresh in wt-old after its own up does not report stale/not-gathered" "fresh=$(echo "$FO" | head -3 | tr '\n' ' ')"

# ---- 2/3. the host panes
start_agent() { # $1 pane $2 host $3 session-id | devin config copy
  local P=$1
  if [ "$2" = claude ]; then k pane run "$P" "claude --model haiku --setting-sources project --settings $WORK/claude-settings.json --session-id $3" >/dev/null 2>&1; sleep 5
  else
    local n o
    for n in 1 2 3 4 5 6 7 8 9 10; do o=$(k agent start a --kind devin --pane "$P" -- --config "$3" --permission-mode dangerous 2>&1); echo "$n $o" >> "$WORK/start.log"; echo "$o" | grep -q '"error"' || { sleep 5; k agent get "$P" >/dev/null 2>&1 && break; }; sleep 4; done
  fi
  sleep 3
  local i scr
  for i in 1 2 3 4; do
    scr=$(k agent read "$P" --lines 40 2>/dev/null)
    if echo "$scr" | grep -q "Yes, I accept"; then k agent send-keys "$P" Down >/dev/null; sleep 1; k agent send-keys "$P" Enter >/dev/null; sleep 4
    elif echo "$scr" | grep -qi "trust this folder\|trust the files"; then k agent send-keys "$P" Down >/dev/null; sleep 1; k agent send-keys "$P" Enter >/dev/null; sleep 4
    else break; fi
  done
  k agent wait "$P" --until idle --timeout 60000 >/dev/null 2>&1
}
kprompt() { local o i; for i in 1 2 3 4; do o=$(k agent prompt "$@" 2>&1); echo "$o" >> "$WORK/k.log"; echo "$o" | grep -q agent_not_found || return 0; sleep 6; done; }
QUESTION="what function computes tax in billing? answer with the exact name and file:line, using ctx-optimize"

ask_host() { # host where(old|main)
  local host=$1 where=$2 dir name sid cfg key NP w
  [ "$where" = old ] && dir=$OLD || dir=$FX
  name="$host-$where"; sid=$(uuidgen | tr A-Z a-z); cfg="$WORK/devin-cfg-$name.json"; cp "$WORK/devin-cfg.json" "$cfg"
  key=$sid; [ "$host" = devin ] && key=$dir
  NP=$(k workspace create --cwd "$dir" --label "wt-$name" --no-focus --env "CTX_OPTIMIZE_STORE=$ST" --env "CTX_OPTIMIZE_NO_AUTO_INSTALL=1" --env "PATH=$SHIM:$WORK/bin:$PATH" --env "ZDOTDIR=$ZD" 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
  [ -n "$NP" ] || { rec "ask-$where-pane" $host 0 "workspace/pane created in $KS" "none"; return; }
  WSLIST="$WSLIST ${NP%%:*}"
  sleep 3; n0=$(wc -l < "$WORK/shim.log" | tr -d ' ')
  if [ "$host" = claude ]; then start_agent "$NP" claude "$sid"; else start_agent "$NP" devin "$cfg"; fi
  kprompt "$NP" "$QUESTION" --wait --timeout 240000; sleep 3
  k agent wait "$NP" --until idle --timeout 60000 >/dev/null 2>&1
  k agent prompt "$NP" /exit >/dev/null 2>&1; sleep 2
  hits=$(tail -n +$((n0 + 1)) "$WORK/shim.log" | grep -c "^$dir"$'\t' || true)
  rec "ask-$where-binary" $host $([ "$hits" -ge 1 ] && echo 1 || echo 0) "the pane ran the binary built from this tree (shim.log rows with cwd $where, $hits)" "$(tail -n +$((n0 + 1)) "$WORK/shim.log" | grep "^$dir"$'\t' | head -2 | sed "s#$WORK#W#g" | tr '\t\n' ' :')"
  python3 "$PY" observe "$host" "$key" > "$WORK/obs-$name.json" 2>"$WORK/obs-$name.err" || { log "observe failed $name: $(tail -2 "$WORK/obs-$name.err")"; echo '{"calls":[],"final":""}' > "$WORK/obs-$name.json"; }
  python3 "$PY" ask "$host" "$where" "$WORK/obs-$name.json" "$V" "$$"
  k workspace close "${NP%%:*}" >/dev/null 2>&1
}
for host in $HOSTS; do
  case $host in claude) command -v claude >/dev/null || { log "claude missing"; continue; };; devin) command -v devin >/dev/null || { log "devin missing"; continue; };; esac
  ask_host "$host" old; ask_host "$host" main
done

# ---- 4. main's graph files are byte-identical after all the wt-old / wt-same / pane activity
sha_main > "$WORK/main-hash-after.txt"
if cmp -s "$WORK/main-hash-before.txt" "$WORK/main-hash-after.txt"; then ok=1; else ok=0; fi
rec s4-main-bytes cli $ok "main store files (sha256, $(wc -l < "$WORK/main-hash-before.txt" | tr -d ' ') files, metrics excluded) identical before and after" "before=$(shasum -a 256 < "$WORK/main-hash-before.txt" | cut -c1-16) after=$(shasum -a 256 < "$WORK/main-hash-after.txt" | cut -c1-16)"

# ---- 5. remove wt-old; store gc lists exactly its store; --yes deletes it; main + wt-same stay
cd "$FX"; gitq worktree remove --force "$OLD"
GD=$(cx store gc 2>&1); echo "$GD" > "$WORK/gc-dry.log"
lst=$(echo "$GD" | grep -E '^\s+wtdemo' | awk '{print $1}' | tr '\n' ' ')
rec s5-gc-dry cli $([ "$lst" = "wtdemo--wt-old " ] && [ -d "$ST/wtdemo--wt-old" ] && echo 1 || echo 0) "store gc (dry run) lists exactly wtdemo--wt-old and deletes nothing" "listed=[$lst] dir_still_there=$([ -d "$ST/wtdemo--wt-old" ] && echo yes || echo no)"
GY=$(cx store gc --yes 2>&1); echo "$GY" > "$WORK/gc-yes.log"
left=$(ls "$ST" | grep '^wtdemo' | tr '\n' ' ')
rec s5-gc-yes cli $([ "$left" = "wtdemo wtdemo--wt-same " ] && echo 1 || echo 0) "store gc --yes deletes wtdemo--wt-old; main and wt-same stores remain" "left=[$left] audit_rows=$(grep -c gc "$ST/audit.ndjson" 2>/dev/null)"
sha_main > "$WORK/main-hash-final.txt"; cmp -s "$WORK/main-hash-before.txt" "$WORK/main-hash-final.txt" && ok=1 || ok=0
cd "$SAME"; q=$(cx query "tax billing" 2>&1 | head -30); qq=0; echo "$q" | grep -q computeLineTax && qq=1
rec s5-after-gc cli $(( ok & qq )) "after gc main bytes are still identical and wt-same still answers computeLineTax" "$(echo "$q" | grep -m1 computeLineTax)"

for w in $WSLIST; do k workspace close "$w" >/dev/null 2>&1; done; WSLIST=""
python3 "$PY" report "$V" "$OUT" "$WORK/meta.json"; rc=$?
log "results: $OUT"; exit $rc
