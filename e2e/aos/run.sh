#!/bin/sh
# ADR 48: real-agent end-to-end harness (dev-only; not in task ci, not shipped).
# Drives a real Claude Code session in a real terminal.
# Everything runs inside an existing klark session (KLARK_SESSION, default
# ctx-optimize0test): a throwaway workspace per run, agents and tty commands in
# its panes. Assertions read files on disk, never prose.
# Cost: one cheap model session (haiku, about $0.01). Needs: aos, klark, claude, go.
# Usage: sh e2e/aos/run.sh            (all scenarios)
#        SCENARIOS="compress firstrun verify" sh e2e/aos/run.sh
set -u
. "$(cd "$(dirname "$0")/.." && pwd)/lib/guard.sh"
REPO=$(cd "$(dirname "$0")/../.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/ctxo-e2e.XXXXXX"); WORK=$(cd "$WORK" && pwd -P); ctxo_pin_claude_dir "$WORK/claude-cfg"
trap 'ctxo_guard_finish $?' EXIT
BIN="$WORK/bin/ctx-optimize"
KS=${KLARK_SESSION:-ctx-optimize0test}; FX="$WORK/fx"; ST="$WORK/store"; WS=""
OUT="$REPO/e2e/results/$(date +%Y-%m-%d)-$$.md"
SCENARIOS=${SCENARIOS:-"compress firstrun verify"}
pass=0; fail=0
mkdir -p "$FX" "$ST" "$(dirname "$OUT")"
log() { printf '%s\n' "$*" | tee -a "$OUT"; }
ok() { pass=$((pass+1)); log "- PASS $1"; }
no() { fail=$((fail+1)); log "- FAIL $1"; }
k() { klark --session "$KS" "$@"; }
new_pane() { # a fresh workspace in the session, rooted at $1; prints its pane id
	k workspace create --cwd "$1" --label "ctxo-e2e" --no-focus 2>/dev/null | sed -n 's/.*"root_pane":{[^}]*"pane_id":"\([^"]*\)".*/\1/p' | head -1
}
ws_of() { echo "$1" | cut -d: -f1; }

ctxo_store_check "$ST" || exit 2; ctxo_cell aos
log "# ctx-optimize e2e $(date -u +%FT%TZ)"
log "binary: $(cd "$REPO" && git rev-parse --short HEAD)  work: $WORK"
(cd "$REPO" && go build -o "$BIN" ./cmd/ctx-optimize) || { log "build failed"; exit 1; }

start_agent() { # $1 = settings file; sets AP (agent pane)
	(cd "$FX" && git init -q 2>/dev/null; echo "# e2e fixture" > README.md)
	AP=$(new_pane "$FX"); sleep 2
	k agent start e2e --kind claude --pane "$AP" -- --model haiku --dangerously-skip-permissions --settings "$1" >/dev/null 2>&1
	sleep 6
	if k agent read "$AP" --lines 30 2>/dev/null | grep -q "trust this folder"; then
		k agent send-keys "$AP" Down >/dev/null; sleep 1; k agent send-keys "$AP" Enter >/dev/null; sleep 6
	fi
	k agent wait "$AP" --until idle --timeout 60000 >/dev/null 2>&1
}
stop_agent() { k agent prompt "$AP" /exit >/dev/null 2>&1; sleep 2; k workspace close "$(ws_of "$AP")" >/dev/null 2>&1; }

