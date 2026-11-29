package api

import (
	"fmt"
	"math"
	"slices"
)

// noBound marks a missing min or max.
const noBound = math.MinInt

func getString(m map[string]any, name string, required bool, errs *[]FieldError) (string, bool) {
	raw, ok := m[name]
	if !ok || raw == nil {
		if required {
			*errs = append(*errs, FieldError{name, "required"})
		}
		return "", false
	}
	s, ok := raw.(string)
	if !ok {
		*errs = append(*errs, FieldError{name, "must be a string"})
		return "", false
	}
	return s, true
}

func getInt(m map[string]any, name string, required bool, errs *[]FieldError) (int, bool) {
	raw, ok := m[name]
	if !ok || raw == nil {
		if required {
			*errs = append(*errs, FieldError{name, "required"})
		}
		return 0, false
	}
	f, ok := raw.(float64)
	if !ok || f != math.Trunc(f) || math.Abs(f) > 1e15 {
		*errs = append(*errs, FieldError{name, "must be an integer"})
		return 0, false
	}
	return int(f), true
}

func getBool(m map[string]any, name string, required bool, errs *[]FieldError) (bool, bool) {
	raw, ok := m[name]
	if !ok || raw == nil {
		if required {
			*errs = append(*errs, FieldError{name, "required"})
		}
		return false, false
	}
	b, ok := raw.(bool)
	if !ok {
		*errs = append(*errs, FieldError{name, "must be a boolean"})
		return false, false
	}
	return b, true
}

func checkRange(errs *[]FieldError, name string, v, min, max int, what string) {
	if min != noBound && v < min {
		*errs = append(*errs, FieldError{name, fmt.Sprintf("%s must be at least %d", what, min)})
	}
	if max != noBound && v > max {
		*errs = append(*errs, FieldError{name, fmt.Sprintf("%s must be at most %d", what, max)})
	}
}

func checkEnum(errs *[]FieldError, name, v string, allowed []string) {
	if !slices.Contains(allowed, v) {
		*errs = append(*errs, FieldError{name, fmt.Sprintf("must be one of %v", allowed)})
	}
}
