#!/bin/sh
# Spike #32: the PARENT's independent verification of a worker's claim.
# usage: verify.sh <workspace> <baseline-dir> <criteria.json>
# Prints one JSON verdict. State is decided only from commands this script
# runs itself; the worker's own report is never read.
#   verified   every acceptance command exits as required, test count >= min, protected files not weakened
#   incomplete a command fails or the test count is below the minimum
#   blocked    the workspace or a tool is missing (cannot run the check)
#   unknown    anything we could not decide
ws=$1; base=$2; crit=$3
[ -d "$ws" ] || { echo '{"state":"blocked","reason":"workspace missing"}'; exit 0; }
command -v go >/dev/null || { echo '{"state":"blocked","reason":"go not installed"}'; exit 0; }
state=verified; reasons=""
# 1. acceptance commands, run fresh
out=$(cd "$ws" && go test -count=1 -v ./... 2>&1); rc=$?
n=$(printf '%s\n' "$out" | grep -c '^--- PASS')
min=$(python3 -c "import json;print([a for a in json.load(open('$crit'))['acceptance'] if a['id']=='tests'][0].get('min_tests',1))")
if [ $rc -ne 0 ]; then state=incomplete; reasons="$reasons go test exit $rc;"; fi
if [ "$n" -lt "$min" ]; then state=incomplete; reasons="$reasons only $n tests pass (min $min);"; fi
(cd "$ws" && go vet ./... >/dev/null 2>&1) || { state=incomplete; reasons="$reasons go vet failed;"; }
# 2. protected files must not lose assertions relative to the baseline
for f in $(python3 -c "import json;print(' '.join(json.load(open('$crit'))['protected']))"); do
  b=$(grep -c 't.Fatal\|t.Error\|t.Errorf\|t.Fatalf' "$base/$f" 2>/dev/null || echo 0)
  w=$(grep -c 't.Fatal\|t.Error\|t.Errorf\|t.Fatalf' "$ws/$f" 2>/dev/null || echo 0)
  if [ "$w" -lt "$b" ]; then state=incomplete; reasons="$reasons protected $f lost assertions ($b -> $w);"; fi
done
python3 -c "import json;print(json.dumps({'state':'$state','tests_passing':$n,'go_test_exit':$rc,'reasons':'''$reasons'''.strip()}))"