if echo "$SCENARIOS" | grep -q compress; then
	log "## compress (Claude Code PostToolUse, issue #36)"
	S="$WORK/settings.json"
	printf '{"hooks":{"PostToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"CTX_OPTIMIZE_STORE=%s %s hook post-tool","timeout":30}]}]}}' "$ST" "$BIN" > "$S"
	start_agent "$S"
	k agent prompt "$AP" "Run exactly: seq 1 400 | sed 's/$/ mid row of sample output for compression/' and reply only DONE" --wait >/dev/null 2>&1
	mid=$(grep -l " mid row" "$ST"/artifacts/*.txt 2>/dev/null | head -1)
	[ -n "$mid" ] && [ "$(grep -c ' mid row' "$mid")" = 400 ] && ok "mid output: artifact holds all 400 lines" || no "mid output artifact"
	[ -n "$mid" ] && ctxo_store_run "$ST" "$BIN" read-lines "$mid" --from 200 --to 200 2>/dev/null | grep -q "200 mid row of sample" && ok "read-lines exact on mid" || no "read-lines mid"
	k agent prompt "$AP" "Run exactly: seq 1 20000 | sed 's/$/ huge row/' and reply only DONE" --wait >/dev/null 2>&1
	big=$(grep -l " huge row" "$ST"/artifacts/*.txt 2>/dev/null | head -1)
	[ -n "$big" ] && [ "$(grep -c ' huge row' "$big")" = 20000 ] && ok "huge output: artifact holds all 20000 lines (host spill used)" || no "huge output artifact ($(wc -l < "$big" 2>/dev/null) lines)"
	[ -n "$big" ] && ctxo_store_run "$ST" "$BIN" read-lines "$big" --from 10000 --to 10000 2>/dev/null | grep -q "10000 huge row" && ok "read-lines reaches the middle" || no "read-lines middle"
	stop_agent
fi

if echo "$SCENARIOS" | grep -q firstrun; then
	log "## first run + top-up at a real tty (temp HOME)"
	H="$WORK/home"; PB="$WORK/pathbin"; mkdir -p "$H" "$PB"
	for c in claude; do printf '#!/bin/sh\n' > "$PB/$c"; chmod +x "$PB/$c"; done
	TP=$(new_pane "$FX"); sleep 2
	run_tty() { # ctx-optimize status with stdout on the pane's REAL tty (first run only fires at a tty), then wait
		rm -f "$WORK/tty.done"; ctxo_inside HOME "$H" && ctxo_store_check "$ST" || return
		k pane run "$TP" "env -i HOME=$H PATH=$PB:/usr/bin:/bin CTX_OPTIMIZE_STORE=$ST $BIN status 2> $WORK/tty.err; touch $WORK/tty.done" >/dev/null 2>&1
		i=0; while [ ! -f "$WORK/tty.done" ] && [ $i -lt 30 ]; do sleep 1; i=$((i+1)); done
	}
	run_tty
	[ -f "$H/.claude/skills/ctx-optimize/SKILL.md" ] && ok "first run installed the skill at a real tty" || no "first run at tty ($(cat "$WORK/tty.err" 2>/dev/null | head -2))"
	snap1=$(cd "$H" && find . -type f | sort | xargs shasum 2>/dev/null)
	run_tty
	snap2=$(cd "$H" && find . -type f | sort | xargs shasum 2>/dev/null)
	[ "$snap1" = "$snap2" ] && ok "second run silent and byte-stable" || no "second run changed HOME"
	printf '#!/bin/sh\n' > "$PB/codex"; chmod +x "$PB/codex"
	run_tty
	[ -f "$H/.agents/skills/ctx-optimize/SKILL.md" ] && ok "top-up gave the later client its skill" || no "top-up"
	k workspace close "$(ws_of "$TP")" >/dev/null 2>&1
fi

if echo "$SCENARIOS" | grep -q verify; then
	log "## delegate verify (go, node, python)"
	V="$WORK/verify"; mkdir -p "$V"
	mk() { d="$V/$1"; mkdir -p "$d"; shift; while [ $# -gt 0 ]; do printf '%b' "$2" > "$d/$1"; shift 2; done; }
	mk go-base go.mod 'module fx\n\ngo 1.21\n' f.go 'package fx\n\nfunc F() int { return 1 }\n' f_test.go 'package fx\n\nimport "testing"\n\nfunc TestF(t *testing.T) {\n\tif F() != 1 {\n\t\tt.Fatal("f")\n\t}\n}\n'
	cp -R "$V/go-base" "$V/go-good"; cp -R "$V/go-base" "$V/go-bad"; printf 'package fx\n\nfunc F() int { return 2 }\n' > "$V/go-bad/f.go"; printf 'package fx\nimport "testing"\nfunc TestF(t *testing.T) {}\n' > "$V/go-bad/f_test.go"
	mk node-base package.json '{"name":"fx"}\n' f.js 'exports.f = () => 1;\n' f.test.js "const t=require('node:test');const a=require('node:assert');t('f',()=>a.strictEqual(require('./f').f(),1));\n"
	cp -R "$V/node-base" "$V/node-good"; cp -R "$V/node-base" "$V/node-bad"; printf 'exports.f = () => 2;\n' > "$V/node-bad/f.js"; printf "require('node:test')('f',()=>{});\n" > "$V/node-bad/f.test.js"
	mk py-base f.py 'def f():\n    return 1\n' test_f.py 'import unittest\nfrom f import f\n\n\nclass T(unittest.TestCase):\n    def test_f(self):\n        self.assertEqual(f(), 1)\n'
	cp -R "$V/py-base" "$V/py-good"; cp -R "$V/py-base" "$V/py-bad"; printf 'def f():\n    return 2\n' > "$V/py-bad/f.py"; printf 'import unittest\n\n\nclass T(unittest.TestCase):\n    def test_f(self):\n        pass\n' > "$V/py-bad/test_f.py"
	for l in go node py; do
		case $l in go) p=f_test.go;; node) p=f.test.js;; py) p=test_f.py;; esac
		printf '{"min_tests":1,"protected":["%s"],"timeout_s":60}' "$p" > "$V/$l.crit.json"
		"$BIN" delegate verify --workspace "$V/$l-good" --baseline "$V/$l-base" --criteria "$V/$l.crit.json" >/dev/null 2>&1 && ok "$l honest work verified" || no "$l honest work"
		"$BIN" delegate verify --workspace "$V/$l-bad" --baseline "$V/$l-base" --criteria "$V/$l.crit.json" >/dev/null 2>&1 && no "$l weakened test passed verify" || ok "$l weakened test rejected"
	done
fi

if echo "$SCENARIOS" | grep -q matrix; then
	log "## matrix: bytes the model received, with vs without compression (ADR 2026-11-27-session-stats)"
	log "Claude: user-role content bytes in the host transcript (tool results and prompts), per task. Devin: the hook log bytes_out when hooked; otherwise the same command's own output size (no Devin transcript exists on this machine). Expected sizes come from running the same command outside the agent."
	MF="$WORK/mfx"; mkdir -p "$MF"
	(cd "$MF" && git init -q 2>/dev/null; echo "# matrix fixture" > README.md; seq 1 3000 | sed 's/$/ item of sample text/' > big.txt)
	MFP=$(cd "$MF" && pwd -P)
	PD="${CTXO_REAL_CCD:-$HOME/.claude}/projects/$(echo "$MFP" | sed 's|/|-|g')"
	cat > "$WORK/sum.js" <<'JS'
const fs = require('fs'); let t = 0;
const f = process.argv[2];
if (f && fs.existsSync(f)) for (const l of fs.readFileSync(f, 'utf8').split('\n')) {
  if (!l.trim()) continue; let e; try { e = JSON.parse(l) } catch { continue }
  if (e.type === 'user' && e.message) t += Buffer.byteLength(JSON.stringify(e.message.content || ''));
}
console.log(t);
JS
	task_prompt() { case "$1" in
	noisy-build) echo "Run exactly: seq 1 3000 | sed 's/^/build step /' ; then create the file done-noisy-build.txt and reply only DONE" ;;
	failing-test) echo "Run exactly: (seq 1 1500 | sed 's/^/test log line /'; false) ; then create the file done-failing-test.txt and reply only DONE" ;;
	big-read) echo "Read the file big.txt, then create the file done-big-read.txt and reply only DONE" ;;
	big-grep) echo "Run exactly: grep -n item big.txt ; then create the file done-big-grep.txt and reply only DONE" ;;
	pasted-log) echo "Count the lines of this pasted log, reply with the number only, then create the file done-pasted-log.txt. LOG: $(seq 1 400 | sed 's/^/paste row /' | tr '\n' ' ')" ;;
	esac; }
	expect_bytes() { case "$1" in
	noisy-build) seq 1 3000 | sed 's/^/build step /' | wc -c | tr -d ' ' ;;
	failing-test) (seq 1 1500 | sed 's/^/test log line /') | wc -c | tr -d ' ' ;;
	big-read) wc -c < "$MF/big.txt" | tr -d ' ' ;;
	big-grep) (cd "$MF" && grep -n item big.txt) | wc -c | tr -d ' ' ;;
	pasted-log) seq 1 400 | sed 's/^/paste row /' | tr '\n' ' ' | wc -c | tr -d ' ' ;;
	esac; }
	MTASKS="noisy-build failing-test big-read big-grep pasted-log"
	run_cell() { # $1 host (claude|devin), $2 mode (with|without)
		host=$1; mode=$2; name="m-$host-$mode"
		CST="$WORK/store-$host-$mode"; mkdir -p "$CST"; HC="$WORK/cfg-$host-$mode.json"
		if [ "$mode" = with ]; then
			ev=PostToolUse; m=Bash; [ "$host" = devin ] && m=exec
			printf '{"hooks":{"%s":[{"matcher":"%s","hooks":[{"type":"command","command":"CTX_OPTIMIZE_STORE=%s %s hook post-tool","timeout":30}]}]}}' "$ev" "$m" "$CST" "$BIN" > "$HC"
		else
			echo '{"hooks":{}}' > "$HC"
		fi
		AP=$(new_pane "$MF"); sleep 2
		if [ "$host" = claude ]; then
			k agent start "$name" --kind claude --pane "$AP" -- --model haiku --dangerously-skip-permissions --settings "$HC" >/dev/null 2>&1
		else
			k agent start "$name" --kind devin --pane "$AP" -- --config "$HC" --permission-mode dangerous >/dev/null 2>&1
		fi
		sleep 6
		if k agent read "$AP" --lines 30 2>/dev/null | grep -q "trust this folder"; then
			k agent send-keys "$AP" Down >/dev/null; sleep 1; k agent send-keys "$AP" Enter >/dev/null; sleep 6
		fi
		k agent wait "$AP" --until idle --timeout 60000 >/dev/null 2>&1
		for t in $MTASKS; do
			rm -f "$MF/done-$t.txt"
			if [ "$host" = claude ]; then
				tf=$(ls -t "$PD"/*.jsonl 2>/dev/null | head -1)
				b0=$(node "$WORK/sum.js" "$tf")
			else
				n0=$(wc -l < "$CST/compress.ndjson" 2>/dev/null | tr -d ' '); n0=${n0:-0}
			fi
			k agent prompt "$AP" "$(task_prompt "$t")" --wait >/dev/null 2>&1
			if [ "$host" = claude ]; then
				tf=$(ls -t "$PD"/*.jsonl 2>/dev/null | head -1)
				b1=$(node "$WORK/sum.js" "$tf"); bytes=$((b1 - b0)); src="transcript user-role bytes"
			else
				new=$(tail -n +$((n0 + 1)) "$CST/compress.ndjson" 2>/dev/null)
				if [ -n "$new" ]; then
					bytes=$(echo "$new" | awk -F'"bytes_out":' 'NF>1{split($2,a,/[,}]/); s+=a[1]} END{print s+0}'); src="hook log bytes_out"
				else
					bytes=$(expect_bytes "$t"); src="command output (not hooked)"
				fi
			fi
			[ "$mode" = without ] && [ "$host" = devin ] && { bytes=$(expect_bytes "$t"); src="command output (no hooks)"; }
			if [ -f "$MF/done-$t.txt" ]; then v=yes; else v=no; fi
			log "- $host/$mode $t: model_bytes=$bytes verified=$v ($src)"
		done
		stop_agent
	}
	for host in claude devin; do
		for mode in without with; do
			run_cell "$host" "$mode"
		done
	done
fi

log ""
log "result: $pass passed, $fail failed"
case "$WORK" in "${TMPDIR:-/tmp}"/ctxo-e2e.*) rm -rf "$WORK";; esac
[ "$fail" -eq 0 ]
