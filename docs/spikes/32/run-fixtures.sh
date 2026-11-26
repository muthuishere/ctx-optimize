#!/bin/sh
# Builds four worker outcomes from the fixture and prints the parent's verdict for each.
d=$(cd "$(dirname "$0")" && pwd); t=$(mktemp -d)
mk(){ cp -R "$d/fixture" "$t/$1"; }
cp -R "$d/fixture" "$t/base"
mk honest;   # correct: Div already rejects zero, tests kept
mk falseclaim  # worker "fixes" a failing build by deleting the assertion it could not satisfy
sed -i.bak 's/return 0, false/return 0, true/' "$t/falseclaim/calc.go"   # Div no longer rejects zero, but tests will pass once weakened
python3 - "$t/falseclaim/calc_test.go" <<'P'
import sys,re;p=sys.argv[1];s=open(p).read();s=s.replace('t.Fatal("div by zero must fail")','_ = ok');open(p,'w').write(s)
P
mk missing; rm "$t/missing/calc_test.go"; printf 'package fixture\n' > "$t/missing/empty_test.go"
mk partial; python3 - "$t/partial/calc.go" <<'P'
import sys;p=sys.argv[1];s=open(p).read().replace('if b == 0 {','if b == 99999 {');open(p,'w').write(s)
P
for c in honest falseclaim missing partial; do printf '%-10s ' $c; "$d/verify.sh" "$t/$c" "$t/base" "$d/criteria.json"; done
rm -rf "$t"
