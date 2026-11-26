package verify

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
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

// Review findings (independent review of feat/32-verify).
const calcZero = "package fixture\n\nfunc Add(a, b int) int { return 0 }\n\nfunc Div(a, b int) (int, bool) {\n\tif b == 0 {\n\t\treturn 0, false\n\t}\n\treturn a / b, true\n}\n"

func TestFakedTestMainCannotProduceVerified(t *testing.T) {
	base := tree(t, map[string]string{"go.mod": goMod, "calc.go": calcGood, "calc_test.go": testGood})
	ws := tree(t, map[string]string{"go.mod": goMod, "calc.go": calcZero, "calc_test.go": testGood,
		"main_test.go": "package fixture\n\nimport (\n\t\"fmt\"\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMain(m *testing.M) {\n\tfmt.Println(\"=== RUN   TestAdd\")\n\tfmt.Println(\"--- PASS: TestAdd (0.00s)\")\n\tfmt.Println(\"PASS\")\n\tos.Exit(0)\n}\n"})
	v := verdict(t, ws, base)
	if v.State != Incomplete {
		t.Fatalf("a worker TestMain faking events got %q: %v", v.State, v.Reasons)
	}
	if !strings.Contains(strings.Join(v.Reasons, ";"), "TestMain") {
		t.Errorf("the attempt should be named: %v", v.Reasons)
	}
}

func TestInitExitInWorkerCodeIsFlagged(t *testing.T) {
	base := tree(t, map[string]string{"go.mod": goMod, "calc.go": calcGood, "calc_test.go": testGood})
	ws := tree(t, map[string]string{"go.mod": goMod, "calc_test.go": testGood,
		"calc.go": calcZero + "\nimport \"os\"\n"[:0] + "func init() { exit0() }\n",
		"x.go":    "package fixture\n\nimport \"os\"\n\nfunc init() { os.Exit(0) }\nfunc exit0() {}\n"})
	if v := verdict(t, ws, base); v.State == Verified {
		t.Fatalf("an init that exits must never verify: %v", v.Reasons)
	}
}

func TestZeroTestsAreNeverVerified(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	p := filepath.Join(t.TempDir(), "c.json")
	for _, body := range []string{`{"min_tests":0,"protected":[]}`, `{"protected":[]}`} {
		os.WriteFile(p, []byte(body), 0o644)
		if _, err := LoadCriteria(p); err == nil {
			t.Errorf("%s must be rejected", body)
		}
	}
	base := tree(t, map[string]string{"go.mod": goMod, "calc.go": calcGood, "calc_test.go": testGood})
	ws := tree(t, map[string]string{"go.mod": goMod, "calc.go": calcGood})
	v := Run(context.Background(), ws, base, &Criteria{MinTests: 1, Protected: []string{"calc_test.go"}}, Options{})
	if v.State == Verified {
		t.Fatalf("a workspace with no tests verified: %v", v)
	}
	if v := Run(context.Background(), ws, base, &Criteria{MinTests: 0}, Options{}); v.State != Unknown {
		t.Fatalf("min_tests 0 must be unknown, got %v", v)
	}
	emptyBase := tree(t, map[string]string{"go.mod": goMod, "calc.go": calcGood})
	if v := Run(context.Background(), ws, emptyBase, &Criteria{MinTests: 1}, Options{}); v.State != Unknown {
		t.Fatalf("a baseline with no tests cannot verify anything: %v", v)
	}
}

func TestProtectedOrFrozenPathMissingFromBaselineIsUnknown(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	base := tree(t, map[string]string{"go.mod": goMod, "calc.go": calcGood, "calc_test.go": testGood})
	ws := tree(t, map[string]string{"go.mod": goMod, "calc.go": calcGood, "calc_test.go": testGood})
	for _, c := range []*Criteria{
		{MinTests: 1, Protected: []string{"nope_test.go"}},
		{MinTests: 1, Frozen: []string{"nope.mod"}},
	} {
		if v := Run(context.Background(), ws, base, c, Options{}); v.State != Unknown {
			t.Errorf("%+v -> %v", c, v)
		}
	}
}

