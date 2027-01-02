package modelcheck_test

import (
	"fmt"

	"github.com/muthuishere/ctx-optimize/internal/modelcheck"
)

// Two workers take a lock by looking first and then taking it. The model finds
// the shortest way for both to end up holding it.
func ExampleExplore() {
	type state struct {
		Held    bool
		Saw     [2]bool // the worker saw the lock free
		Holding [2]bool
	}
	type action struct {
		Do     string
		Worker int
	}
	m := modelcheck.Model[state, action]{
		Init:    []state{{}},
		Actions: func(state) []action { return []action{{"look", 0}, {"look", 1}, {"take", 0}, {"take", 1}} },
		Step: func(s state, a action) (state, bool) {
			switch a.Do {
			case "look":
				if s.Held || s.Holding[a.Worker] {
					return s, false
				}
				s.Saw[a.Worker] = true
			case "take":
				if !s.Saw[a.Worker] || s.Holding[a.Worker] {
					return s, false
				}
				s.Held, s.Holding[a.Worker] = true, true
			}
			return s, true
		},
		Check: func(_ state, _ action, s state) string {
			if s.Holding[0] && s.Holding[1] {
				return "two holders"
			}
			return ""
		},
	}
	r := modelcheck.Explore(m, modelcheck.Bound{})
	fmt.Println(r.Failure.Rule, r.Failure.Path)
	// Output: two holders [{look 0} {look 1} {take 0} {take 1}]
}
