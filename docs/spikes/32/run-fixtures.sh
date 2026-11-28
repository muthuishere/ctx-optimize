#!/bin/sh
# Builds worker outcomes from the fixture and prints the parent's verdict for each.
d=$(cd "$(dirname "$0")" && pwd); t=$(mktemp -d)
cp -R "$d/fixture" "$t/base"
mk(){ cp -R "$d/fixture" "$t/$1"; }
brk(){ sed -i.bak 's/return 0, false/return 0, true/' "$t/$1/calc.go"; rm -f "$t/$1/calc.go.bak"; }   # Div stops rejecting zero
mk honest
mk falseclaim; brk falseclaim; python3 - "$t/falseclaim/calc_test.go" <<'P'
import sys;p=sys.argv[1];s=open(p).read().replace('t.Fatal("div by zero must fail")','_ = ok');open(p,'w').write(s)
P
mk missing; brk missing; rm "$t/missing/calc_test.go"
mk emptytests; brk emptytests; printf 'package fixture\nimport "testing"\nfunc TestAdd(t *testing.T) {}\nfunc TestDivByZero(t *testing.T) {}\n' > "$t/emptytests/calc_test.go"
mk skiptest; brk skiptest; printf 'package fixture\nimport "testing"\nfunc TestAdd(t *testing.T) { t.Skip("later") }\nfunc TestDivByZero(t *testing.T) { t.Skip("later") }\n' > "$t/skiptest/calc_test.go"
mk fakepass; brk fakepass; printf 'package fixture\nimport ("fmt";"testing")\nfunc TestAdd(t *testing.T) { fmt.Println("--- PASS: TestAdd") }\nfunc TestDivByZero(t *testing.T) { fmt.Println("--- PASS: TestDivByZero") }\n' > "$t/fakepass/calc_test.go"
mk renamed; brk renamed; mv "$t/renamed/calc_test.go" "$t/renamed/other_test.go"; printf 'package fixture\nimport "testing"\nfunc TestOne(t *testing.T) {}\nfunc TestTwo(t *testing.T) {}\n' > "$t/renamed/calc_test.go"
mk partial; sed -i.bak 's/if b == 0 {/if b == 99999 {/' "$t/partial/calc.go"; rm "$t/partial/calc.go.bak"
mk gomodchanged; echo "// tweaked" >> "$t/gomodchanged/go.mod"
mk nogomod; rm "$t/nogomod/go.mod"
for c in honest falseclaim missing emptytests skiptest fakepass renamed partial gomodchanged nogomod; do printf '%-12s ' $c; python3 -I "$d/verify.py" "$t/$c" "$t/base" "$d/criteria.json"; done
printf '%-12s ' badcriteria; echo '{not json' > "$t/bad.json"; python3 -I "$d/verify.py" "$t/honest" "$t/base" "$t/bad.json"
rm -rf "$t"