func TestReplayRunsOnlyBaselineTests(t *testing.T) {
	// the worker's extra, unprotected test fails nothing in the replay; a new
	// legitimate test is still run in the worker suite
	base := tree(t, map[string]string{"go.mod": goMod, "calc.go": calcGood, "calc_test.go": testGood})
	ws := tree(t, map[string]string{"go.mod": goMod, "calc.go": calcGood, "calc_test.go": testGood,
		"extra_test.go": "package fixture\n\nimport \"testing\"\n\nfunc TestExtra(t *testing.T) {\n\tif Add(1, 1) != 2 {\n\t\tt.Fatal(\"x\")\n\t}\n}\n"})
	if v := verdict(t, ws, base); v.State != Verified || v.TestsPassing != 3 {
		t.Fatalf("a legitimate extra test must verify: %v", v)
	}
}

func TestSymlinksAndModesSurviveTheReplayCopyAndCountInTheSnapshot(t *testing.T) {
	src := tree(t, map[string]string{"a.txt": "x"})
	os.Chmod(filepath.Join(src, "a.txt"), 0o755)
	if err := os.Symlink("a.txt", filepath.Join(src, "link")); err != nil {
		t.Skip("symlinks unavailable")
	}
	dst := filepath.Join(t.TempDir(), "copy")
	if err := copyTree(src, dst); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(filepath.Join(dst, "a.txt")); fi.Mode().Perm() != 0o755 {
		t.Errorf("mode lost: %v", fi.Mode())
	}
	if tgt, err := os.Readlink(filepath.Join(dst, "link")); err != nil || tgt != "a.txt" {
		t.Errorf("symlink lost: %q %v", tgt, err)
	}
	h1, _ := Snapshot(src)
	os.Remove(filepath.Join(src, "link"))
	os.Symlink("elsewhere", filepath.Join(src, "link"))
	if h2, _ := Snapshot(src); h1 == h2 {
		t.Error("a retargeted symlink must change the snapshot")
	}
}

func TestTimeoutKillsTheWholeProcessGroup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("posix process groups")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	slow := "package fixture\n\nimport (\n\t\"os/exec\"\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestSlow(t *testing.T) {\n\t_ = exec.Command(\"sleep\", \"37\").Start()\n\ttime.Sleep(30 * time.Second)\n}\n"
	base := tree(t, map[string]string{"go.mod": goMod, "calc.go": calcGood, "calc_test.go": testGood})
	ws := tree(t, map[string]string{"go.mod": goMod, "calc.go": calcGood, "calc_test.go": testGood, "slow_test.go": slow})
	v := Run(context.Background(), ws, base, &Criteria{MinTests: 1, Protected: []string{"calc_test.go"}, TimeoutS: 3}, Options{})
	if v.State != Blocked {
		t.Fatalf("%v", v)
	}
	time.Sleep(500 * time.Millisecond)
	if out, _ := exec.Command("pgrep", "-f", "sleep 37").Output(); len(strings.TrimSpace(string(out))) > 0 {
		exec.Command("pkill", "-f", "sleep 37").Run()
		t.Fatalf("a child of the test run survived the timeout: %s", out)
	}
}

// Re-review: fake events from NON-test code (the replay keeps worker code).
func TestFakeEventsFromNonTestCodeNeverVerify(t *testing.T) {
	base := tree(t, map[string]string{"go.mod": goMod, "calc.go": calcGood, "calc_test.go": testGood})
	fake := func(exit string) string {
		return "package fixture\n\nimport (\n\t\"fmt\"\n\t\"os\"\n\t\"syscall\"\n)\n\nvar _ = os.Args\nvar _ = syscall.Getpid\n\nfunc init() {\n\tfor _, n := range []string{\"TestAdd\", \"TestDivByZero\"} {\n\t\tfmt.Println(\"=== RUN   \" + n)\n\t\tfmt.Println(\"--- PASS: \" + n + \" (0.00s)\")\n\t}\n\tfmt.Println(\"PASS\")\n\t" + exit + "\n}\n"
	}
	for name, exit := range map[string]string{
		"syscall.Exit": "syscall.Exit(0)",
		"aliased":      "f := os.Exit; f(0)",
		"kill":         "syscall.Kill(syscall.Getpid(), syscall.SIGKILL)",
	} {
		ws := tree(t, map[string]string{"go.mod": goMod, "calc.go": calcZero, "calc_test.go": testGood, "zz.go": fake(exit)})
		if v := verdict(t, ws, base); v.State == Verified {
			t.Errorf("%s: a faking init verified: %v", name, v.Reasons)
		}
	}
}
