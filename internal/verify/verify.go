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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
	if c.MinTests < 0 {
		return nil, errors.New("min_tests must not be negative")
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
	if c == nil {
		return Verdict{State: Unknown, Reasons: []string{"criteria missing"}}
	}
	for _, d := range []string{workspace, baseline} {
		if st, err := os.Stat(d); err != nil || !st.IsDir() {
			return Verdict{State: Blocked, Reasons: []string{"workspace or baseline missing"}}
		}
	}
	if _, err := exec.LookPath("go"); err != nil {
		return Verdict{State: Blocked, Reasons: []string{"go is not installed"}}
	}
	if _, err := os.Stat(filepath.Join(workspace, "go.mod")); err != nil {
		return Verdict{State: Blocked, Reasons: []string{"no go.mod in the workspace"}}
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

	var reasons []string
	// 1. frozen files byte-identical to the baseline
	for _, f := range c.Frozen {
		if sum(filepath.Join(workspace, f)) != sum(filepath.Join(baseline, f)) {
			reasons = append(reasons, "frozen file changed: "+f)
		}
	}
	// 2. the worker's own suite, run fresh
	res, err := runTests(ctx, workspace, timeout)
	if err != nil {
		return Verdict{State: Blocked, Reasons: []string{err.Error()}}
	}
	if res.exit != 0 || len(res.failed) > 0 {
		reasons = append(reasons, fmt.Sprintf("worker suite failing (exit %d, %d failed)", res.exit, len(res.failed)))
	}
	if len(res.skipped) > 0 {
		reasons = append(reasons, fmt.Sprintf("%d skipped tests (skips are not passes)", len(res.skipped)))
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
	for _, f := range c.Protected {
		src := filepath.Join(baseline, f)
		if b, err := os.ReadFile(src); err == nil {
			_ = os.MkdirAll(filepath.Dir(filepath.Join(cp, f)), 0o755)
			_ = os.WriteFile(filepath.Join(cp, f), b, 0o644)
		}
	}
	rep, err := runTests(ctx, cp, timeout)
	if err != nil {
		return Verdict{State: Blocked, Reasons: []string{err.Error()}}
	}
	if rep.exit != 0 || len(rep.failed) > 0 {
		reasons = append(reasons, fmt.Sprintf("baseline tests fail on the new code (%d failed)", len(rep.failed)))
	}
	if len(rep.skipped) > 0 {
		reasons = append(reasons, "baseline replay has skipped tests")
	}
	want, err := runTests(ctx, baseline, timeout)
	if err != nil {
		return Verdict{State: Blocked, Reasons: []string{err.Error()}}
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
}

// runTests runs `go test -json` and reads the structured events: a test that
// merely prints "--- PASS" cannot fake an event.
func runTests(ctx context.Context, dir string, timeout time.Duration) (*testRun, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "test", "-json", "-count=1", "./...")
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, errors.New("go test timed out")
	}
	r := &testRun{passed: map[string]bool{}, failed: map[string]bool{}, skipped: map[string]bool{}}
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
		case "skip":
			r.skipped[k] = true
		}
	}
	return r, nil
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
		if d.Type().IsRegular() {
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
			return os.WriteFile(out, b, 0o644)
		}
		return nil // symlinks and specials are not copied
	})
}
