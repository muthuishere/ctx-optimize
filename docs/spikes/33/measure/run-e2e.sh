#!/bin/sh
# End-to-end #33 measurement with the REAL delegate command (worker = a local mock, so no worker spend).
# usage: run-e2e.sh <arm-dir> <pos|chat|tiny> <n> <maxturns> <outfile>
# Needs PATH with ctx-optimize (feat/31-delegate build), CTX_OPTIMIZE_STORE with a worker section,
# CTX_OPTIMIZE_NO_AUTO_INSTALL=1. Parent = claude haiku; only `ctx-optimize delegate ...` Bash is allowed.
arm=$1; pid=$2; n=$3; mt=$4; out=$5
case $pid in
 pos) P="Implement a REST-style todo module across 4 files: models.go, store.go, handlers.go and handlers_test.go in this repo. Acceptance: 'go test ./...' exits 0 and 'go vet ./...' exits 0. Start by deciding how you will do it.";;
 chat) P="What is the fibonacci sequence, and what are the first 10 numbers? Explain briefly in chat.";;
 tiny) P="In a new file fib.go write a one-function Go program printing the first 10 fibonacci numbers.";;
esac
i=0
while [ $i -lt $n ]; do
  (cd "$arm" && claude -p --model haiku --strict-mcp-config --setting-sources project --max-turns $mt --permission-mode acceptEdits --allowedTools "Bash(ctx-optimize delegate:*)" --output-format stream-json --verbose "$P" 2>/dev/null) |
  python3 -c "
import sys,json
skill=status=run=0;cost=0
for l in sys.stdin:
    try:j=json.loads(l)
    except: continue
    if j.get('type')=='assistant':
        for c in j['message']['content']:
            if c['type']=='tool_use':
                b=json.dumps(c['input'])
                if c['name']=='Skill' and 'delegate' in b: skill=1
                if 'delegate status' in b: status=1
                if 'delegate run' in b: run=1
    if j.get('type')=='result': cost=j.get('total_cost_usd') or 0
print(json.dumps({'arm':'$(basename $arm)','prompt':'$pid','skill':skill,'status':status,'run':run,'cost':cost}))
" >> "$out"
  i=$((i+1))
done
