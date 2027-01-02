package littlemodel_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	lm "github.com/muthuishere/littlemodel"
)

// word types letters; the rule breaks once "x" has come before "y".
func word() lm.Model[string, string] {
	return lm.Model[string, string]{
		Init: []string{"", "-"},
		Actions: func(string) []string {
			return []string{"a", "b", "c", "d", "x", "y"}
		},
		Step: func(s, a string) (string, bool) { return s + a, len(s) < 60 },
		Check: func(_, _, after string) string {
			if i := strings.IndexByte(after, 'x'); i >= 0 && strings.ContainsRune(after[i:], 'y') {
				return "x then y"
			}
			return ""
		},
	}
}

func TestSampleShrinksAndReplays(t *testing.T) {
	o := lm.Options{Walks: 200, Length: 40, Seed: 7}
	r := lm.Sample(word(), nil, o)
	if r.Failure == nil || !slices.Equal(r.Failure.Path, []string{"x", "y"}) {
		t.Fatal(r, r.Failure)
	}
	again := lm.Sample(word(), nil, o)
	if again.Failure.Replay != r.Failure.Replay || again.Steps != r.Steps || again.Walks != r.Walks {
		t.Fatal("the same seed walked differently", r, again)
	}
	back := lm.Replay(word(), nil, r.Failure.Replay)
	if back.Failure == nil || back.Failure.String() != r.Failure.String() {
		t.Fatal(back, back.Failure)
	}
	if got := lm.Run(word(), nil, lm.Options{Replay: r.Failure.Replay}); got.Failure == nil {
		t.Fatal(got)
	}
}

func TestSeedsAreTheSameEverywhere(t *testing.T) {
	m := word()
	m.Check = nil
	r := lm.Sample(m, nil, lm.Options{Walks: 5, Length: 4, Seed: 1})
	t.Logf("MODEL sampled words: %v", r)
	var typed []string
	m.Check = func(_, _, after string) string { typed = append(typed, after); return "" }
	lm.Sample(m, nil, lm.Options{Walks: 2, Length: 4, Seed: 1})
	// pinned: a change here changes what every printed seed means
	if got := fmt.Sprint(typed); got != pinned {
		t.Fatal(got)
	}
	if other := lm.Sample(m, nil, lm.Options{Walks: 2, Length: 4, Seed: 2}); other.Outcome != lm.Sampled {
		t.Fatal(other)
	}
}

func TestSampleTheRealThing(t *testing.T) {
	// the real counter loses every fifth step
	m := counter(1000)
	real := lm.Func(func(n int, a string) (int, error) {
		if a == "reset" {
			return 0, nil
		}
		if n == 4 {
			return 4, nil
		}
		return n + 1, nil
	})
	r := lm.Sample(m, real, lm.Options{Walks: 50, Length: 60})
	if r.Failure == nil || r.Failure.Kind != lm.Differs || len(r.Failure.Path) != 5 {
		t.Fatal(r, r.Failure)
	}
	if back := lm.Replay(m, real, r.Failure.Replay); back.Failure == nil {
		t.Fatal(back)
	}
	if ok := lm.Replay(m, real, "0:0.0"); ok.Failure != nil || ok.Outcome != lm.Sampled {
		t.Fatal(ok, ok.Failure)
	}
}

func TestReplayThatDoesNotFit(t *testing.T) {
	for _, path := range []string{"", "9:0", "0:9", "0:1", "x:0", "0:x", "0:-1"} {
		r := lm.Replay(counter(3), nil, path)
		if r.Failure == nil || r.Failure.Kind != lm.Empty {
			t.Fatal(path, r, r.Failure)
		}
	}
}

// fake stands in for *testing.T to read what a helper says.
type fake struct{ errors, fatals, logs string }

func (f *fake) Helper()                   {}
func (f *fake) Logf(s string, a ...any)   { f.logs += fmt.Sprintf(s, a...) }
func (f *fake) Errorf(s string, a ...any) { f.errors += fmt.Sprintf(s, a...) }
func (f *fake) Fatalf(s string, a ...any) { f.fatals += fmt.Sprintf(s, a...) }

func TestHelpers(t *testing.T) {
	var f fake
	lm.Check(&f, lockModel(false), nil, lm.Options{})
	if !strings.Contains(f.fatals, "two holders") || !strings.Contains(f.fatals, "Replay:") {
		t.Fatal(f.fatals)
	}
	f = fake{}
	lm.Check(&f, lockModel(true), nil, lm.Options{})
	if f.fatals+f.errors != "" || !strings.Contains(f.logs, "every state") {
		t.Fatal(f)
	}
	f = fake{}
	lm.Breaks(&f, lockModel(false), nil, lm.Options{})
	if f.errors != "" || !strings.Contains(f.logs, "caught in 4 steps") {
		t.Fatal(f)
	}
	f = fake{}
	lm.Breaks(&f, lockModel(true), nil, lm.Options{})
	if !strings.Contains(f.errors, "NOT caught") {
		t.Fatal(f)
	}
	// a wrong version that cannot run proves nothing
	f = fake{}
	lm.Breaks(&f, counter(3), &lm.Program[int, string]{Args: []string{"no-such-program-here"}}, lm.Options{})
	if !strings.Contains(f.errors, "not really checked") {
		t.Fatal(f)
	}
}

const pinned = "[-b -ba -bay -bayd b bc bcb bcba]"
