package littlemodel

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// rng is splitmix64: the same numbers from one seed in every Go version.
type rng uint64

func (r *rng) below(n int) int {
	*r += 0x9e3779b97f4a7c15
	z := uint64(*r)
	z = (z ^ z>>30) * 0xbf58476d1ce4e5b9
	z = (z ^ z>>27) * 0x94d049bb133111eb
	return int((z ^ z>>31) % uint64(n))
}

// trail is one path being walked.
type trail[S, A any] struct {
	m       Model[S, A]
	sut     Sut[S, A]
	state   S
	start   int
	choices []int
	actions []A
	reached map[string]bool
}

func (m Model[S, A]) begin(sut Sut[S, A], start int, reached map[string]bool) (*trail[S, A], *Failure[S, A]) {
	t := &trail[S, A]{m: m, sut: sut, start: start, state: m.Init[start], reached: reached}
	if sut != nil {
		_, err := guard(func() (S, error) { return t.state, sut.Reset(t.state) })
		if err != nil {
			return t, t.explain(&Failure[S, A]{Kind: Errored, Rule: "the real code failed: reset: " + err.Error()})
		}
	}
	return t, nil
}

// take makes one allowed step and checks it.
func (t *trail[S, A]) take(choice int, a A, next S) *Failure[S, A] {
	before := t.state
	t.state = next
	t.choices, t.actions = append(t.choices, choice), append(t.actions, a)
	f := t.m.judge(before, a, next, t.reached)
	if f == nil && t.sut != nil {
		f = t.m.compare(next, func() (got S, err error) {
			if err := t.sut.Apply(a); err != nil {
				return got, err
			}
			return t.sut.Observe()
		})
	}
	if f != nil {
		return t.explain(f)
	}
	return nil
}

func (t *trail[S, A]) explain(f *Failure[S, A]) *Failure[S, A] {
	return t.m.explain(f, t.start, t.choices, t.actions)
}

// Sample walks at random from a seed, for spaces too big to visit. A failing
// walk is shortened before it is reported.
func Sample[S, A any](m Model[S, A], sut Sut[S, A], o Options) (r Result[S, A]) {
	if why := m.usable(); why != "" {
		return r.fail(&Failure[S, A]{Kind: Empty, Rule: why})
	}
	if o.Walks <= 0 {
		o.Walks = 100
	}
	if o.Length <= 0 {
		o.Length = 20
	}
	r.Seed = o.Seed
	seen, reached := map[any]bool{}, map[string]bool{}
	for w := range o.Walks {
		random := rng(o.Seed + uint64(w)*0x2545f4914f6cdd1d)
		t, f := m.begin(sut, random.below(len(m.Init)), reached)
		seen[m.key(t.state)] = true
		r.Walks = w + 1
		for f == nil && len(t.actions) < o.Length {
			actions := m.Actions(t.state)
			var can []int
			var next []S
			for i, a := range actions {
				if s, ok := m.Step(t.state, a); ok {
					can, next = append(can, i), append(next, s)
				}
			}
			if can == nil {
				break
			}
			i := random.below(len(can))
			r.Steps++
			f = t.take(can[i], actions[can[i]], next[i])
			seen[m.key(t.state)] = true
			r.Depth = max(r.Depth, len(t.actions))
		}
		if f != nil {
			r.States = len(seen)
			return r.fail(m.shrink(sut, t.start, f))
		}
	}
	r.States, r.Outcome = len(seen), Sampled
	if f := m.vacuous(r.Steps, reached); f != nil {
		return r.fail(f)
	}
	return r
}

// try runs these actions from a start, leaving out any that are not possible,
// and returns the first failure.
func (m Model[S, A]) try(sut Sut[S, A], start int, actions []A) *Failure[S, A] {
	t, f := m.begin(sut, start, map[string]bool{})
	for _, a := range actions {
		if f != nil {
			break
		}
		i := slices.IndexFunc(m.Actions(t.state), func(x A) bool { return reflect.DeepEqual(x, a) })
		if next, ok := m.Step(t.state, a); ok && i >= 0 {
			f = t.take(i, a, next)
		}
	}
	return f
}

// shrink drops ever smaller pieces of the path while the same failure stays.
func (m Model[S, A]) shrink(sut Sut[S, A], start int, best *Failure[S, A]) *Failure[S, A] {
	same := func(f *Failure[S, A]) bool {
		return f != nil && f.Kind == best.Kind && (f.Kind == Errored || f.Rule == best.Rule) && len(f.Path) < len(best.Path)
	}
	for size := len(best.Path) / 2; size > 0; {
		smaller := false
		for from := 0; from+size <= len(best.Path); from++ {
			f := m.try(sut, start, slices.Concat(best.Path[:from], best.Path[from+size:]))
			if same(f) {
				best, smaller = f, true
				break
			}
		}
		if !smaller {
			size /= 2
		}
		size = min(size, len(best.Path))
	}
	return best
}

// Replay runs exactly one path, as printed by a failure: "start:choice.choice".
func Replay[S, A any](m Model[S, A], sut Sut[S, A], path string) (r Result[S, A]) {
	bad := func(why string) Result[S, A] {
		return r.fail(&Failure[S, A]{Kind: Empty, Rule: fmt.Sprintf("replay %q %s", path, why)})
	}
	if why := m.usable(); why != "" {
		return bad("cannot run: " + why)
	}
	head, tail, ok := strings.Cut(path, ":")
	start, err := strconv.Atoi(head)
	if !ok || err != nil || start < 0 || start >= len(m.Init) {
		return bad("does not fit this model")
	}
	t, f := m.begin(sut, start, map[string]bool{})
	for _, part := range strings.FieldsFunc(tail, func(c rune) bool { return c == '.' }) {
		if f != nil {
			break
		}
		i, err := strconv.Atoi(part)
		actions := m.Actions(t.state)
		if err != nil || i < 0 || i >= len(actions) {
			return bad("does not fit this model")
		}
		next, ok := m.Step(t.state, actions[i])
		if !ok {
			return bad("does not fit this model")
		}
		r.Steps++
		f = t.take(i, actions[i], next)
	}
	r.States, r.Depth, r.Outcome = r.Steps+1, r.Steps, Sampled
	if f != nil {
		return r.fail(f)
	}
	return r
}
