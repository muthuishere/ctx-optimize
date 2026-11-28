package expr

import (
	"fmt"
	"math"
)

type funcDef struct {
	minArgs, maxArgs int // maxArgs < 0 means unbounded
	fn               func(a []float64) (float64, error)
}

func unary(f func(float64) float64) func([]float64) (float64, error) {
	return func(a []float64) (float64, error) { return f(a[0]), nil }
}

var funcs = map[string]funcDef{
	"sin": {1, 1, unary(math.Sin)},
	"cos": {1, 1, unary(math.Cos)},
	"abs": {1, 1, unary(math.Abs)},
	"sqrt": {1, 1, func(a []float64) (float64, error) {
		if a[0] < 0 {
			return 0, fmt.Errorf("sqrt of negative number %g", a[0])
		}
		return math.Sqrt(a[0]), nil
	}},
	"min": {1, -1, func(a []float64) (float64, error) {
		m := a[0]
		for _, v := range a[1:] {
			m = math.Min(m, v)
		}
		return m, nil
	}},
	"max": {1, -1, func(a []float64) (float64, error) {
		m := a[0]
		for _, v := range a[1:] {
			m = math.Max(m, v)
		}
		return m, nil
	}},
}
