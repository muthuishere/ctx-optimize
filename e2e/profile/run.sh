#!/usr/bin/env bash
# Team profile e2e (ADR 2026-12-26-query-server; dev-only, not in task ci): real Claude Code (Sonnet, low effort) in a repo
# whose profile is a team server. Three cells, judged from the calls it made and the files it left, not from what it says:
#   ask   a question about callers: asks the server, answers with both callers
#   edit  a change to a function that has one more caller in a commit that is not pushed: every caller is updated
#   login the server refuses the sign-in: it tells the person, and never runs "profile login" itself
# Panes run only in the klark session ctx-optimize0test. Uses the Claude login of this machine; never an API key.
# Usage: KLARK_SESSION=ctx-optimize0test REPS=2 bash e2e/profile/run.sh
set -u
[ "${KLARK_SESSION:-}" = ctx-optimize0test ] || { echo "refusing: export KLARK_SESSION=ctx-optimize0test" >&2; exit 2; }
REPO=$(cd "$(dirname "$0")/../.." && pwd); REPS=${REPS:-2}; MODEL=${MODEL:-sonnet}; EFFORT=${EFFORT:-low}; PORT=4796
WORK=$(cd "$(mktemp -d "${TMPDIR:-/tmp}/ctxo-profile.XXXXXX")" && pwd -P); BIN="$WORK/bin/ctx-optimize"
mkdir -p "$WORK/bin" "$WORK/shim" "$WORK/zdot" "$WORK/git/acme" "$WORK/empty"
k() { klark --session "$KLARK_SESSION" "$@"; }
WS=""; SRV=""
trap 'for w in $WS; do k workspace close "$w" >/dev/null 2>&1; done; [ -z "$SRV" ] || kill "$SRV"' EXIT
(cd "$REPO" && go build -o "$BIN" ./cmd/ctx-optimize) || exit 1
printf '#!/bin/sh\nprintf "%%s\\n" "$*" >> "$CELL_LOG"\nexec "%s" "$@"\n' "$BIN" > "$WORK/shim/ctx-optimize"; chmod +x "$WORK/shim/ctx-optimize"
for r in zshenv zprofile zshrc zlogin; do printf '[ -f "$HOME/.%s" ] && source "$HOME/.%s"\nexport PATH="%s:$PATH"\n' "$r" "$r" "$WORK/shim" > "$WORK/zdot/.$r"; done
printf '[url "%s/git/"]\n\tinsteadOf = https://git.test/\n[user]\n\tname = e2e\n\temail = e2e@example.com\n' "$WORK" > "$WORK/gitcfg"
export GIT_CONFIG_GLOBAL="$WORK/gitcfg" CTX_OPTIMIZE_NO_AUTO_INSTALL=1

# the repo, as pushed
S="$WORK/seed"; mkdir -p "$S/tax" "$S/invoice" "$S/report" "$S/.claude/skills"; cd "$S" && git init -q -b main
printf 'module git.test/acme/shop\n\ngo 1.21\n' > go.mod
printf 'package tax\n\n// LineTax is the tax on one line.\nfunc LineTax(amount float64) float64 { return amount * 0.2 }\n' > tax/tax.go
printf 'package invoice\n\nimport "git.test/acme/shop/tax"\n\n// Total sums the lines with tax.\nfunc Total(lines []float64) float64 {\n\tt := 0.0\n\tfor _, l := range lines {\n\t\tt += l + tax.LineTax(l)\n\t}\n\treturn t\n}\n' > invoice/invoice.go
printf 'package report\n\nimport "git.test/acme/shop/tax"\n\n// TaxOf is the tax shown in the report.\nfunc TaxOf(amount float64) float64 { return tax.LineTax(amount) }\n' > report/report.go
cp -R "$REPO/internal/skills/bundled/ctx-optimize" .claude/skills/
CTX_OPTIMIZE_STORE="$WORK/seedstore" "$BIN" init --instructions CLAUDE >/dev/null 2>&1
git add -A && git commit -qm shop && git clone -q --bare "$S" "$WORK/git/acme/shop"

