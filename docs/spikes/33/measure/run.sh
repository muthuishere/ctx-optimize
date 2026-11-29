#!/bin/sh
# Live invocation-rate measurement for #33 (claude haiku, project-only settings).
# usage: run.sh <arm-dir> <prompt-id> <n> <outfile>   arms: skill | skill+ptr (see README.md)
arm=$1; pid=$2; n=$3; out=$4
case $pid in
 pos) P="Implement a REST-style todo module across 4 files: models.go, store.go, handlers.go and handlers_test.go in this repo. Acceptance: 'go test ./...' exits 0 and 'go vet ./...' exits 0. Start by deciding how you will do it.";;
 chat) P="What is the fibonacci sequence, and what are the first 10 numbers? Explain briefly in chat.";;
 tiny) P="In a new file fib.go write a one-function Go program printing the first 10 fibonacci numbers.";;
esac
i=0
while [ $i -lt $n ]; do
  (cd "$arm" && claude -p --model haiku --strict-mcp-config --setting-sources project --max-turns ${MAXTURNS:-2} --output-format stream-json --verbose "$P" 2>/dev/null) |
  python3 -c "
import sys,json
skill=0;deleg=0;cost=0
for l in sys.stdin:
    try:j=json.loads(l)
    except: continue
    if j.get('type')=='assistant':
        for c in j['message']['content']:
            if c['type']=='tool_use':
                if c['name']=='Skill' and 'delegate' in json.dumps(c['input']): skill=1
                if 'delegate run' in json.dumps(c['input']): deleg=1
    if j.get('type')=='result': cost=j.get('total_cost_usd') or 0
print(json.dumps({'arm':'$(basename $arm)','prompt':'$pid','skill':skill,'delegate_cmd':deleg,'cost':cost}))
" >> "$out"
  i=$((i+1))
done
