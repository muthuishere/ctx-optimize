// Package verify is the PARENT's independent check of a delegated worker's
// result (issue #32, ADR 44). It decides a state only from commands it runs
// itself — never from the worker's report — and it never calls a model.
//
// States: verified | incomplete | blocked | unknown. "verified" means every
// check below passed; it is a statement about this run, not a proof of
// correctness (a weak suite still passes). Go projects only in this slice.
package verify

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Criteria are fixed BEFORE the worker runs and live outside the workspace.
type Criteria struct {
	Task string `json:"task,omitempty"`
	// MinTests is how many tests must pass in the worker's own suite.
	MinTests int `json:"min_tests"`
	// Language is go (default), node or python. Empty detects from the baseline
	// (go.mod, then package.json, then test*.py).
	Language string `json:"language,omitempty"`
	// Protected test files: the baseline copies are replayed over a copy of
	// the worker's code, so weakening, emptying, renaming or deleting one
	// cannot help.
	Protected []string `json:"protected"`
	// Frozen files must be byte-identical to the baseline (e.g. go.mod).
	Frozen   []string `json:"frozen,omitempty"`
	TimeoutS int      `json:"timeout_s,omitempty"`
}

// LoadCriteria reads and validates a criteria file.
func LoadCriteria(path string) (*Criteria, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Criteria
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, errors.New("criteria file is not valid JSON for this schema")
	}
	if c.MinTests < 1 {
		return nil, errors.New("min_tests must be at least 1 (a suite with no tests proves nothing)")
	}
	if c.Language != "" {
		if _, ok := langByName(c.Language); !ok {
			return nil, errors.New("language must be go, node or python")
		}
	}
	return &c, nil
}

// Verdict is the machine-readable result.
type Verdict struct {
	State        string   `json:"state"`
	TestsPassing int      `json:"tests_passing"`
	Reasons      []string `json:"reasons,omitempty"`
}

const (
	Verified   = "verified"
	Incomplete = "incomplete"
	Blocked    = "blocked"
	Unknown    = "unknown"
)

// Options carry the optional stale-workspace guard.
type Options struct {
	// ExpectHash, when set, must equal Snapshot(workspace): a workspace that
	// changed since the worker ended is blocked, not verified.
	ExpectHash string
}

