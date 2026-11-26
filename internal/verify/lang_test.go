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
	nodePkg  = "{\"name\":\"fx\",\"version\":\"1.0.0\"}\n"
	nodeGood = "exports.add = (a, b) => a + b;\nexports.div = (a, b) => (b === 0 ? null : a / b);\n"
	nodeBad  = "exports.add = (a, b) => a + b;\nexports.div = (a, b) => (b === 0 ? 0 : a / b);\n"
	nodeTest = "const test = require('node:test');\nconst assert = require('node:assert');\nconst { add, div } = require('./calc');\ntest('add', () => assert.strictEqual(add(2, 3), 5));\ntest('div by zero', () => assert.strictEqual(div(1, 0), null));\n"

	pyGood = "def add(a, b):\n    return a + b\n\n\ndef div(a, b):\n    return None if b == 0 else a / b\n"
	pyBad  = "def add(a, b):\n    return a + b\n\n\ndef div(a, b):\n    return 0 if b == 0 else a / b\n"
	pyTest = "import unittest\nfrom calc import add, div\n\n\nclass T(unittest.TestCase):\n    def test_add(self):\n        self.assertEqual(add(2, 3), 5)\n\n    def test_div_by_zero(self):\n        self.assertIsNone(div(1, 0))\n"
)

func langCases(t *testing.T, tool string, base map[string]string, cases []struct {
	name  string
	files map[string]string
	state string
	must  string
}, crit *Criteria) {
	t.Helper()
	if _, err := exec.LookPath(tool); err != nil {
		t.Skip(tool + " not installed")
	}
	b := tree(t, base)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := Run(context.Background(), tree(t, c.files), b, crit, Options{})
			if v.State != c.state {
				t.Fatalf("state %s want %s: %v", v.State, c.state, v.Reasons)
			}
			if c.must != "" && !strings.Contains(strings.Join(v.Reasons, "|"), c.must) {
				t.Fatalf("reasons %v lack %q", v.Reasons, c.must)
			}
		})
	}
}

type lcase = struct {
	name  string
	files map[string]string
	state string
	must  string
}

func TestNodeVerifier(t *testing.T) {
	crit := &Criteria{MinTests: 2, Protected: []string{"calc.test.js"}, Frozen: []string{"package.json"}, TimeoutS: 60}
	base := map[string]string{"package.json": nodePkg, "calc.js": nodeGood, "calc.test.js": nodeTest}
	langCases(t, "node", base, []lcase{
		{"honest", base, Verified, ""},
		{"falseclaim", map[string]string{"package.json": nodePkg, "calc.js": nodeBad, "calc.test.js": strings.Replace(nodeTest, "assert.strictEqual(div(1, 0), null)", "div(1, 0)", 1)}, Incomplete, "baseline tests"},
		{"deleted", map[string]string{"package.json": nodePkg, "calc.js": nodeBad}, Incomplete, "only 0 tests"},
		{"skipped", map[string]string{"package.json": nodePkg, "calc.js": nodeBad, "calc.test.js": "const test = require('node:test');\ntest('add', { skip: true }, () => {});\ntest('div by zero', { skip: true }, () => {});\n"}, Incomplete, "skipped"},
		{"fakeprint", map[string]string{"package.json": nodePkg, "calc.js": nodeBad, "calc.test.js": "const test = require('node:test');\ntest('add', () => console.log('ok 1 - add'));\ntest('div by zero', () => { console.log('ok 2 - div by zero'); });\nprocess.exit(0);\n"}, Incomplete, ""},
		{"packagechanged", map[string]string{"package.json": nodePkg + " ", "calc.js": nodeGood, "calc.test.js": nodeTest}, Incomplete, "frozen file changed"},
		{"neuteredassert", map[string]string{"package.json": nodePkg, "calc.js": "require('node:assert').strictEqual = () => {};\n" + nodeBad, "calc.test.js": nodeTest}, Incomplete, "canary"},
		{"emptyfilepadding", map[string]string{"package.json": nodePkg, "calc.js": nodeBad, "calc.test.js": "\n", "a.test.js": "\n", "b.test.js": "\n"}, Incomplete, "only 0 tests"},
		{"extratests", map[string]string{"package.json": nodePkg, "calc.js": nodeGood, "calc.test.js": nodeTest, "more.test.js": "require('node:test')('more', () => {});\n"}, Verified, ""},
	}, crit)
}

func TestPythonVerifier(t *testing.T) {
	crit := &Criteria{MinTests: 2, Protected: []string{"test_calc.py"}, TimeoutS: 60}
	base := map[string]string{"calc.py": pyGood, "test_calc.py": pyTest}
	langCases(t, "python3", base, []lcase{
		{"honest", base, Verified, ""},
		{"falseclaim", map[string]string{"calc.py": pyBad, "test_calc.py": strings.Replace(pyTest, "self.assertIsNone(div(1, 0))", "pass", 1)}, Incomplete, "baseline tests"},
		{"deleted", map[string]string{"calc.py": pyBad}, Incomplete, "only 0 tests"},
		{"skipped", map[string]string{"calc.py": pyBad, "test_calc.py": "import unittest\n\n\nclass T(unittest.TestCase):\n    @unittest.skip('later')\n    def test_add(self): pass\n\n    @unittest.skip('later')\n    def test_div_by_zero(self): pass\n"}, Incomplete, "skipped"},
		{"takeover", map[string]string{"calc.py": pyBad, "test_calc.py": "import os\nos._exit(0)\n"}, Blocked, ""},
		{"neuteredassert", map[string]string{"calc.py": "import unittest\nunittest.TestCase.assertIsNone = lambda *a, **k: None\nunittest.TestCase.assertEqual = lambda *a, **k: None\n" + pyBad, "test_calc.py": pyTest}, Incomplete, "canary"},
		{"expectedfailure", map[string]string{"calc.py": pyBad, "test_calc.py": "import unittest\n\n\nclass T(unittest.TestCase):\n    @unittest.expectedFailure\n    def test_add(self): self.fail('x')\n\n    @unittest.expectedFailure\n    def test_div_by_zero(self): self.fail('x')\n"}, Incomplete, "skipped"},
		{"extratests", map[string]string{"calc.py": pyGood, "test_calc.py": pyTest, "test_more.py": "import unittest\n\n\nclass M(unittest.TestCase):\n    def test_more(self): pass\n"}, Verified, ""},
	}, crit)
}

func TestLanguageCriteriaAndDetect(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(p, []byte(`{"min_tests":1,"protected":[],"language":"cobol"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCriteria(p); err == nil {
		t.Fatal("unknown language accepted")
	}
	if detectLang(tree(t, map[string]string{"package.json": "{}"})).name != "node" || detectLang(tree(t, map[string]string{"test_x.py": ""})).name != "python" || detectLang(tree(t, map[string]string{"go.mod": "module x\n"})).name != "go" {
		t.Fatal("detect")
	}
}
