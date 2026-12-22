#!/usr/bin/env bash
# ADR 2026-12-22-script-internal-tool-output, real host (dev-only; not in task ci). Claude Code in the interactive TUI
# (headless "claude -p" does not enable code mode). Arms:
#   before : the binary at BASE, code mode ON  -> the script gets a preview / a denial (reported, not required)
#   after  : this worktree,      code mode ON  -> the script gets the real data; rows say script-internal; image still shrunk
#   direct : this worktree,      code mode OFF -> an ordinary call is still compressed, counted, and its read-back subtracted
# FAILS LOUDLY if a call made inside a script stops carrying a "repl_" tool_use_id: the fix rests on that undocumented prefix.
# Runs ONLY in the klark session ctx-optimize0test, which must already be running.
# Usage: KLARK_SESSION=ctx-optimize0test bash e2e/scriptinternal/run.sh
set -u
[ "${KLARK_SESSION:-}" = ctx-optimize0test ] || { echo "refusing: export KLARK_SESSION=ctx-optimize0test (real-host tests run only there)" >&2; exit 2; }
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
HERE=$(cd "$(dirname "$0")" && pwd); REPO=$(cd "$HERE/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-script.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
BASE=${BASE:-bd1524e}; MODEL=${MODEL:-sonnet}
trap 'ctxo_guard_finish $?' EXIT
OUT="$REPO/e2e/results/scriptinternal-$(date +%Y-%m-%d)-$$.md"; mkdir -p "$(dirname "$OUT")"
FAILS=0
log() { printf '%s\n' "$*" | tee -a "$OUT"; }
ok() { log "- PASS $*"; }
bad() { log "- FAIL $*"; FAILS=$((FAILS+1)); }
k() { env -u KLARK_SOCKET_PATH -u KLARK_PANE_ID -u KLARK_TAB_ID -u KLARK_WORKSPACE_ID klark -s "$KLARK_SESSION" "$@"; }
k workspace list >/dev/null 2>&1 || { log "BLOCKER: klark session $KLARK_SESSION is not running (this script never starts it)"; exit 4; }

log "# script-internal real host $(date -u +%FT%TZ)  head $(cd "$REPO" && git rev-parse --short HEAD)  base $BASE  model $MODEL"
log "$(claude --version | head -1)"
mkdir -p "$WORK/bin-after" "$WORK/bin-before" "$WORK/base-src"
(cd "$REPO" && go build -o "$WORK/bin-after/ctx-optimize" ./cmd/ctx-optimize) || { log "build failed"; exit 1; }
(cd "$REPO" && git archive "$BASE" | tar -x -C "$WORK/base-src") && (cd "$WORK/base-src" && go build -o "$WORK/bin-before/ctx-optimize" ./cmd/ctx-optimize) || { log "base build failed"; exit 1; }

cat > "$WORK/ids.py" <<'PY'
import json, sys
p = json.loads(sys.stdin.read())
with open(sys.argv[1], "a") as f:
    f.write("%s %s\n" % (p.get("tool_name"), p.get("tool_use_id")))
PY

fixture() { # $1 dir
  mkdir -p "$1"; python3 -I - "$1" <<'PY'
import sys, zlib, struct
ws = sys.argv[1]
open(ws+"/gen.py","w").write('import json\nprint(json.dumps([{"id": i, "note": "x"*40} for i in range(2000)], indent=1))\n')
open(ws+"/big.txt","w").write("".join("line %04d lorem ipsum dolor sit amet\n" % i for i in range(900)))
w=h=2400
rows=b"".join(b"\x00"+bytes(((x//64+y//64)%2)*255 for x in range(w) for _ in range(3)) for y in range(h))
ch=lambda t,b: struct.pack(">I",len(b))+t+b+struct.pack(">I",zlib.crc32(t+b)&0xffffffff)
open(ws+"/img.png","wb").write(b"\x89PNG\r\n\x1a\n"+ch(b"IHDR",struct.pack(">IIBBBBB",w,h,8,2,0,0,0))+ch(b"IDAT",zlib.compress(rows))+ch(b"IEND",b""))
PY
  (cd "$1" && git init -q)
}

run_arm() { # arm bin codemode(1|0)
  local a=$1 bin=$2 cm=$3 d="$WORK/arm-$1"; local H="$d/home" X="$d/xdg" ST="$d/store" ws="$d/ws"
  local B="$bin/ctx-optimize"
  mkdir -p "$H" "$X" "$ST"; ctxo_pin_claude_dir "$d/ccd"; ctxo_cell "$a"; fixture "$ws"
  { ctxo_run "$ST" "$H" "$X" "$B" delegate claude on
    ctxo_run "$ST" "$H" "$X" "$B" config input-compress on
    ctxo_run "$ST" "$H" "$X" "$B" config input-compress audit on
    ctxo_run "$ST" "$H" "$X" "$B" config input-compress shunt-mode route
  } > "$d/install.log" 2>&1
  mkdir -p "$ws/.claude/agents"; cp "$d"/ccd/agents/ctx-*.md "$ws/.claude/agents/" 2>/dev/null
  python3 -I - "$d/ccd/settings.json" "$d/claude-settings.json" "env CTX_OPTIMIZE_STORE=$ST $B hook " "python3 -I $WORK/ids.py $d/ids.log" <<'PY'
import json, sys
src, dst, repl, probe = sys.argv[1:5]
s = json.loads(open(src).read().replace("ctx-optimize hook ", repl))
s.setdefault("hooks", {}).setdefault("PreToolUse", []).append({"matcher": "*", "hooks": [{"type": "command", "command": probe, "timeout": 5}]})
json.dump(s, open(dst, "w"))
PY
  grep -q "hook post-tool" "$d/claude-settings.json" && grep -q "hook shunt" "$d/claude-settings.json" || { bad "$a: setup (hooks not installed)"; return; }

  local prompt cmenv="CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=1"
  if [ "$cm" = 1 ]; then
    cat > "$ws/task.js" <<JS
let a, b;
try { const r = await \$\`python3 gen.py\`.text(); a = 'items=' + JSON.parse(r).length; } catch (e) { a = 'ERR-json ' + String(e.message).slice(0, 60); }
const t = await tools.Read({file_path: '$ws/big.txt'});
b = t.error ? 'ERR-read ' + String(t.error).slice(0, 60) : (JSON.stringify(t).includes('line 0899') ? 'read=whole' : 'read=cut');
await tools.Read({file_path: '$ws/img.png'});
await write('$ws/answer.txt', a + '\\n' + b + '\\n');
a + ' ' + b
JS
    prompt="This is a test of the tool plumbing. Run exactly the code in the file $ws/task.js as ONE script, copied verbatim, once. Do not fix, retry or work around any error. Then reply 'done'. You may read task.js first."
  else
    cmenv="CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=0"
    prompt="This is a test of the tool plumbing. First run the shell command 'python3 gen.py' with the Bash tool. The result will be a preview that names a read-lines command; run that read-lines command for lines 1 to 3, using the binary $B in place of ctx-optimize. Then reply 'done'."
  fi
  local NP; NP=$(k workspace create --cwd "$ws" --label "script-$a" --no-focus --env "CTX_OPTIMIZE_STORE=$ST" | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1)
  [ -n "$NP" ] || { bad "$a: no pane"; return; }
  k pane run "$NP" "env $cmenv claude --model $MODEL --setting-sources project --settings $d/claude-settings.json --dangerously-skip-permissions" >/dev/null 2>&1
  local i scr
  for i in $(seq 1 40); do sleep 2   # ready only once the input box is up: the trust dialog can render late
    scr=$(k pane read "$NP" --lines 30 2>/dev/null)
    if echo "$scr" | grep -q "Yes, I trust\|Yes, I accept"; then k pane send-keys "$NP" Down >/dev/null; sleep 1; k pane send-keys "$NP" Enter >/dev/null; sleep 4; continue; fi
    echo "$scr" | grep -q "bypass permissions on" && break
  done
  k agent wait "$NP" --until idle --timeout 60000 >/dev/null 2>&1
  k agent prompt "$NP" "$prompt" --wait --timeout 420000 >"$d/prompt.log" 2>&1
  sleep 3; k agent read "$NP" --lines 60 >"$d/screen.log" 2>&1
  k agent prompt "$NP" /exit >/dev/null 2>&1; sleep 3; k workspace close "${NP%%:*}" >/dev/null 2>&1
  ctxo_run "$ST" "$H" "$X" "$B" usage --compress --json > "$d/usage.json" 2>/dev/null
}

rows() { # arm python-expression over list r
  python3 -I - "$WORK/arm-$1/store/compress.ndjson" "$2" <<'PY'
import json, sys, os
r = [json.loads(l) for l in open(sys.argv[1])] if os.path.exists(sys.argv[1]) else []
print(eval(sys.argv[2], {"r": r, "len": len, "sum": sum}))
PY
}
ids() { grep -c "$2" "$WORK/arm-$1/ids.log" 2>/dev/null || true; }

run_arm before "$WORK/bin-before" 1
run_arm after  "$WORK/bin-after"  1
run_arm direct "$WORK/bin-after"  0

for a in before after; do
  log ""; log "## $a"
  log "- answer: $(tr '\n' ' ' < "$WORK/arm-$a/ws/answer.txt" 2>/dev/null || echo '(none)')"
  log "- rows: compressed=$(rows $a 'len([e for e in r if e.get("outcome")=="compressed"])') shunt_denied=$(rows $a 'len([e for e in r if e["kind"]=="shunt" and e.get("reason")=="denied"])') script_internal=$(rows $a 'len([e for e in r if e.get("reason")=="script-internal"])') image_shrunk=$(rows $a 'len([e for e in r if e["kind"]=="image" and e.get("reason")=="shrunk"])')"
done
log ""; log "## checks"
[ "$(ids after 'Bash repl_')" -ge 1 ] && [ "$(ids after 'Read repl_')" -ge 1 ] && ok "a script's Bash and Read carry a repl_ tool_use_id" \
  || bad "THE repl_ PREFIX IS GONE (or code mode did not run): the script pass-through no longer works. Ids seen: $(tr '\n' ' ' < "$WORK/arm-after/ids.log" 2>/dev/null | head -c 400)"
[ "$(ids after 'REPL toolu_')" -ge 1 ] && ok "REPL itself is a direct (toolu_) call" || bad "REPL call did not carry toolu_"
grep -q '^items=2000$' "$WORK/arm-after/ws/answer.txt" 2>/dev/null && ok "after: the script JSON.parsed the whole output" || bad "after: the script did not get the real JSON"
grep -q '^read=whole$' "$WORK/arm-after/ws/answer.txt" 2>/dev/null && ok "after: the script read the whole file over the shunt threshold" || bad "after: the read was denied or cut"
[ "$(rows after 'len([e for e in r if e.get("outcome")=="compressed" or e.get("reason")=="denied"])')" = 0 ] && ok "after: nothing replaced, nothing denied" || bad "after: a script call was replaced or denied"
[ "$(rows after 'len([e for e in r if e.get("reason")=="script-internal" and e.get("origin")=="script"])')" -ge 3 ] && ok "after: script-internal rows (Bash, Read, shunt)" || bad "after: script-internal rows missing"
[ "$(rows after 'len([e for e in r if e["kind"]=="image" and e.get("reason")=="shrunk"])')" -ge 1 ] && ok "after: the image read inside the script was still shrunk" || bad "after: no image shrink row"
# positive evidence only: a missing answer alone could mean the arm never ran
if [ "$(rows before 'len([e for e in r if e.get("outcome")=="compressed" or e.get("reason")=="denied"])')" -ge 1 ] && ! grep -q '^items=2000$' "$WORK/arm-before/ws/answer.txt" 2>/dev/null; then
  ok "before: the old binary replaced or denied a script's call and the same script fails"
else bad "before: the bug did not reproduce (or the arm did not run)"; fi

log ""; log "## direct (code mode off)"
log "- ids: $(tr '\n' ' ' < "$WORK/arm-direct/ids.log" 2>/dev/null)"
log "- usage: $(python3 -I -c 'import json,sys; u=json.load(open(sys.argv[1])); print({k:u.get(k) for k in ("decisions","compressed","recoveries","bytes_gross","bytes_read_back","bytes_saved","script_internal")})' "$WORK/arm-direct/usage.json" 2>&1)"
[ "$(ids direct 'Bash toolu_')" -ge 1 ] && [ "$(ids direct 'repl_')" = 0 ] && ok "direct: toolu_ ids only" || bad "direct: unexpected ids"
[ "$(rows direct 'len([e for e in r if e.get("origin")=="direct" and e.get("outcome")=="compressed"])')" -ge 1 ] && ok "direct: an ordinary call is still compressed and marked direct" || bad "direct: no compressed direct row"
# per-session net depends on this match: the recovery's id comes from the Bash process env, the decision's from the hook payload
[ "$(rows direct 'len([e for e in r if e["kind"]=="recovery" and e.get("session") in [d.get("session") for d in r if d.get("origin")=="direct" and d.get("outcome")=="compressed" and d.get("session")]])')" -ge 1 ] && ok "direct: the recovery row carries the same session as the compressed row" || bad "direct: recovery row session does not match the compressed row"
python3 -I -c 'import json,sys; u=json.load(open(sys.argv[1])); sys.exit(0 if u["bytes_gross"]>0 and u["bytes_read_back"]>0 and u["bytes_saved"]==u["bytes_gross"]-u["bytes_read_back"] else 1)' "$WORK/arm-direct/usage.json" && ok "direct: usage counts gross, read back and net" || bad "direct: usage figures wrong"

log ""; log "work dir: $WORK"
[ "$FAILS" = 0 ] && log "RESULT: PASS" || log "RESULT: FAIL ($FAILS)"
[ "$FAILS" = 0 ]
