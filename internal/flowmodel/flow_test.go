// Package flowmodel checks a whole flow, not one function: a small model
// drives the built ctx-optimize binary through its commands on a tiny git repo
// and, after every step, compares what a lookup answers with what the model
// says must be there. Bounded: every step up to the depth from three starts.
//
// The model is written from the documented behaviour: a lookup answers from the
// last build; "up" builds when there is no store or git HEAD moved; "sync"
// builds the tree as it is; a linked worktree has its own store; "store gc"
// removes the store of a worktree that is gone.
package flowmodel

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/modelcheck"
	"github.com/muthuishere/ctx-optimize/internal/testpin"
)

var binary string // "" when the tests are run with -short

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	dir, err := os.MkdirTemp("", "ctxo-flow-bin-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	// built before Pin, so the build uses the real Go caches
	binary = filepath.Join(dir, "ctx-optimize")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", binary, "../../cmd/ctx-optimize").CombinedOutput(); err != nil {
		panic(string(out))
	}
	defer testpin.Pin()()
	os.Setenv("CTX_OPTIMIZE_GLOBAL_ENV", filepath.Join(testpin.Root, "global.env"))
	os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	return m.Run()
}

// what a file can define, as bits
const (
	alpha = 1 << iota // a.go, both branches
	beta              // b.go, main
	gamma             // a.go, added by an edit
	delta             // c.go, other
)

var names = map[string]int{"Alpha": alpha, "Beta": beta, "Gamma": gamma, "Delta": delta}

const (
	notBuilt = -1
	noTree   = 0
	live     = 1
	removed  = 2 // the worktree is deleted, its store is still on disk
)

type flow struct {
	Other        bool // branch "other" is checked out, else "main"
	Gamma, NoB   bool // uncommitted: a.go has Gamma, b.go is deleted
	Store        int  // what the checkout's store answers (bits), or notBuilt
	StoreOther   bool // the branch it was built at
	Worktree     int
	WorktreeSeen int // what the worktree's store answers, while it exists
}

func (f flow) tree() int {
	t := alpha
	if f.Other {
		t |= delta
	} else if !f.NoB {
		t |= beta
	}
	if f.Gamma {
		t |= gamma
	}
	return t
}

func step(f flow, a string) (flow, bool) {
	build := func() { f.Store, f.StoreOther = f.tree(), f.Other }
	switch a {
	case "up":
		if f.Store == notBuilt || f.StoreOther != f.Other {
			build()
		}
	case "sync":
		if f.Store == notBuilt {
			return f, false
		}
		build()
	case "edit a.go":
		f.Gamma = !f.Gamma
	case "delete b.go":
		if f.Other || f.NoB {
			return f, false
		}
		f.NoB = true
	case "switch branch":
		f.Other, f.Gamma, f.NoB = !f.Other, false, false
	case "add a worktree and build it":
		if f.Worktree != noTree {
			return f, false
		}
		f.Worktree, f.WorktreeSeen = live, alpha|beta // a clean checkout of main
	case "remove the worktree":
		if f.Worktree != live {
			return f, false
		}
		f.Worktree, f.WorktreeSeen = removed, 0
	case "store gc":
		if f.Worktree == removed {
			f.Worktree = noTree
		}
	}
	return f, true
}

var commands = []string{"up", "sync", "edit a.go", "delete b.go", "switch branch", "add a worktree and build it", "remove the worktree", "store gc"}

func starts() []flow {
	fresh := flow{Store: notBuilt}
	built, _ := step(fresh, "up")
	both, _ := step(built, "add a worktree and build it")
	return []flow{fresh, built, both}
}

func flowModel() modelcheck.Model[flow, string] {
	return modelcheck.Model[flow, string]{Init: starts(), Actions: func(flow) []string { return commands }, Step: step}
}

// rig is the real repo and store, made new for every replay.
type rig struct {
	dir, repo, wt, storeDir string
	f                       flow // what the test did to the files; answers are read back
}

func (r *rig) cmd(dir, name string, args ...string) (string, error) {
	c := exec.Command(name, args...)
	c.Dir = dir
	out, err := c.Output()
	if err != nil {
		detail := ""
		if x, ok := err.(*exec.ExitError); ok {
			detail = string(x.Stderr)
		}
		return "", fmt.Errorf("%s %v: %w %s%s", filepath.Base(name), args, err, out, detail)
	}
	return string(out), nil
}

func (r *rig) git(args ...string) error {
	_, err := r.cmd(r.repo, "git", args...)
	return err
}

func (r *rig) ctx(dir string, args ...string) (string, error) {
	return r.cmd(dir, binary, append(args, "--store", r.storeDir)...)
}

func (r *rig) file(name, body string) error {
	return os.WriteFile(filepath.Join(r.repo, name), []byte("package p\n"+body), 0o644)
}

const withGamma = "func Alpha() {}\n\nfunc Gamma() { Alpha() }\n"

