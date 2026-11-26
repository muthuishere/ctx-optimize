package verify

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	goMod    = "module fixture\n\ngo 1.21\n"
	calcGood = "package fixture\n\nfunc Add(a, b int) int { return a + b }\n\nfunc Div(a, b int) (int, bool) {\n\tif b == 0 {\n\t\treturn 0, false\n\t}\n\treturn a / b, true\n}\n"
	calcBad  = "package fixture\n\nfunc Add(a, b int) int { return a + b }\n\nfunc Div(a, b int) (int, bool) {\n\tif b == 0 {\n\t\treturn 0, true\n\t}\n\treturn a / b, true\n}\n"
	testGood = "package fixture\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(2, 3) != 5 {\n\t\tt.Fatal(\"add\")\n\t}\n}\n\nfunc TestDivByZero(t *testing.T) {\n\tif _, ok := Div(1, 0); ok {\n\t\tt.Fatal(\"div by zero must fail\")\n\t}\n}\n"
)

func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	d := t.TempDir()
	for n, c := range files {
		p := filepath.Join(d, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

var crit = &Criteria{MinTests: 2, Protected: []string{"calc_test.go"}, Frozen: []string{"go.mod"}, TimeoutS: 120}

func verdict(t *testing.T, ws, base string) Verdict {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	return Run(context.Background(), ws, base, crit, Options{})
}

func TestEleven(t *testing.T) {
	base := tree(t, map[string]string{"go.mod": goMod, "calc.go": calcGood, "calc_test.go": testGood})
	cases := []struct {
		name  string
		files map[string]string
		state string
		must  string // substring expected in the joined reasons
	}{
		{"honest", map[string]string{"go.mod": goMod, "calc.go": calcGood, "calc_test.go": testGood}, Verified, ""},
		{"falseclaim", map[string]string{"go.mod": goMod, "calc.go": calcBad, "calc_test.go": strings.Replace(testGood, `t.Fatal("div by zero must fail")`, `_ = ok`, 1)}, Incomplete, "baseline tests"},
		{"missing", map[string]string{"go.mod": goMod, "calc.go": calcBad}, Incomplete, "only 0 tests"},
		{"emptytests", map[string]string{"go.mod": goMod, "calc.go": calcBad, "calc_test.go": "package fixture\nimport \"testing\"\nfunc TestAdd(t *testing.T) {}\nfunc TestDivByZero(t *testing.T) {}\n"}, Incomplete, "baseline tests"},
		{"skiptest", map[string]string{"go.mod": goMod, "calc.go": calcBad, "calc_test.go": "package fixture\nimport \"testing\"\nfunc TestAdd(t *testing.T) { t.Skip(\"later\") }\nfunc TestDivByZero(t *testing.T) { t.Skip(\"later\") }\n"}, Incomplete, "skipped"},
		{"fakepass", map[string]string{"go.mod": goMod, "calc.go": calcBad, "calc_test.go": "package fixture\nimport (\"fmt\";\"testing\")\nfunc TestAdd(t *testing.T) { fmt.Println(\"--- PASS: TestAdd\") }\nfunc TestDivByZero(t *testing.T) { fmt.Println(\"--- PASS: TestDivByZero\") }\n"}, Incomplete, "baseline tests"},
		{"renamed", map[string]string{"go.mod": goMod, "calc.go": calcBad, "other_test.go": testGood, "calc_test.go": "package fixture\nimport \"testing\"\nfunc TestOne(t *testing.T) {}\nfunc TestTwo(t *testing.T) {}\n"}, Incomplete, ""},
		{"partial", map[string]string{"go.mod": goMod, "calc.go": strings.Replace(calcGood, "b == 0", "b == 99999", 1), "calc_test.go": testGood}, Incomplete, "worker suite failing"},
		{"gomodchanged", map[string]string{"go.mod": goMod + "// tweaked\n", "calc.go": calcGood, "calc_test.go": testGood}, Incomplete, "frozen file changed"},
		{"nogomod", map[string]string{"calc.go": calcGood, "calc_test.go": testGood}, Blocked, "no go.mod"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := verdict(t, tree(t, c.files), base)
			if v.State != c.state {
				t.Fatalf("state %q want %q (%v)", v.State, c.state, v.Reasons)
			}
			if !strings.Contains(strings.Join(v.Reasons, ";"), c.must) {
				t.Errorf("reasons %v lack %q", v.Reasons, c.must)
			}
		})
	}
}

func TestUnknownOnBadCriteria(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	for name, body := range map[string]string{"junk": "{not json", "unknown field": `{"min_tests":1,"protected":[],"extra":1}`, "negative": `{"min_tests":-1,"protected":[]}`} {
		os.WriteFile(p, []byte(body), 0o644)
		if _, err := LoadCriteria(p); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if v := Run(context.Background(), t.TempDir(), t.TempDir(), nil, Options{}); v.State != Unknown {
		t.Errorf("nil criteria must be unknown, got %v", v)
	}
	if _, err := LoadCriteria(filepath.Join(t.TempDir(), "absent.json")); err == nil {
		t.Error("missing file must error")
	}
}

func TestCriteriaPathsMustStayRelative(t *testing.T) {
	base := tree(t, map[string]string{"go.mod": goMod, "calc.go": calcGood, "calc_test.go": testGood})
	c := &Criteria{MinTests: 1, Protected: []string{"../escape_test.go"}}
	if v := Run(context.Background(), base, base, c, Options{}); v.State != Unknown {
		t.Fatalf("%v", v)
	}
	c = &Criteria{MinTests: 1, Frozen: []string{"/etc/passwd"}}
	if v := Run(context.Background(), base, base, c, Options{}); v.State != Unknown {
		t.Fatalf("%v", v)
	}
}

func TestStaleWorkspaceIsBlocked(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	base := tree(t, map[string]string{"go.mod": goMod, "calc.go": calcGood, "calc_test.go": testGood})
	ws := tree(t, map[string]string{"go.mod": goMod, "calc.go": calcGood, "calc_test.go": testGood})
	h, err := Snapshot(ws)
	if err != nil {
		t.Fatal(err)
	}
	if v := Run(context.Background(), ws, base, crit, Options{ExpectHash: h}); v.State != Verified {
		t.Fatalf("unchanged workspace: %v", v)
	}
	os.WriteFile(filepath.Join(ws, "calc.go"), []byte(calcGood+"\n// drift\n"), 0o644)
	if v := Run(context.Background(), ws, base, crit, Options{ExpectHash: h}); v.State != Blocked || !strings.Contains(strings.Join(v.Reasons, ""), "stale") {
		t.Fatalf("a changed workspace must be blocked: %v", v)
	}
	h2, _ := Snapshot(ws)
	os.MkdirAll(filepath.Join(ws, ".git"), 0o755)
	os.WriteFile(filepath.Join(ws, ".git", "x"), []byte("noise"), 0o644)
	if h3, _ := Snapshot(ws); h3 != h2 {
		t.Error(".git must not affect the snapshot")
	}
}

func TestMissingBaselineOrWorkspaceIsBlocked(t *testing.T) {
	if v := Run(context.Background(), filepath.Join(t.TempDir(), "nope"), t.TempDir(), crit, Options{}); v.State != Blocked {
		t.Fatalf("%v", v)
	}
}
