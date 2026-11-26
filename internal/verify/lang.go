package verify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// lang is one test ecosystem. Go stays the reference; Node and Python (ADR 47)
// follow the same four checks with a parent-owned reporter, so a worker's test
// that merely prints "ok" or "PASS" never counts: only results the parent's
// reporter wrote to a file in a scratch directory do.
type lang struct {
	name   string
	tool   string // executable that must exist
	marker string // file in the workspace root that proves the ecosystem
	// isTest reports whether a workspace-relative slash path is a test file
	// the worker may have written (removed from the replay copy, restored from
	// the baseline).
	isTest func(rel string) bool
	run    func(ctx context.Context, dir string, timeout time.Duration) (*testRun, error)
	canary func(dir, name string) []string
	// suspicious names worker code that can take over the test process.
	suspicious func(workspace, baseline string) []string
}

var goLang = lang{
	name: "go", tool: "go", marker: "go.mod",
	isTest:     func(rel string) bool { return strings.HasSuffix(rel, "_test.go") },
	run:        runTests,
	canary:     addCanaries,
	suspicious: suspicious,
}

var nodeLang = lang{
	name: "node", tool: "node", marker: "package.json",
	isTest: isNodeTest,
	run:    runNode,
	canary: func(dir, name string) []string {
		// A real assertion: a worker that neutered node:assert makes this pass,
		// the canary is then not reported failing, and the replay is rejected.
		// node:test runs each file in its own process, so the canary first loads the
		// root-level non-test modules the way the real tests would, then asserts.
		src := "const fs = require('node:fs');\nconst path = require('node:path');\nfor (const f of fs.readdirSync(__dirname)) {\n  if (/\\.c?js$/.test(f) && !/(\\.test\\.|[-_]test\\.|^test)/.test(f)) { try { require(path.join(__dirname, f)); } catch (e) {} }\n}\nconst assert = require('node:assert');\nrequire('node:test')('" + name + "', () => { assert.strictEqual(1, 2); });\n"
		if os.WriteFile(filepath.Join(dir, "zzcanary-"+name+".test.js"), []byte(src), 0o644) != nil {
			return nil
		}
		return []string{"."}
	},
	suspicious: func(string, string) []string { return nil },
}

var pythonLang = lang{
	name: "python", tool: "python3", marker: "",
	isTest: isPyTest,
	run:    runPython,
	canary: func(dir, name string) []string {
		src := "import unittest\n\n\nclass " + name + "(unittest.TestCase):\n    def test_canary(self):\n        self.assertEqual(1, 2)\n"
		if os.WriteFile(filepath.Join(dir, "test_zz_"+name+".py"), []byte(src), 0o644) != nil {
			return nil
		}
		return []string{"."}
	},
	suspicious: func(string, string) []string { return nil },
}

func langByName(n string) (lang, bool) {
	switch n {
	case "go":
		return goLang, true
	case "node":
		return nodeLang, true
	case "python":
		return pythonLang, true
	}
	return lang{}, false
}

// detectLang picks the ecosystem from the BASELINE tree (never the worker's):
// go.mod, then package.json, then Python test files.
func detectLang(baseline string) lang {
	if _, err := os.Stat(filepath.Join(baseline, "go.mod")); err == nil {
		return goLang
	}
	if _, err := os.Stat(filepath.Join(baseline, "package.json")); err == nil {
		return nodeLang
	}
	found := false
	_ = filepath.WalkDir(baseline, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if rel, e := filepath.Rel(baseline, p); e == nil && isPyTest(filepath.ToSlash(rel)) {
				found = true
			}
		}
		return nil
	})
	if found {
		return pythonLang
	}
	return goLang // keeps the original "no go.mod" reason for an unrecognised tree
}

func skippedDir(rel string) bool {
	for _, s := range strings.Split(rel, "/") {
		switch s {
		case "node_modules", ".venv", "venv", "site-packages", "__pycache__", ".git":
			return true
		}
	}
	return false
}

// isNodeTest mirrors node --test's default patterns for .js/.cjs/.mjs.
func isNodeTest(rel string) bool {
	if skippedDir(rel) {
		return false
	}
	ext := filepath.Ext(rel)
	if ext != ".js" && ext != ".cjs" && ext != ".mjs" {
		return false
	}
	base := strings.TrimSuffix(filepath.Base(rel), ext)
	if strings.HasSuffix(base, ".test") || strings.HasSuffix(base, "-test") || strings.HasSuffix(base, "_test") ||
		strings.HasPrefix(base, "test-") || base == "test" {
		return true
	}
	for _, seg := range strings.Split(filepath.ToSlash(filepath.Dir(rel)), "/") {
		if seg == "test" {
			return true
		}
	}
	return false
}

// isPyTest mirrors unittest discovery's patterns: test*.py and *_test.py.
func isPyTest(rel string) bool {
	if skippedDir(rel) {
		return false
	}
	b := filepath.Base(rel)
	return strings.HasSuffix(b, ".py") && (strings.HasPrefix(b, "test") || strings.HasSuffix(b, "_test.py"))
}

type row struct {
	File   string `json:"file"`
	Name   string `json:"name"`
	Status string `json:"status"` // pass | fail | skip
}