func (r *rig) Reset(start flow) error {
	if err := os.RemoveAll(r.dir); err != nil {
		return err
	}
	r.repo, r.wt, r.storeDir = filepath.Join(r.dir, "repo"), filepath.Join(r.dir, "wt"), filepath.Join(r.dir, "store")
	if err := os.MkdirAll(r.repo, 0o755); err != nil {
		return err
	}
	for _, step := range []func() error{
		func() error { return r.git("init", "-q") },
		func() error { return r.git("symbolic-ref", "HEAD", "refs/heads/main") },
		func() error { return r.git("config", "user.email", "t@example.invalid") },
		func() error { return r.git("config", "user.name", "t") },
		func() error { return r.git("config", "core.autocrlf", "false") },
		func() error { return r.file("a.go", "func Alpha() {}\n") },
		func() error { return r.file("b.go", "func Beta() { Alpha() }\n") },
		func() error { return r.git("add", "a.go", "b.go") },
		func() error { return r.git("commit", "-qm", "main") },
		func() error { return r.git("checkout", "-q", "-b", "other") },
		func() error { return r.git("rm", "-q", "b.go") },
		func() error { return r.file("c.go", "func Delta() { Alpha() }\n") },
		func() error { return r.git("add", "c.go") },
		func() error { return r.git("commit", "-qm", "other") },
		func() error { return r.git("checkout", "-q", "main") },
		// no detached cleaner may outlive a step
		func() error { _, err := r.ctx(r.repo, "config", "store-auto-prune", "off"); return err },
	} {
		if err := step(); err != nil {
			return err
		}
	}
	r.f = flow{Store: notBuilt}
	if start.Store != notBuilt {
		if err := r.Apply("up"); err != nil {
			return err
		}
	}
	if start.Worktree == live {
		return r.Apply("add a worktree and build it")
	}
	return nil
}

func (r *rig) Apply(a string) (err error) {
	switch a {
	case "up":
		_, err = r.ctx(r.repo, "up")
	case "sync":
		_, err = r.ctx(r.repo, "sync")
	case "edit a.go":
		r.f.Gamma = !r.f.Gamma
		body := "func Alpha() {}\n"
		if r.f.Gamma {
			body = withGamma
		}
		err = r.file("a.go", body)
	case "delete b.go":
		r.f.NoB = true
		err = os.Remove(filepath.Join(r.repo, "b.go"))
	case "switch branch":
		r.f.Other, r.f.Gamma, r.f.NoB = !r.f.Other, false, false
		to := "main"
		if r.f.Other {
			to = "other"
		}
		err = r.git("checkout", "-q", "-f", to)
	case "add a worktree and build it":
		r.f.Worktree = live
		if err = r.git("worktree", "add", "-q", "--detach", r.wt, "main"); err == nil {
			_, err = r.ctx(r.wt, "up")
		}
	case "remove the worktree":
		r.f.Worktree = removed
		err = r.git("worktree", "remove", "--force", r.wt)
	case "store gc":
		_, err = r.ctx(r.repo, "store", "gc", "--yes")
	}
	return err
}

// answers asks the store which functions there are; notBuilt when it has none.
func (r *rig) answers(dir, storeKey string) (int, error) {
	if _, err := os.Stat(filepath.Join(r.storeDir, storeKey, "graph", "nodes.ndjson")); err != nil {
		return notBuilt, nil
	}
	out, err := r.ctx(dir, "nodes", "--kind", "function", "--json")
	if err != nil {
		return 0, err
	}
	var nodes []struct{ Label string }
	if err := json.Unmarshal([]byte(out), &nodes); err != nil {
		return 0, fmt.Errorf("%w in %q", err, out)
	}
	got, seen := 0, []string{}
	for _, n := range nodes {
		bit, ok := names[n.Label]
		if !ok || slices.Contains(seen, n.Label) {
			return 0, fmt.Errorf("lookup answered %q, which is unknown or twice", out)
		}
		seen = append(seen, n.Label)
		got |= bit
	}
	return got, nil
}

func (r *rig) Observe() (got flow, err error) {
	got = r.f
	if got.Store, err = r.answers(r.repo, "repo"); err != nil {
		return got, err
	}
	// which build it was is not visible in a lookup; the next "up" shows it
	got.StoreOther = got.Store != notBuilt && got.Store&delta != 0
	stores, _ := filepath.Glob(filepath.Join(r.storeDir, "repo--wt-*"))
	got.WorktreeSeen = 0
	switch {
	case got.Worktree == live && len(stores) == 1:
		got.WorktreeSeen, err = r.answers(r.wt, filepath.Base(stores[0]))
	case got.Worktree == removed && len(stores) == 0:
		got.Worktree = noTree
	case got.Worktree == noTree && len(stores) != 0:
		return got, fmt.Errorf("a store is left for a worktree that never was or was cleaned: %v", stores)
	}
	return got, err
}

func TestConformFlow(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the built program for every step")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	depth := 2
	if v, err := strconv.Atoi(os.Getenv("CTX_OPTIMIZE_TEST_FLOW_DEPTH")); err == nil {
		depth = v
	}
	r := &rig{dir: filepath.Join(testpin.Root, "flow")}
	rep := modelcheck.Conform(flowModel(), modelcheck.Bound{Depth: depth}, r)
	t.Logf("MODEL flow (depth %d): %v", depth, rep)
	if rep.Failure != nil {
		t.Fatal(strings.TrimSpace(rep.Failure.String()))
	}
}

func TestFlowModelAlone(t *testing.T) {
	for _, d := range []int{2, 3, 4, 5, 0} {
		t.Logf("depth %d: %v", d, modelcheck.Explore(flowModel(), modelcheck.Bound{Depth: d}))
	}
}
