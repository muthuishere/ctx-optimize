package pipeline

import "fmt"

// windowMax (stage 17) slides a window of width w over the sequence and emits the
// maximum of each window: out[i] = max(in[i], ..., in[i+w-1]) for every
// i such that the whole window fits, i.e. i in [0, len(in)-w].
// The result has len(in)-w+1 elements (empty if w > len(in)).
//
// It never modifies its input and always returns a freshly allocated slice.
type windowMax struct {
	w int
}

// newWindowMax returns the stage with its production parameters.
func newWindowMax() windowMax {
	s := windowMax{w: 3}
	if s.w <= 0 {
		panic(fmt.Sprintf("pipeline: bad window-max parameter %d", s.w))
	}
	return s
}

// Name implements Stage.
func (s windowMax) Name() string { return "window-max" }

// Describe implements Stage.
func (s windowMax) Describe() string {
	return fmt.Sprintf("%s (w=%d)", s.Name(), s.w)
}

// Params returns the stage parameters by name.
func (s windowMax) Params() map[string]int {
	return map[string]int{"w": s.w}
}

// Cost estimates the number of element visits for an input of n elements.
func (s windowMax) Cost(n int) int {
	return n * s.w
}

// Pure reports that the stage has no side effects and is deterministic.
func (s windowMax) Pure() bool { return true }

// String implements fmt.Stringer.
func (s windowMax) String() string { return s.Describe() }

// expectLen is the output length for an input of n elements (-1: data dependent).
func (s windowMax) expectLen(n int) int {
	return max0(n - s.w + 1)
}

// Apply implements Stage.
func (s windowMax) Apply(in []int) []int {
	out := []int{}
	for i := 0; i+s.w <= len(in); i++ {
		m := in[i]
		for j := i + 1; j < i+s.w; j++ {
			if in[j] > m {
				m = in[j]
			}
		}
		out = append(out, m)
	}
	return out
}
