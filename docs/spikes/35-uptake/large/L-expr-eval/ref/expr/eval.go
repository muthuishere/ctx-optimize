// Package expr evaluates arithmetic expressions with variables and functions.
package expr

import (
	"fmt"
	"math"
)

// Eval parses and evaluates src using vars for variable lookups.
func Eval(src string, vars map[string]float64) (float64, error) {
	n, err := parse(src)
	if err != nil {
		return 0, err
	}
	v, err := eval(n, vars)
	if err != nil {
		return 0, err
	}
	return v, nil
}

func finite(v float64) (float64, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, errNotFinite
	}
	return v, nil
}

func eval(n node, vars map[string]float64) (float64, error) {
	switch n := n.(type) {
	case numNode:
		return n.val, nil
	case varNode:
		v, ok := vars[n.name]
		if !ok {
			return 0, fmt.Errorf("%w: %s", ErrUnknownVar, n.name)
		}
		return v, nil
	case negNode:
		v, err := eval(n.x, vars)
		return -v, err
	case binNode:
		l, err := eval(n.l, vars)
		if err != nil {
			return 0, err
		}
		r, err := eval(n.r, vars)
		if err != nil {
			return 0, err
		}
		switch n.op {
		case '+':
			return finite(l + r)
		case '-':
			return finite(l - r)
		case '*':
			return finite(l * r)
		case '/':
			if r == 0 {
				return 0, ErrDivZero
			}
			return finite(l / r)
		default:
			return finite(math.Pow(l, r))
		}
	case callNode:
		def, ok := funcs[n.name]
		if !ok {
			return 0, fmt.Errorf("%w: %s", ErrUnknownFunc, n.name)
		}
		if len(n.args) < def.minArgs || (def.maxArgs >= 0 && len(n.args) > def.maxArgs) {
			return 0, fmt.Errorf("%s: wrong number of arguments (%d)", n.name, len(n.args))
		}
		args := make([]float64, len(n.args))
		for i, a := range n.args {
			v, err := eval(a, vars)
			if err != nil {
				return 0, err
			}
			args[i] = v
		}
		v, err := def.fn(args)
		if err != nil {
			return 0, err
		}
		return finite(v)
	}
	return 0, fmt.Errorf("unknown node %T", n)
}