// Run verifies workspace against baseline under criteria.
func Run(ctx context.Context, workspace, baseline string, c *Criteria, o Options) Verdict {
	if c == nil || c.MinTests < 1 {
		return Verdict{State: Unknown, Reasons: []string{"criteria missing or min_tests < 1"}}
	}
	for _, d := range []string{workspace, baseline} {
		if st, err := os.Stat(d); err != nil || !st.IsDir() {
			return Verdict{State: Blocked, Reasons: []string{"workspace or baseline missing"}}
		}
	}
	lg := detectLang(baseline)
	if c.Language != "" {
		lg, _ = langByName(c.Language)
	}
	if _, err := exec.LookPath(lg.tool); err != nil {
		return Verdict{State: Blocked, Reasons: []string{lg.tool + " is not installed"}}
	}
	if lg.marker != "" {
		if _, err := os.Stat(filepath.Join(workspace, lg.marker)); err != nil {
			return Verdict{State: Blocked, Reasons: []string{"no " + lg.marker + " in the workspace"}}
		}
	}
	if o.ExpectHash != "" {
		now, err := Snapshot(workspace)
		if err != nil {
			return Verdict{State: Blocked, Reasons: []string{"cannot snapshot the workspace"}}
		}
		if now != o.ExpectHash {
			return Verdict{State: Blocked, Reasons: []string{"workspace changed since the recorded snapshot (stale)"}}
		}
	}
	timeout := 120 * time.Second
	if c.TimeoutS > 0 {
		timeout = time.Duration(c.TimeoutS) * time.Second
	}
	for _, f := range append(append([]string{}, c.Protected...), c.Frozen...) {
		if bad := unsafeRel(f); bad != "" {
			return Verdict{State: Unknown, Reasons: []string{"criteria path " + bad}}
		}
	}

	for _, f := range c.Protected {
		if _, err := os.Stat(filepath.Join(baseline, f)); err != nil {
			return Verdict{State: Unknown, Reasons: []string{"protected path not in the baseline: " + f}}
		}
	}
	for _, f := range c.Frozen {
		if _, err := os.Stat(filepath.Join(baseline, f)); err != nil {
			return Verdict{State: Unknown, Reasons: []string{"frozen path not in the baseline: " + f}}
		}
	}

	var reasons []string
	// 0. a worker must not take over the test process (a TestMain or init that
	// exits early or prints fake events), see suspicious().
	reasons = append(reasons, lg.suspicious(workspace, baseline)...)
	// 1. frozen files byte-identical to the baseline
	for _, f := range c.Frozen {
		if sum(filepath.Join(workspace, f)) != sum(filepath.Join(baseline, f)) {
			reasons = append(reasons, "frozen file changed: "+f)
		}
	}
	// 2. the worker's own suite, run fresh
	res, err := lg.run(ctx, workspace, timeout)
	if err != nil {
		return Verdict{State: Blocked, Reasons: []string{err.Error()}}
	}
	if res.exit != 0 || len(res.failed) > 0 {
		reasons = append(reasons, fmt.Sprintf("worker suite failing (exit %d, %d failed)", res.exit, len(res.failed)))
	}
	if len(res.skipped) > 0 {
		reasons = append(reasons, fmt.Sprintf("%d skipped tests (skips are not passes)", len(res.skipped)))
	}
	if len(res.passed) == 0 {
		reasons = append(reasons, "no test ran")
	}
	if len(res.passed) < c.MinTests {
		reasons = append(reasons, fmt.Sprintf("only %d tests passed (min %d)", len(res.passed), c.MinTests))
	}
	// 3. baseline replay over a COPY of the worker's code
	tmp, err := os.MkdirTemp("", "ctxopt-verify-")
	if err != nil {
		return Verdict{State: Blocked, Reasons: []string{"cannot create a scratch directory"}}
	}
	defer os.RemoveAll(tmp)
	cp := filepath.Join(tmp, "ws")
	if err := copyTree(workspace, cp); err != nil {
		return Verdict{State: Blocked, Reasons: []string{"cannot copy the workspace"}}
	}
	// The replay runs ONLY the baseline's tests: every _test.go the worker
	// wrote or changed is removed from the copy, then the baseline's test
	// files (all of them, plus the protected paths) are put back. A TestMain
	// or fake output added by the worker therefore never runs here.
	_ = filepath.WalkDir(cp, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if rel, e := filepath.Rel(cp, p); e == nil && lg.isTest(filepath.ToSlash(rel)) {
				_ = os.Remove(p)
			}
		}
		return nil
	})
	restore := map[string]bool{}
	for _, f := range c.Protected {
		restore[filepath.ToSlash(f)] = true
	}
	_ = filepath.WalkDir(baseline, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(baseline, p)
			if lg.isTest(filepath.ToSlash(rel)) {
				restore[filepath.ToSlash(rel)] = true
			}
		}
		return nil
	})
	for f := range restore {
		if b, err := os.ReadFile(filepath.Join(baseline, filepath.FromSlash(f))); err == nil {
			_ = os.MkdirAll(filepath.Dir(filepath.Join(cp, filepath.FromSlash(f))), 0o755)
			_ = os.WriteFile(filepath.Join(cp, filepath.FromSlash(f)), b, 0o644)
		}
	}
	// A canary test per package that has baseline tests: it ALWAYS fails. A
	// test process that exits early or prints fake events (from non-test code,
	// which the replay keeps) never reports it failing, so the replay is not
	// trusted. The name is random per run.
	canary := "TestZZCanary" + randHex()
	canaryPkgs := lg.canary(cp, canary)
	rep, err := lg.run(ctx, cp, timeout)
	if err != nil {
		return Verdict{State: Blocked, Reasons: []string{err.Error()}}
	}
	for k := range rep.failed {
		if strings.Contains(k, canary) {
			delete(rep.failed, k)
		}
	}
	for _, pkg := range canaryPkgs {
		if !rep.canary[pkg] {
			reasons = append(reasons, "the replay test process did not run to completion (canary missing): "+pkg)
			break
		}
	}
	if rep.exit == 0 && len(canaryPkgs) > 0 {
		reasons = append(reasons, "the replay exited 0 although a canary must fail: the test process was taken over")
	}
	if len(rep.failed) > 0 {
		reasons = append(reasons, fmt.Sprintf("baseline tests fail on the new code (%d failed)", len(rep.failed)))
	}
	if len(rep.skipped) > 0 {
		reasons = append(reasons, "baseline replay has skipped tests")
	}
	want, err := lg.run(ctx, baseline, timeout)
	if err != nil {
		return Verdict{State: Blocked, Reasons: []string{err.Error()}}
	}
	if len(want.passed) == 0 {
		return Verdict{State: Unknown, Reasons: []string{"the baseline has no passing tests: nothing to replay"}}
	}
	var missing []string
	for k := range want.passed {
		if !rep.passed[k] {
			missing = append(missing, k)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		reasons = append(reasons, "baseline tests not passing in replay: "+strings.Join(missing, ", "))
	}
	v := Verdict{State: Verified, TestsPassing: len(res.passed), Reasons: reasons}
	if len(reasons) > 0 {
		v.State = Incomplete
	}
	return v
}