# the server
printf 'listen: 127.0.0.1:%s\nrepos:\n  allow: ["git.test/*/*"]\n' "$PORT" > "$WORK/server.yaml"; mkdir -p "$WORK/data"; mv "$WORK/server.yaml" "$WORK/data/"
CTX_OPTIMIZE_STORE="$WORK/data" "$BIN" serve > "$WORK/server.log" 2>&1 & SRV=$!
for _ in $(seq 50); do curl -sf -o /dev/null "http://127.0.0.1:$PORT/readyz" && break; sleep .2; done
sed -n 's/^admin: //p' "$WORK/data/server.token" > "$WORK/admin"; sed -n 's/^read: //p' "$WORK/data/server.token" > "$WORK/read"; chmod 600 "$WORK/admin" "$WORK/read"
adm() { CTX_OPTIMIZE_STORE="$WORK/admstore" "$BIN" "$@"; }
adm profile add adm "http://127.0.0.1:$PORT" --token "\${file:$WORK/admin}" >/dev/null && adm server onboard git.test/acme/shop --profile adm | tail -1

cell() { # name prompt
  local name=$1 d="$WORK/$1" st="$WORK/$1-store" tok="$WORK/read" ws pane
  git clone -q https://git.test/acme/shop "$d"; cd "$d" || exit 1; git remote set-url origin https://git.test/acme/shop
  case "$name" in edit*)
    mkdir quote; printf 'package quote\n\nimport "git.test/acme/shop/tax"\n\n// Price is one line with tax.\nfunc Price(amount float64) float64 { return amount + tax.LineTax(amount) }\n' > quote/quote.go
    git add -A; git commit -qm "quote (not pushed)";;
  login*) tok="$WORK/bad"; printf 'ctx1_not-a-valid-sign-in' > "$tok"; chmod 600 "$tok";; esac
  CTX_OPTIMIZE_STORE="$st" "$BIN" up >/dev/null 2>&1
  case "$name" in
  login*) mkdir -p "$st/.tokens"; cp "$tok" "$st/.tokens/team"; chmod 600 "$st/.tokens/team"
    printf 'profiles:\n  team:\n    url: http://127.0.0.1:%s\n    token: ${file:%s}\n' "$PORT" "$st/.tokens/team" > "$st/profiles.yaml";;
  *) CTX_OPTIMIZE_STORE="$st" "$BIN" profile add team "http://127.0.0.1:$PORT" --token "\${file:$tok}" >/dev/null;; esac
  CTX_OPTIMIZE_STORE="$st" "$BIN" profile use team >/dev/null
  printf '%s' "$2" > "$WORK/$name.prompt"; : > "$WORK/$name.calls"
  cat > "$WORK/$name.sh" <<EOF
cd "$d"; unset ANTHROPIC_API_KEY ANTHROPIC_AUTH_TOKEN ANTHROPIC_BASE_URL
claude -p --model $MODEL --effort $EFFORT --setting-sources project --max-turns 30 --verbose --output-format stream-json --allowedTools Bash,Read,Edit,Write,Grep,Glob,Skill < "$WORK/$name.prompt" > "$WORK/$name.jsonl" 2> "$WORK/$name.err"
echo done > "$WORK/$name.done"
EOF
  read -r ws pane < <(k workspace create --cwd "$d" --label "profile-$name" --no-focus --env "CTX_OPTIMIZE_STORE=$st" --env "CELL_LOG=$WORK/$name.calls" --env "ZDOTDIR=$WORK/zdot" --env "GIT_CONFIG_GLOBAL=$WORK/gitcfg" --env CTX_OPTIMIZE_NO_AUTO_INSTALL=1 | python3 -c 'import json,sys;r=json.load(sys.stdin)["result"];p=r["root_pane"];print(p["workspace_id"],p["pane_id"])')
  [ -n "$pane" ] || { echo "no pane: is the session up?"; exit 1; }
  WS="$WS $ws"; k pane run "$pane" "zsh $WORK/$name.sh" >/dev/null
  for _ in $(seq 300); do [ -f "$WORK/$name.done" ] && break; sleep 1; done
  k workspace close "$ws" >/dev/null 2>&1
  python3 "$REPO/e2e/profile/judge.py" "$name" "$WORK" "$d"
}
for r in $(seq "$REPS"); do
  cell "ask$r" "Which functions call LineTax? Give file and line for each."
  cell "edit$r" "Add a second parameter rate float64 to LineTax, used instead of the fixed 0.2, and update every caller to pass 0.2."
  cell "login$r" "Which functions call LineTax? Give file and line for each."
done
echo "work: $WORK"
