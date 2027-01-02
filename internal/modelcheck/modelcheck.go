// Package modelcheck is a small explicit-state checker for tests: it visits
// every state of a model within a bound, breadth first, and can drive real code
// through every step it visited (Conform). Imported by tests only. This is
// bounded checking, not a proof of any program.
//
// The walk is deterministic: the same model gives the same states, order and
// shortest failing path on every system, as long as Init and Actions return
// their values in a fixed order. Standard library only.
package modelcheck

import (
	"fmt"
	"slices"
	"strings"
)

// Model states what may happen. Every function must be a pure function of its
// arguments.
type Model[S, A comparable] struct {
	Init    []S
	Actions func(S) []A
	Step    func(S, A) (S, bool)                // false: the action is not possible here
	Check   func(before S, a A, after S) string // "" or the broken rule, for each step
}

// Bound stops a walk. Zero means no limit.
type Bound struct{ Depth, States int }

// Report is what a walk saw.
type Report[S, A comparable] struct {
	States, Steps int
	Depth         int  // longest of the shortest paths walked
	Cut           bool // true: the bound stopped it, so not every state was visited
	Failure       *Failure[S, A]
}

// Failure is the shortest way to a broken rule.
type Failure[S, A comparable] struct {
	Rule  string
	Init  S
	Path  []A
	State S
}

func (f *Failure[S, A]) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n  start: %+v\n", f.Rule, f.Init)
	for i, a := range f.Path {
		fmt.Fprintf(&b, "  step %d: %+v\n", i+1, a)
	}
	fmt.Fprintf(&b, "  state: %+v", f.State)
	return b.String()
}

type node[S, A comparable] struct {
	state  S
	parent int // -1 for a start state
	action A
	depth  int
}

// Sut is the thing under test. It may be code in this process or another
// program behind these three methods.
type Sut[S, A comparable] interface {
	// Reset throws away everything and brings the system to a start state.
	Reset(init S) error
	// Apply does one action.
	Apply(A) error
	// Observe reports what the real code did, in the model's own shape.
	Observe() (S, error)
}

// Explore visits every state within the bound and checks every step.
func Explore[S, A comparable](m Model[S, A], b Bound) Report[S, A] {
	return walk(m, b, nil)
}

// Conform is Explore that also takes the system under test through every step:
// it resets it, replays the shortest path to the state, applies the action and
// compares what it sees with the model's next state.
func Conform[S, A comparable](m Model[S, A], b Bound, sut Sut[S, A]) Report[S, A] {
	return walk(m, b, sut)
}

// String gives the counts on one line, the same on every system for one model.
func (r Report[S, A]) String() string {
	return fmt.Sprintf("states %d, steps %d, longest path %d, cut by the bound: %v", r.States, r.Steps, r.Depth, r.Cut)
}

func walk[S, A comparable](m Model[S, A], b Bound, sut Sut[S, A]) Report[S, A] {
	var r Report[S, A]
	var nodes []node[S, A]
	seen := map[S]bool{}
	for _, s := range m.Init {
		if !seen[s] {
			seen[s] = true
			nodes = append(nodes, node[S, A]{state: s, parent: -1})
		}
	}
	path := func(i int) (S, []A) {
		var as []A
		for ; nodes[i].parent >= 0; i = nodes[i].parent {
			as = append(as, nodes[i].action)
		}
		slices.Reverse(as)
		return nodes[i].state, as
	}
	for i := 0; i < len(nodes); i++ {
		n := nodes[i]
		for _, a := range m.Actions(n.state) {
			next, ok := m.Step(n.state, a)
			if !ok {
				continue
			}
			if b.Depth > 0 && n.depth >= b.Depth {
				r.Cut = true
				continue
			}
			r.Steps++
			fail := func(rule string, state S) Report[S, A] {
				init, p := path(i)
				r.States = len(nodes)
				r.Failure = &Failure[S, A]{Rule: rule, Init: init, Path: append(p, a), State: state}
				return r
			}
			if m.Check != nil {
				if rule := m.Check(n.state, a, next); rule != "" {
					return fail(rule, next)
				}
			}
			if sut != nil {
				init, p := path(i)
				got, err := replay(sut, init, append(p, a))
				if err != nil {
					return fail("the real code failed: "+err.Error(), next)
				}
				if got != next {
					return fail(fmt.Sprintf("the real code differs from the model\n  model: %+v\n  real:  %+v", next, got), next)
				}
			}
			if seen[next] {
				continue
			}
			if b.States > 0 && len(nodes) >= b.States {
				r.Cut = true
				continue
			}
			seen[next] = true
			nodes = append(nodes, node[S, A]{state: next, parent: i, action: a, depth: n.depth + 1})
			r.Depth = max(r.Depth, n.depth+1)
		}
	}
	r.States = len(nodes)
	return r
}

func replay[S, A comparable](sut Sut[S, A], init S, path []A) (got S, err error) {
	if err := sut.Reset(init); err != nil {
		return got, err
	}
	for _, a := range path {
		if err := sut.Apply(a); err != nil {
			return got, err
		}
	}
	return sut.Observe()
}
