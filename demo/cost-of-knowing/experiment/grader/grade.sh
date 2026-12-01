#!/usr/bin/env bash
# Grade one finished arm: grade.sh <gson-checkout> [out.json]
# 1. behaviour: compile the checkout's main sources with javac and run grader/Hidden.java (one PASS/FAIL line per check)
# 2. conventions: the new constant is documented/tested where the existing ToNumberPolicy constants are (see PROMPT.md)
# Same script, same inputs for every arm. Exit 0 only if everything passes.
set -u
WT=${1:?checkout}; OUTJ=${2:-/dev/stdout}
HERE=$(cd "$(dirname "$0")" && pwd); HARNESS="$HERE/../harness"
T=$(mktemp -d /tmp/grade.XXXXXX)
TASK=${TASK:-1}; N=LONG_OR_BIG_DECIMAL
HID=Hidden.java; [ "$TASK" = 2 ] && HID=Hidden2.java
{ BUILD_OUT="$T/b" bash "$HARNESS/build.sh" "$WT" "$HERE/$HID"; } > "$T/run.txt" 2>&1; rc=$?
compiled=true; grep -q "COMPILE FAILED" "$T/run.txt" && compiled=false
beh_pass=$(grep -c '^PASS ' "$T/run.txt"); beh_fail=$(grep -c '^FAIL ' "$T/run.txt")
G="$WT/gson/src"
chk() { grep -q "$N" "$1" 2>/dev/null && echo true || echo false; }
if [ "$TASK" = 2 ]; then
  N=setMaxNestingDepth
  d_policy=$(chk "$G/main/java/com/google/gson/GsonBuilder.java")
  d_strategy=$(grep -q "$N" "$WT/UserGuide.md" 2>/dev/null && echo true || echo false)
  d_unit=$(chk "$G/test/java/com/google/gson/GsonBuilderTest.java")
  d_func=$(grep -rq "$N" "$G/test/java/com/google/gson/functional" 2>/dev/null && echo true || echo false)
  d_old=$(grep -q "setObjectToNumberStrategy" "$G/main/java/com/google/gson/GsonBuilder.java" && echo true || echo false)
else
d_policy=$(chk "$G/main/java/com/google/gson/ToNumberPolicy.java")
d_strategy=$(chk "$G/main/java/com/google/gson/ToNumberStrategy.java")
d_unit=$(chk "$G/test/java/com/google/gson/ToNumberPolicyTest.java")
d_func=$(chk "$G/test/java/com/google/gson/functional/ToNumberPolicyFunctionalTest.java")
d_old=$(grep -q "LONG_OR_DOUBLE" "$G/main/java/com/google/gson/ToNumberStrategy.java" && echo true || echo false)
fi
total=11; ok=$beh_pass
for v in $d_policy $d_strategy $d_unit $d_func; do [ "$v" = true ] && ok=$((ok+1)); done
python3 - "$OUTJ" "$compiled" "$beh_pass" "$beh_fail" "$d_policy" "$d_strategy" "$d_unit" "$d_func" "$d_old" "$T/run.txt" <<'PY'
import json, sys
o, compiled, bp, bf, *flags, runtxt = sys.argv[1:]
dp, ds, du, df, do = [f == "true" for f in flags]
res = {"compiled": compiled == "true", "behaviour_pass": int(bp), "behaviour_fail": int(bf), "behaviour_total": int(bp) + int(bf),
       "convention": {"ToNumberPolicy.java": dp, "ToNumberStrategy.java": ds, "ToNumberPolicyTest.java": du,
                      "ToNumberPolicyFunctionalTest.java": df},
       "old_constant_still_documented": do,
       "lines": [l for l in open(runtxt).read().splitlines() if l.startswith(("PASS", "FAIL", "SUMMARY"))]}
res["score"] = res["behaviour_pass"] + sum(res["convention"].values()); res["score_max"] = res["behaviour_total"] + 4
res["all_pass"] = res["compiled"] and res["behaviour_fail"] == 0 and  all(res["convention"].values())
s = json.dumps(res, indent=1)
(open(o, "w").write(s + "\n") if o != "/dev/stdout" else print(s))
sys.exit(0 if res["all_pass"] else 1)
PY
rc=$?; rm -rf "$T"; exit $rc
