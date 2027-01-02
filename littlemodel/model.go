// Package littlemodel checks real code against a small model of it, from an
// ordinary Go test. It visits every state of the model within a bound (breadth
// first, so a failing path is a shortest one) or samples random walks, and can
// drive the real thing through the same steps. It proves no program correct.
//
// The order of everything depends only on the model's Init and Actions, so the
// same model gives the same counts and paths on every system.
package littlemodel

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// Model says what may happen. Its functions must depend on their arguments
// only, and must not change the state they are given.
type Model[S, A any] struct {
	Init    []S
	Actions func(S) []A
	Step    func(S, A) (S, bool) // false: the action is not possible here

	// Check returns "" or the rule this step broke.
	Check func(before S, a A, after S) string
	// Reached names situations that must happen in at least one step.
	Reached map[string]func(before S, a A, after S) bool
	// CanReach, if set, must stay reachable from every visited state.
	CanReach func(S) bool
	// Key says which states count as the same one. Needed when S cannot be
	// compared with ==; also merges states that only look different.
	Key func(S) any
	// Same compares the model's state with the real one. Default: reflect.DeepEqual.
	Same func(model, real S) bool
}

// Sut is the thing under test.
type Sut[S, A any] interface {
	// Reset throws everything away and brings the system to a start state.
	Reset(init S) error
	// Apply does one action.
	Apply(A) error
	// Observe reports what the real thing did, in the model's shape, and
	// changes nothing.
	Observe() (S, error)
}

// Options bound a walk. The zero value visits every state, up to States = 1<<20.
type Options struct {
	Depth  int    // longest path to walk; 0: no limit
	States int    // most states to keep; 0: 1<<20
	Walks  int    // more than 0: sample this many random walks instead
	Length int    // steps per walk; 0: 20
	Seed   uint64 // which random walks
	Replay string // run only this path, as printed by a failure
}

// Explore visits every state within the bound and checks every step.
func Explore[S, A any](m Model[S, A], o Options) Result[S, A] { return walk(m, nil, o) }

// Conform is Explore that also takes the real thing through every step: it
// resets it, replays the shortest path to the state, applies the action and
// compares.
func Conform[S, A any](m Model[S, A], sut Sut[S, A], o Options) Result[S, A] { return walk(m, sut, o) }

type node[S, A any] struct {
	state  S
	parent int // -1 for a start state
	choice int // index in Actions(parent), or in Init
	action A
	depth  int
	open   bool // the bound hid one of its steps
}

func (m Model[S, A]) key(s S) any {
	if m.Key != nil {
		return m.Key(s)
	}
	return s
}

// usable reports why the model cannot be walked at all.
func (m Model[S, A]) usable() string {
	switch {
	case len(m.Init) == 0 || m.Actions == nil || m.Step == nil:
		return "the model took no step: Init, Actions and Step are all needed"
	case m.Key == nil && !reflect.ValueOf(&m.Init[0]).Elem().Comparable():
		return "states cannot be compared with ==: set Model.Key"
	}
	return ""
}

