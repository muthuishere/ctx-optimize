package littlemodel

import "io"

// T is the part of *testing.T the helpers use.
type T interface {
	Helper()
	Logf(format string, args ...any)
	Errorf(format string, args ...any)
	Fatalf(format string, args ...any)
}

// Run picks the walk the options ask for: a replay, samples, or every state.
// sut may be nil to walk the model alone. It closes sut if it can be closed.
func Run[S, A any](m Model[S, A], sut Sut[S, A], o Options) Result[S, A] {
	if c, ok := sut.(io.Closer); ok {
		defer c.Close()
	}
	switch {
	case o.Replay != "":
		return Replay(m, sut, o.Replay)
	case o.Walks > 0:
		return Sample(m, sut, o)
	}
	return walk(m, sut, o)
}

// Check is a whole test: it runs, logs what was covered, and fails the test
// with the path when something is wrong.
func Check[S, A any](t T, m Model[S, A], sut Sut[S, A], o Options) Result[S, A] {
	t.Helper()
	r := Run(m, sut, o)
	t.Logf("%v", r)
	if r.Failure != nil {
		t.Fatalf("%v", r.Failure)
	}
	return r
}

// Breaks takes a deliberately wrong version (a wrong Sut, or a wrong model with
// a nil Sut) and fails the test unless the walk catches it. A wrong version
// that only errors or cannot start does not count as caught.
func Breaks[S, A any](t T, m Model[S, A], wrong Sut[S, A], o Options) Result[S, A] {
	t.Helper()
	r := Run(m, wrong, o)
	switch {
	case r.Failure == nil:
		t.Errorf("the wrong version was NOT caught: %v", r)
	case r.Failure.Kind == Broke || r.Failure.Kind == Differs || r.Failure.Kind == Stuck:
		t.Logf("caught in %d steps: %s", len(r.Failure.Path), r.Failure.Rule)
	default:
		t.Errorf("the wrong version was not really checked: %v", r.Failure)
	}
	return r
}
