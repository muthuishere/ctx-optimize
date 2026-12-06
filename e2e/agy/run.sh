#!/usr/bin/env bash
# AGY (Google Antigravity CLI) real-host e2e, EXPERIMENTAL (ADR 2026-12-07-agy-host). Runs ONLY inside the klark
# session KLARK_SESSION (default ctx-optimize0test): if it is not running this script stops, it never starts it.
# The REAL agy 1.5.25 runs against ctx-e2e's FAKE Gemini-wire model (AGY_LLM_GATEWAY_URL, dummy key): no paid call,
# no login. HOME, XDG and the store are pinned to a temp dir; the guard snapshots the real ~/ctxoptimize config,
# audit log and Claude/Devin settings before and after and the run fails if any changed.
# Asserts (each a PASS/FAIL line): hook install into the temp ~/.gemini/config/hooks.json (grouped PostToolUse,
# owner key, no PreToolUse); a second install is byte-identical; the model receives a compressed result
# (<=2000 B, "Original:", spill followed: bytes_in > bytes_shown) and an audit row with host=agy; uninstall removes
# only our owner key. NOT covered: image shrink (no lane), delegation, a real model.
# Usage: bash e2e/agy/run.sh
set -u
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
REPO=$(cd "$(dirname "$0")/../.." && pwd)
KS=${KLARK_SESSION:-ctx-optimize0test}
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-agy.XXXXXX"); WORK=$(cd "$WORK" && pwd -P)
trap 'ctxo_guard_finish $?' EXIT
OUT="$REPO/e2e/results/agy-$(date +%Y-%m-%d)-$$.md"; mkdir -p "$(dirname "$OUT")" "$WORK/bin"
pass=0; fail=0
log() { printf '%s\n' "$*" | tee -a "$OUT"; }
ok() { pass=$((pass+1)); log "- PASS $1"; }
no() { fail=$((fail+1)); log "- FAIL $1"; }
if ! klark --session "$KS" workspace list >"$WORK/ws.json" 2>&1 || grep -q server_not_running "$WORK/ws.json"; then
  log "BLOCKED: klark session $KS is not running. Not starting it, not testing elsewhere."; exit 3
fi
BIN="$WORK/bin/ctx-optimize"
(cd "$REPO" && go build -o "$BIN" ./cmd/ctx-optimize && go build -o "$WORK/bin/ctx-e2e" ./cmd/ctx-e2e) || { log "build failed"; exit 1; }
log "# agy host e2e $(date -u +%FT%TZ)  commit $(cd "$REPO" && git rev-parse --short HEAD)  agy $(agy --version 2>&1 | head -1)  work $WORK"

# 1) installer, in a pinned HOME
H="$WORK/home"; ST="$WORK/store"; mkdir -p "$H" "$ST"
ctxo_pin_claude_dir "$H/.claude"
ctxo_cell install
inst() { HOME="$H" XDG_CONFIG_HOME="$H/.config" CTX_OPTIMIZE_STORE="$ST" PATH="$WORK/bin:$PATH" "$BIN" "$@"; }
inst install --agy --compress >"$WORK/i1.log" 2>&1
HJ="$H/.gemini/config/hooks.json"
python3 - "$HJ" <<'PY' && ok "installer wrote the grouped PostToolUse owner entry (matcher + hooks, --host agy, no PreToolUse)" || no "hooks.json shape wrong: $(head -c 300 "$WORK/i1.log")"
import json, sys
d = json.load(open(sys.argv[1])); o = d["ctx-optimize"]
g = o["PostToolUse"][0]
assert "PreToolUse" not in o and g["matcher"] and "--host agy" in g["hooks"][0]["command"] and g["hooks"][0]["type"] == "command"
PY
cp "$HJ" "$WORK/h1.json"; inst install --agy --compress >/dev/null 2>&1
cmp -s "$HJ" "$WORK/h1.json" && ok "a second install is byte-identical" || no "second install changed hooks.json"

# 2) the real agy through the fake model, hooks installed by the harness's own setup (install --agy --compress)
ctxo_cell run
KLARK_SESSION="$KS" CTX_OPTIMIZE_BIN="$BIN" "$WORK/bin/ctx-e2e" run --host agy --no-egress-guard --keep --json compress-large-bash >"$WORK/e2e.json" 2>&1
python3 - "$WORK/e2e.json" <<'PY' > "$WORK/e2e.txt" 2>&1; cat "$WORK/e2e.txt" >> "$OUT"
import json, sys, os
d = json.load(open(sys.argv[1]))[0]
print("scenario pass=%s model_calls=%s" % (d["pass"], d.get("model_calls")))
for f in d.get("failures") or []: print("  failure:", f)
for l in open(os.path.join(d["work_dir"], "store", "compress.ndjson")):
    e = json.loads(l)
    if e.get("host") == "agy": print("ROW", e["tool"], e["outcome"], "in=%d shown=%d out=%d spilled=%s" % (e["bytes_in"], e["bytes_shown"], e["bytes_out"], e.get("spilled")))
PY
grep -q "scenario pass=True" "$WORK/e2e.txt" && ok "real agy: the model received a compressed result (<=2000 B, Original:, compress row)" || no "scenario failed: $(head -3 "$WORK/e2e.txt")"
grep -q "ROW shell compressed .* spilled=True" "$WORK/e2e.txt" && ok "the spill file AGY wrote was followed (bytes_in > bytes_shown, host=agy row)" || no "no spilled compressed agy row"

# 3) uninstall removes only our owner key
printf '%s' '{"klark":{"PreInvocation":[{"command":"x","type":"command"}]},' > /dev/null
python3 - "$HJ" <<'PY'
import json, sys
p = sys.argv[1]; d = json.load(open(p)); d["klark"] = {"PreInvocation": [{"command": "x", "timeout": 10, "type": "command"}]}
json.dump(d, open(p, "w"), indent=2, sort_keys=True)
PY
inst uninstall >/dev/null 2>&1
python3 - "$HJ" <<'PY' && ok "uninstall removed only the ctx-optimize owner key" || no "uninstall left or over-removed: $(head -c 300 "$HJ" 2>&1)"
import json, sys
d = json.load(open(sys.argv[1])); assert "ctx-optimize" not in d and "klark" in d
PY
log ""; log "pass=$pass fail=$fail"
[ "$fail" -eq 0 ]