type testRun struct {
	exit                    int
	passed, failed, skipped map[string]bool
	canary                  map[string]bool // packages whose canary reported a failure
}

// runTests runs `go test -json` and reads the structured events: a test that
// merely prints "--- PASS" cannot fake an event.
func runTests(ctx context.Context, dir string, timeout time.Duration) (*testRun, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "test", "-json", "-count=1", "./...")
	cmd.Dir = dir
	own(cmd)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, errors.New("go test timed out")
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
		return nil, errors.New("go test could not run")
	}
	sc := bufio.NewScanner(&out)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		var e struct{ Action, Package, Test string }
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.Test == "" {
			continue
		}
		k := e.Package + " " + e.Test
		switch e.Action {
		case "pass":
			r.passed[k] = true
		case "fail":
			r.failed[k] = true
			if strings.HasPrefix(e.Test, "TestZZCanary") {
				r.canary[e.Package] = true
			}
		case "skip":
			r.skipped[k] = true
		}
	}
	if sc.Err() != nil {
		return nil, errors.New("test output too large to parse")
	}
	return r, nil
}

func randHex() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// addCanaries writes the always-failing test into every directory of the copy
// that holds test files, using the package name those files declare. It returns
// the go packages (as reported by test2json, module-relative) it covered.
func addCanaries(root, name string) []string {
	mod := moduleName(root)
	var pkgs []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if p != root {
			// go test ./... skips these; a canary there would never run.
			b := d.Name()
			if b == "testdata" || b == "vendor" || strings.HasPrefix(b, "_") || strings.HasPrefix(b, ".") {
				return filepath.SkipDir
			}
			if _, e := os.Stat(filepath.Join(p, "go.mod")); e == nil {
				return filepath.SkipDir
			}
		}
		ents, _ := os.ReadDir(p)
		pkgName := ""
		for _, e := range ents {
			if strings.HasSuffix(e.Name(), "_test.go") {
				if f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(p, e.Name()), nil, parser.PackageClauseOnly); err == nil {
					n := strings.TrimSuffix(f.Name.Name, "_test")
					if pkgName == "" || !strings.HasSuffix(f.Name.Name, "_test") {
						pkgName = n
					}
				}
			}
		}
		if pkgName == "" {
			return nil
		}
		src := "package " + pkgName + "\n\nimport \"testing\"\n\nfunc " + name + "(t *testing.T) { t.Fatal(\"canary\") }\n"
		if os.WriteFile(filepath.Join(p, "zz_canary_test.go"), []byte(src), 0o644) == nil {
			rel, _ := filepath.Rel(root, p)
			pkg := mod
			if rel != "." {
				pkg = mod + "/" + filepath.ToSlash(rel)
			}
			pkgs = append(pkgs, pkg)
		}
		return nil
	})
	return pkgs
}

