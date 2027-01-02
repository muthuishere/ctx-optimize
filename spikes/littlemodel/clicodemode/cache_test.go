// A model of clicodemode's compiled-plan cache (public package, exported API
// only). The promise: a plan is reused only when the entry and every import are
// unchanged, and a reused plan is the same as a fresh one.
package cachemodel

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/muthuishere/clicodemode/codemode"
	lm "github.com/muthuishere/littlemodel"
)

const (
	plain = iota // no import
	file         // imports ./dep.js
	module       // imports a registered module
)

var entries = [...]string{
	plain:  "const n = 1\nn",
	file:   "import {x} from './dep.js'\nx",
	module: "import {y} from 'app:greet'\ny",
}

const gone = 2 // Dep: 0 and 1 are two versions of dep.js

type state struct {
	Entry, Dep int
	Saved      [3]int // per entry: 0 nothing saved, else the Dep version saved, plus 1
	Hit        bool   // the last compile came from the cache
	Errors     bool   // the last compile reported a problem
	Stale      bool   // a plan that differs from a fresh compile
}

// model says what the cache does. modulesHit is what the package promises;
// without it, the model says what it does today.
func model(modulesHit bool) lm.Model[state, string] {
	return lm.Model[state, string]{
		Init: []state{{}},
		Actions: func(state) []string {
			return []string{"compile", "use plain", "use file", "use module", "write v1", "write v2", "delete dep"}
		},
		Step: func(s state, a string) (state, bool) {
			switch a {
			case "compile":
				s.Errors = s.Entry == file && s.Dep == gone
				version := 1
				if s.Entry == file {
					version += s.Dep
				}
				s.Hit = !s.Errors && s.Saved[s.Entry] == version && (modulesHit || s.Entry != module)
				if !s.Errors {
					s.Saved[s.Entry] = version
				}
				return s, true
			case "use plain", "use file", "use module":
				to := slices.Index([]string{"use plain", "use file", "use module"}, a)
				if to == s.Entry {
					return s, false
				}
				s.Entry = to
			default:
				to := slices.Index([]string{"write v1", "write v2", "delete dep"}, a)
				if to == s.Dep {
					return s, false
				}
				s.Dep = to
			}
			s.Hit, s.Errors = false, false
			return s, true
		},
		Reached: map[string]func(state, string, state) bool{
			"a cache hit":                 func(_ state, _ string, s state) bool { return s.Hit },
			"a miss after an import edit": func(b state, a string, s state) bool { return a == "compile" && b.Entry == file && b.Saved[file] > 0 && !s.Hit },
			"a missing import":            func(_ state, _ string, s state) bool { return s.Errors },
		},
	}
}

// rig is the real engine with its cache in a temp folder.
type rig struct {
	t       *testing.T
	noCache bool
	dir     string
	engine  *codemode.Engine
	s       state
}

func (r *rig) Reset(s state) error {
	r.dir, r.s = r.t.TempDir(), s
	reg := codemode.NewRegistry("1.0.0")
	if err := reg.RegisterModule(codemode.Module{Name: "app:greet", Source: "export const y = 1"}); err != nil {
		return err
	}
	r.engine = codemode.NewEngine(reg)
	if !r.noCache {
		r.engine.Cache = &codemode.Cache{Dir: filepath.Join(r.dir, "cache")}
	}
	return r.Apply("write v1")
}

func (r *rig) Apply(a string) error {
	dep := filepath.Join(r.dir, "dep.js")
	main := filepath.Join(r.dir, "main.js")
	r.s.Hit, r.s.Errors = false, false
	switch a {
	case "compile":
		src := entries[r.s.Entry]
		plan, diags, hit := r.engine.CompilePlan(src, main)
		r.s.Hit, r.s.Errors = hit, len(diags) > 0
		if hit {
			fresh, _ := r.engine.Compile(src, main)
			if fresh == nil || fresh.CacheKey != plan.CacheKey || !slices.Equal(fresh.Imports, plan.Imports) {
				r.s.Stale = true
			}
		}
		if !r.s.Errors {
			r.s.Saved[r.s.Entry] = 1
			if r.s.Entry == file {
				r.s.Saved[file] += r.s.Dep
			}
		}
	case "use plain":
		r.s.Entry = plain
	case "use file":
		r.s.Entry = file
	case "use module":
		r.s.Entry = module
	case "write v1":
		r.s.Dep = 0
		return os.WriteFile(dep, []byte("export const x = 1"), 0o644)
	case "write v2":
		r.s.Dep = 1
		return os.WriteFile(dep, []byte("export const x = 2"), 0o644)
	case "delete dep":
		r.s.Dep = gone
		return os.Remove(dep)
	}
	return nil
}

func (r *rig) Observe() (state, error) { return r.s, nil }

func TestPlanCache(t *testing.T) {
	r := lm.Check(t, model(false), &rig{t: t}, lm.Options{Depth: 5})
	t.Logf("MODEL clicodemode plan cache (depth 5): %v", r)
	t.Logf("MODEL clicodemode plan cache model alone: %v", lm.Check(t, model(false), nil, lm.Options{}))
	lm.Check(t, model(false), &rig{t: t}, lm.Options{Walks: 100, Length: 30, Seed: 1})
	lm.Breaks(t, model(false), &rig{t: t, noCache: true}, lm.Options{Depth: 5})
}

// Seen while reading cache.go; the model shows it in three steps and pins it: a program that imports a registered module is compiled
// again every time (the cache looks for the module as a file). Nothing wrong is
// answered; the work is only not saved. This test fails once that is fixed.
func TestFindingModuleImportsNeverHit(t *testing.T) {
	r := lm.Conform(model(true), &rig{t: t}, lm.Options{Depth: 5})
	if r.Failure == nil || r.Failure.Kind != lm.Differs || !slices.Equal(r.Failure.Path, []string{"use module", "compile", "compile"}) {
		t.Fatal("a module import is now cached, or something else differs: ", r, r.Failure)
	}
	t.Log(r.Failure)
}
