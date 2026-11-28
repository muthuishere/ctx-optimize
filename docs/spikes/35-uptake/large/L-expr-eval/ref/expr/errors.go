package expr

import (
	"errors"
	"fmt"
)

var (
	// ErrDivZero reports a division by zero.
	ErrDivZero = errors.New("division by zero")
	// ErrUnknownVar reports a variable missing from the environment.
	ErrUnknownVar = errors.New("unknown variable")
	// ErrUnknownFunc reports a call to an unknown function.
	ErrUnknownFunc = errors.New("unknown function")
	// errNotFinite reports a NaN or infinite result.
	errNotFinite = errors.New("result is not finite")
)

// SyntaxError describes malformed input at byte offset Pos.
type SyntaxError struct {
	Pos int
	Msg string
}

func (e *SyntaxError) Error() string { return fmt.Sprintf("syntax error at %d: %s", e.Pos, e.Msg) }