// runReporter runs cmd (already configured with dir/env/own) and reads the
// parent's result file. A run that wrote no file did not finish: blocked, never
// verified.
func runReporter(ctx context.Context, cmd *exec.Cmd, out, what string) (*testRun, error) {
	own(cmd)
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, errors.New(what + " timed out")
	}
	if ctx.Err() != nil {
		return nil, errors.New("verification was cancelled")
	}
	r := &testRun{passed: map[string]bool{}, failed: map[string]bool{}, skipped: map[string]bool{}, canary: map[string]bool{}}
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		r.exit = ee.ExitCode()
	default:
		return nil, fmt.Errorf("%s could not run", what)
	}
	b, rerr := os.ReadFile(out)
	if rerr != nil {
		return nil, errors.New(what + " ended without writing its result (process taken over or crashed)")
	}
	var res struct {
		Done  bool  `json:"done"`
		Tests []row `json:"tests"`
	}
	if json.Unmarshal(b, &res) != nil || !res.Done {
		return nil, errors.New(what + " wrote an unreadable result")
	}
	for _, t := range res.Tests {
		k := t.File + " " + t.Name
		switch t.Status {
		case "pass":
			r.passed[k] = true
		case "fail":
			r.failed[k] = true
			if strings.Contains(t.Name, "ZZCanary") {
				r.canary["."] = true
			}
		case "skip":
			r.skipped[k] = true
		}
	}
	return r, nil
}

const nodeReporter = `import fs from 'node:fs';
import path from 'node:path';
export default async function* (source) {
  const rows = [];
  for await (const e of source) {
    if (e.type !== 'test:pass' && e.type !== 'test:fail') continue;
    const d = e.data;
    if (d.details && d.details.type === 'suite') continue;
    if (d.file && d.name && path.basename(d.file) === d.name) continue; // file-level wrapper, not a test
    const file = d.file ? path.relative(process.cwd(), d.file).split(path.sep).join('/') : '';
    rows.push({ file, name: d.name + '@' + (d.line || 0), status: e.type === 'test:fail' ? 'fail' : (d.skip !== undefined || d.todo !== undefined) ? 'skip' : 'pass' });
  }
  fs.writeFileSync(__OUT__, JSON.stringify({ done: true, tests: rows }));
}
`

func runNode(ctx context.Context, dir string, timeout time.Duration) (*testRun, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	scratch, err := os.MkdirTemp("", "ctxopt-node-")
	if err != nil {
		return nil, errors.New("cannot create a scratch directory")
	}
	defer os.RemoveAll(scratch)
	rep := filepath.Join(scratch, "reporter.mjs")
	out := filepath.Join(scratch, "result.json")
	outLit, _ := json.Marshal(out)
	if os.WriteFile(rep, []byte(strings.Replace(nodeReporter, "__OUT__", string(outLit), 1)), 0o600) != nil {
		return nil, errors.New("cannot write the reporter")
	}
	cmd := exec.CommandContext(ctx, "node", "--test", "--test-reporter="+rep, "--test-reporter-destination=stdout")
	cmd.Dir = dir
	return runReporter(ctx, cmd, out, "node --test")
}

const pyRunner = `import json, os, sys, unittest
root, out = sys.argv[1], sys.argv[2]
os.chdir(root); sys.path.insert(0, root)
rows = []
class R(unittest.TestResult):
    def addSuccess(self, t): rows.append({'file': '', 'name': t.id(), 'status': 'pass'})
    def addFailure(self, t, e): rows.append({'file': '', 'name': t.id(), 'status': 'fail'})
    def addError(self, t, e): rows.append({'file': '', 'name': t.id(), 'status': 'fail'})
    def addSkip(self, t, r): rows.append({'file': '', 'name': t.id(), 'status': 'skip'})
    def addExpectedFailure(self, t, e): rows.append({'file': '', 'name': t.id(), 'status': 'skip'})
    def addUnexpectedSuccess(self, t): rows.append({'file': '', 'name': t.id(), 'status': 'fail'})
    def addSubTest(self, t, sub, e):
        if e is not None: rows.append({'file': '', 'name': str(sub), 'status': 'fail'})
def flat(s):
    for x in s:
        if isinstance(x, unittest.TestSuite): yield from flat(x)
        else: yield x
seen, suite = set(), unittest.TestSuite()
for pat in ('test*.py', '*_test.py'):
    for t in flat(unittest.defaultTestLoader.discover(root, pattern=pat, top_level_dir=root)):
        if t.id() not in seen:
            seen.add(t.id()); suite.addTest(t)
r = R()
suite.run(r)
with open(out, 'w') as f: json.dump({'done': True, 'tests': rows}, f)
sys.exit(1 if any(x['status'] == 'fail' for x in rows) else 0)
`

func runPython(ctx context.Context, dir string, timeout time.Duration) (*testRun, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	scratch, err := os.MkdirTemp("", "ctxopt-py-")
	if err != nil {
		return nil, errors.New("cannot create a scratch directory")
	}
	defer os.RemoveAll(scratch)
	script := filepath.Join(scratch, "runner.py")
	out := filepath.Join(scratch, "result.json")
	if os.WriteFile(script, []byte(pyRunner), 0o600) != nil {
		return nil, errors.New("cannot write the runner")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "python3", "-B", script, abs, out)
	cmd.Dir = abs
	return runReporter(ctx, cmd, out, "python unittest")
}