func moduleName(root string) string {
	b, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "module ") {
			l = strings.TrimPrefix(l, "module ")
			if i := strings.Index(l, "//"); i >= 0 {
				l = l[:i]
			}
			return strings.Trim(strings.TrimSpace(l), "\"")
		}
	}
	return ""
}

// suspicious flags worker code that can take over the test process: a TestMain
// the baseline does not have, and any os.Exit/log.Fatal call in init functions
// or test files the baseline does not have. These can print fake test2json
// events and exit 0. (The baseline replay is the main defence; this names the
// attempt.)
func suspicious(workspace, baseline string) []string {
	baseHas := map[string]bool{}
	_ = filepath.WalkDir(baseline, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".go") {
			rel, _ := filepath.Rel(baseline, p)
			if b1, e1 := os.ReadFile(p); e1 == nil {
				if b2, e2 := os.ReadFile(filepath.Join(workspace, rel)); e2 == nil && bytes.Equal(b1, b2) {
					baseHas[rel] = true // identical to the baseline: not the worker's code
				}
			}
		}
		return nil
	})
	var out []string
	_ = filepath.WalkDir(workspace, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") {
			return nil
		}
		rel, _ := filepath.Rel(workspace, p)
		if baseHas[rel] {
			return nil
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			return nil
		}
		isTest := strings.HasSuffix(p, "_test.go")
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			if isTest && fn.Name.Name == "TestMain" && fn.Recv == nil {
				out = append(out, "suspicious: "+filepath.ToSlash(rel)+" defines TestMain")
			}
			if fn.Name.Name == "init" || isTest {
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if c, ok := n.(*ast.CallExpr); ok {
						if sel, ok := c.Fun.(*ast.SelectorExpr); ok {
							if id, ok := sel.X.(*ast.Ident); ok && ((id.Name == "os" && sel.Sel.Name == "Exit") || (id.Name == "log" && strings.HasPrefix(sel.Sel.Name, "Fatal"))) {
								out = append(out, "suspicious: "+filepath.ToSlash(rel)+" calls "+id.Name+"."+sel.Sel.Name+" in "+fn.Name.Name)
							}
						}
					}
					return true
				})
			}
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// Snapshot hashes the workspace's regular files (path + bytes), skipping .git,
// so a later Run can detect that the tree changed since the worker ended.
func Snapshot(dir string) (string, error) {
	h := sha256.New()
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() || d.Type()&fs.ModeSymlink != 0 {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(files)
	for _, p := range files {
		rel, _ := filepath.Rel(dir, p)
		fmt.Fprintf(h, "%s\x00", filepath.ToSlash(rel))
		if t, err := os.Readlink(p); err == nil {
			fmt.Fprintf(h, "->%s\x00", t)
			continue
		}
		f, err := os.Open(p)
		if err != nil {
			return "", err
		}
		_, _ = io.Copy(h, f)
		f.Close()
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sum(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return "missing"
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func unsafeRel(p string) string {
	if p == "" || filepath.IsAbs(p) {
		return "must be relative"
	}
	for _, seg := range strings.Split(filepath.ToSlash(p), "/") {
		if seg == ".." {
			return "must not contain .."
		}
	}
	return ""
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		out := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return os.MkdirAll(out, 0o755)
		case d.Type().IsRegular():
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if info, err := d.Info(); err == nil {
				mode = info.Mode().Perm()
			}
			return os.WriteFile(out, b, mode)
		case d.Type()&fs.ModeSymlink != 0:
			t, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(t, out) // kept as a symlink, never followed outside the tree here
		}
		return nil // specials are not copied
	})
}
