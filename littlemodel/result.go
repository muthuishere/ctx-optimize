package littlemodel

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// Outcome is what a run can honestly claim.
type Outcome int

const (
	Failed   Outcome = iota // see Result.Failure
	Complete                // every state within the bound visited
	Cut                     // the bound stopped it: states beyond it were not visited
	Sampled                 // random walks or one replayed path only
)

// Kind says what sort of failure it was.
type Kind string

const (
	Broke     Kind = "broke a rule"
	Differs   Kind = "differs"
	Errored   Kind = "error"
	Unreached Kind = "unreached"
	Stuck     Kind = "stuck"
	Empty     Kind = "empty"
)

// Result is what a run saw.
type Result[S, A any] struct {
	Outcome Outcome
	States  int // different states seen
	Steps   int // steps checked
	Depth   int // longest path walked
	Walks   int // sampling only
	Seed    uint64
	Failure *Failure[S, A]

	cutDepth, cutStates int
}

// Failure is a way to a broken rule.
type Failure[S, A any] struct {
	Kind        Kind
	Rule        string
	Init        S
	Path        []A
	States      []S // the model's state after each step of Path
	Model, Real S   // Kind Differs only
	Replay      string
}

func (r Result[S, A]) fail(f *Failure[S, A]) Result[S, A] {
	r.Outcome, r.Failure = Failed, f
	return r
}

// String is one line, the same on every system for one model.
func (r Result[S, A]) String() string {
	counts := fmt.Sprintf("states %d, steps %d, longest path %d", r.States, r.Steps, r.Depth)
	switch r.Outcome {
	case Complete:
		return "every state within the bound visited: " + counts
	case Cut:
		var why []string
		if r.cutDepth > 0 {
			why = append(why, fmt.Sprintf("paths longer than %d steps not walked", r.cutDepth))
		}
		if r.cutStates > 0 {
			why = append(why, fmt.Sprintf("stopped at %d states", r.cutStates))
		}
		return "cut by the bound (" + strings.Join(why, "; ") + "): " + counts
	case Sampled:
		if r.Walks == 0 {
			return "sampled (one replayed path): " + counts
		}
		return fmt.Sprintf("sampled (seed %d, %d walks): %s", r.Seed, r.Walks, counts)
	}
	return "failed (" + string(r.Failure.Kind) + "): " + counts
}

// String shows the start, every step with the state after it, and how to run
// the same path again.
func (f *Failure[S, A]) String() string {
	var b strings.Builder
	b.WriteString(f.Rule + "\n")
	if f.Replay == "" {
		return b.String()
	}
	fmt.Fprintf(&b, "  start:  %+v\n", f.Init)
	for i, a := range f.Path {
		fmt.Fprintf(&b, "  step %d: %+v\n          -> %+v\n", i+1, a, f.States[i])
	}
	if f.Kind == Differs {
		fmt.Fprintf(&b, "  model:  %+v\n  real:   %+v\n", f.Model, f.Real)
		m, r := reflect.ValueOf(&f.Model).Elem(), reflect.ValueOf(&f.Real).Elem()
		for i := 0; m.Kind() == reflect.Struct && i < m.NumField(); i++ {
			if x, y := fmt.Sprintf("%+v", m.Field(i)), fmt.Sprintf("%+v", r.Field(i)); x != y {
				fmt.Fprintf(&b, "  field %s: model %s, real %s\n", m.Type().Field(i).Name, x, y)
			}
		}
	}
	fmt.Fprintf(&b, "  again:  Options{Replay: %q}\n", f.Replay)
	return b.String()
}

// explain fills in the path of a failure.
func (m Model[S, A]) explain(f *Failure[S, A], start int, choices []int, actions []A) *Failure[S, A] {
	f.Init, f.Path, f.States = m.Init[start], actions, nil
	s := f.Init
	for _, a := range actions {
		s, _ = m.Step(s, a)
		f.States = append(f.States, s)
	}
	parts := make([]string, len(choices))
	for i, c := range choices {
		parts[i] = strconv.Itoa(c)
	}
	f.Replay = strconv.Itoa(start) + ":" + strings.Join(parts, ".")
	return f
}