func walk[S, A any](m Model[S, A], sut Sut[S, A], o Options) (r Result[S, A]) {
	if why := m.usable(); why != "" {
		return r.fail(&Failure[S, A]{Kind: Empty, Rule: why})
	}
	if o.States <= 0 {
		o.States = 1 << 20
	}
	var nodes []node[S, A]
	var edges [][2]int
	seen := map[any]int{}
	for i, s := range m.Init {
		if _, ok := seen[m.key(s)]; !ok {
			seen[m.key(s)] = len(nodes)
			nodes = append(nodes, node[S, A]{state: s, parent: -1, choice: i})
		}
	}
	// path gives the way to node i: the start's index and the choices made.
	path := func(i int) (start int, choices []int, actions []A) {
		for ; nodes[i].parent >= 0; i = nodes[i].parent {
			choices, actions = append(choices, nodes[i].choice), append(actions, nodes[i].action)
		}
		slices.Reverse(choices)
		slices.Reverse(actions)
		return nodes[i].choice, choices, actions
	}
	reached := map[string]bool{}
	for i := 0; i < len(nodes); i++ {
		n := nodes[i]
		for choice, a := range m.Actions(n.state) {
			next, ok := m.Step(n.state, a)
			if !ok {
				continue
			}
			if o.Depth > 0 && n.depth >= o.Depth {
				nodes[i].open, r.cutDepth = true, o.Depth
				continue
			}
			r.Steps++
			f := m.judge(n.state, a, next, reached)
			var start int
			var choices []int
			var actions []A
			if sut != nil || f != nil {
				start, choices, actions = path(i)
				choices, actions = append(choices, choice), append(actions, a)
			}
			if f == nil && sut != nil {
				f = m.compare(next, func() (S, error) { return replay(sut, m.Init[start], actions) })
			}
			if f != nil {
				r.States = len(nodes)
				return r.fail(m.explain(f, start, choices, actions))
			}
			k := m.key(next)
			j, old := seen[k]
			if !old {
				if len(nodes) >= o.States {
					nodes[i].open, r.cutStates = true, o.States
					continue
				}
				j = len(nodes)
				seen[k] = j
				nodes = append(nodes, node[S, A]{state: next, parent: i, choice: choice, action: a, depth: n.depth + 1})
				r.Depth = max(r.Depth, n.depth+1)
			}
			if m.CanReach != nil {
				edges = append(edges, [2]int{i, j})
			}
		}
	}
	r.States = len(nodes)
	r.Outcome = Complete
	if r.cutDepth > 0 || r.cutStates > 0 {
		r.Outcome = Cut
	}
	if f := m.vacuous(r.Steps, reached); f != nil {
		return r.fail(f)
	}
	if i := m.stuck(nodes, edges); i >= 0 {
		start, choices, actions := path(i)
		return r.fail(m.explain(&Failure[S, A]{Kind: Stuck, Rule: "from here the goal (CanReach) can no longer be reached"}, start, choices, actions))
	}
	return r
}

// judge runs the model's own checks on one step.
func (m Model[S, A]) judge(before S, a A, after S, reached map[string]bool) *Failure[S, A] {
	for name, happened := range m.Reached {
		if !reached[name] && happened(before, a, after) {
			reached[name] = true
		}
	}
	if m.Check != nil {
		if rule := m.Check(before, a, after); rule != "" {
			return &Failure[S, A]{Kind: Broke, Rule: rule}
		}
	}
	return nil
}

// compare asks the real thing for its state and compares. A panic in it is an
// error like any other.
func (m Model[S, A]) compare(want S, ask func() (S, error)) (f *Failure[S, A]) {
	got, err := guard(ask)
	if err != nil {
		return &Failure[S, A]{Kind: Errored, Rule: "the real code failed: " + err.Error()}
	}
	same := m.Same
	if same == nil {
		same = func(a, b S) bool { return reflect.DeepEqual(a, b) }
	}
	if !same(want, got) {
		return &Failure[S, A]{Kind: Differs, Rule: "the real code differs from the model", Model: want, Real: got}
	}
	return nil
}

func guard[S any](ask func() (S, error)) (got S, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	return ask()
}

func replay[S, A any](sut Sut[S, A], init S, path []A) (got S, err error) {
	if err := sut.Reset(init); err != nil {
		return got, fmt.Errorf("reset: %w", err)
	}
	for _, a := range path {
		if err := sut.Apply(a); err != nil {
			return got, err
		}
	}
	return sut.Observe()
}

// vacuous fails a walk that checked nothing it was meant to.
func (m Model[S, A]) vacuous(steps int, reached map[string]bool) *Failure[S, A] {
	if steps == 0 {
		return &Failure[S, A]{Kind: Empty, Rule: "the model took no step"}
	}
	var never []string
	for name := range m.Reached {
		if !reached[name] {
			never = append(never, name)
		}
	}
	slices.Sort(never)
	if never != nil {
		return &Failure[S, A]{Kind: Unreached, Rule: "never happened: " + strings.Join(never, ", ")}
	}
	return nil
}

// stuck returns the first node (so a nearest one) with no way to the goal, or
// -1. A node with a hidden step may have one, so it counts as fine.
func (m Model[S, A]) stuck(nodes []node[S, A], edges [][2]int) int {
	if m.CanReach == nil {
		return -1
	}
	from := make([][]int, len(nodes))
	for _, e := range edges {
		from[e[1]] = append(from[e[1]], e[0])
	}
	fine := make([]bool, len(nodes))
	var queue []int
	for i, n := range nodes {
		if n.open || m.CanReach(n.state) {
			fine[i] = true
			queue = append(queue, i)
		}
	}
	for ; len(queue) > 0; queue = queue[1:] {
		for _, p := range from[queue[0]] {
			if !fine[p] {
				fine[p] = true
				queue = append(queue, p)
			}
		}
	}
	return slices.Index(fine, false)
}
