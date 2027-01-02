package littlemodel_test

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	lm "github.com/muthuishere/littlemodel"
)

// counter counts up to top and may start again: a cycle.
func counter(top int) lm.Model[int, string] {
	return lm.Model[int, string]{
		Init:    []int{0},
		Actions: func(int) []string { return []string{"up", "reset"} },
		Step: func(n int, a string) (int, bool) {
			if a == "reset" {
				return 0, n > 0
			}
			return n + 1, n < top
		},
	}
}

func want(t *testing.T, got fmt.Stringer, line string) {
	t.Helper()
	if got.String() != line {
		t.Fatalf("got  %s\nwant %s", got, line)
	}
}

// Two workers take a lock by looking first and then taking it.
type lock struct {
	Held         bool
	Saw, Holding [2]bool
}

type act struct {
	Do     string
	Worker int
}

func lockModel(checkAgain bool) lm.Model[lock, act] {
	return lm.Model[lock, act]{
		Init:    []lock{{}},
		Actions: func(lock) []act { return []act{{"look", 0}, {"look", 1}, {"take", 0}, {"take", 1}} },
		Step: func(s lock, a act) (lock, bool) {
			if s.Holding[a.Worker] {
				return s, false
			}
			if a.Do == "look" {
				s.Saw[a.Worker] = !s.Held
				return s, !s.Held
			}
			if !s.Saw[a.Worker] || checkAgain && s.Held {
				return s, false
			}
			s.Held, s.Holding[a.Worker] = true, true
			return s, true
		},
		Check: func(_ lock, _ act, s lock) string {
			if s.Holding[0] && s.Holding[1] {
				return "two holders"
			}
			return ""
		},
	}
}

func TestShortestFailingPath(t *testing.T) {
	r := lm.Explore(lockModel(false), lm.Options{})
	if r.Outcome != lm.Failed || r.Failure.Rule != "two holders" || r.Failure.Replay != "0:0.1.2.3" {
		t.Fatal(r, r.Failure)
	}
	want(t, r.Failure, `two holders
  start:  {Held:false Saw:[false false] Holding:[false false]}
  step 1: {Do:look Worker:0}
          -> {Held:false Saw:[true false] Holding:[false false]}
  step 2: {Do:look Worker:1}
          -> {Held:false Saw:[true true] Holding:[false false]}
  step 3: {Do:take Worker:0}
          -> {Held:true Saw:[true true] Holding:[true false]}
  step 4: {Do:take Worker:1}
          -> {Held:true Saw:[true true] Holding:[true true]}
  again:  Options{Replay: "0:0.1.2.3"}
`)
	want(t, lm.Explore(lockModel(true), lm.Options{}), "every state within the bound visited: states 8, steps 12, longest path 3")
}

func TestBoundsAndCycles(t *testing.T) {
	want(t, lm.Explore(counter(5), lm.Options{}), "every state within the bound visited: states 6, steps 10, longest path 5")
	// a step back from the last depth is a step that was not walked
	want(t, lm.Explore(counter(5), lm.Options{Depth: 5}), "cut by the bound (paths longer than 5 steps not walked): states 6, steps 9, longest path 5")
	want(t, lm.Explore(counter(5), lm.Options{Depth: 6}), "every state within the bound visited: states 6, steps 10, longest path 5")
	want(t, lm.Explore(counter(5), lm.Options{Depth: 2}), "cut by the bound (paths longer than 2 steps not walked): states 3, steps 3, longest path 2")
	want(t, lm.Explore(counter(5), lm.Options{States: 3}), "cut by the bound (stopped at 3 states): states 3, steps 5, longest path 2")
	want(t, lm.Explore(counter(5), lm.Options{States: 6}), "every state within the bound visited: states 6, steps 10, longest path 5")
	// no bound at all on an endless model still ends
	r := lm.Explore(counter(1<<30), lm.Options{})
	if r.Outcome != lm.Cut || r.States != 1<<20 {
		t.Fatal(r)
	}
}

func TestEmptyModelsFail(t *testing.T) {
	noActions := counter(5)
	noActions.Actions = func(int) []string { return nil }
	for name, m := range map[string]lm.Model[int, string]{"nothing": {}, "no actions": noActions, "no step possible": counter(0)} {
		for _, o := range []lm.Options{{}, {Walks: 3}} {
			if r := lm.Run(m, nil, o); r.Failure == nil || r.Failure.Kind != lm.Empty {
				t.Errorf("%s %+v: %v", name, o, r)
			}
		}
	}
}

func TestReached(t *testing.T) {
	at := func(n int) func(int, string, int) bool {
		return func(_ int, _ string, after int) bool { return after == n }
	}
	m := counter(3)
	m.Reached = map[string]func(int, string, int) bool{"top": at(3), "ten": at(10), "nine": at(9)}
	for _, o := range []lm.Options{{}, {Depth: 2}, {Walks: 5}} {
		r := lm.Run(m, nil, o)
		if r.Failure == nil || r.Failure.Kind != lm.Unreached || !strings.Contains(r.Failure.Rule, "nine, ten") {
			t.Fatal(o, r, r.Failure)
		}
	}
	m.Reached = map[string]func(int, string, int) bool{"top": at(3)}
	if r := lm.Explore(m, lm.Options{}); r.Failure != nil {
		t.Fatal(r.Failure)
	}
	if r := lm.Explore(m, lm.Options{Depth: 2}); r.Failure == nil {
		t.Fatal("top is beyond the bound")
	}
}

func TestCanReach(t *testing.T) {
	// from 0 one may fall into 100, and nothing leaves it
	m := lm.Model[int, string]{
		Init:    []int{0},
		Actions: func(int) []string { return []string{"up", "down", "fall"} },
		Step: func(n int, a string) (int, bool) {
			switch {
			case n == 100:
				return n, false
			case a == "fall":
				return 100, n == 2
			case a == "down":
				return n - 1, n > 0
			}
			return n + 1, n < 3
		},
		CanReach: func(n int) bool { return n == 0 },
	}
	r := lm.Explore(m, lm.Options{})
	if r.Failure == nil || r.Failure.Kind != lm.Stuck || r.Failure.Replay != "0:0.0.2" {
		t.Fatal(r, r.Failure)
	}
	// behind a bound the unwalked steps might lead back
	if r := lm.Explore(counter(5), lm.Options{Depth: 2}); r.Failure != nil {
		t.Fatal(r.Failure)
	}
	c := counter(5)
	c.CanReach = func(n int) bool { return n == 0 }
	for _, o := range []lm.Options{{}, {Depth: 2}, {States: 3}} {
		if r := lm.Explore(c, o); r.Failure != nil {
			t.Fatal(o, r.Failure)
		}
	}
	c.CanReach = func(n int) bool { return n == 4 } // 5 reaches it again through reset
	if r := lm.Explore(c, lm.Options{}); r.Failure != nil {
		t.Fatal(r.Failure)
	}
}

type bag struct{ Items []string }

func bagModel() lm.Model[bag, string] {
	return lm.Model[bag, string]{
		Init:    []bag{{}},
		Actions: func(bag) []string { return []string{"a", "b"} },
		Step: func(s bag, a string) (bag, bool) {
			return bag{append(s.Items[:len(s.Items):len(s.Items)], a)}, len(s.Items) < 2
		},
	}
}

func TestKey(t *testing.T) {
	r := lm.Explore(bagModel(), lm.Options{})
	if r.Failure == nil || !strings.Contains(r.Failure.Rule, "set Model.Key") {
		t.Fatal(r, r.Failure)
	}
	m := bagModel()
	m.Key = func(s bag) any { return strings.Join(s.Items, "") }
	want(t, lm.Explore(m, lm.Options{}), "every state within the bound visited: states 7, steps 6, longest path 2")
	// order does not matter: look-alike states are one
	m.Key = func(s bag) any { return [2]int{strings.Count(strings.Join(s.Items, ""), "a"), len(s.Items)} }
	want(t, lm.Explore(m, lm.Options{}), "every state within the bound visited: states 6, steps 6, longest path 2")
}

func TestConformFunctions(t *testing.T) {
	m := counter(3)
	good := lm.Func(func(n int, a string) (int, error) {
		if a == "reset" {
			return 0, nil
		}
		return n + 1, nil
	})
	want(t, lm.Conform(m, good, lm.Options{}), "every state within the bound visited: states 4, steps 6, longest path 3")
	// wrong only on a step that leads to a state already seen
	forgets := lm.Func(func(n int, a string) (int, error) {
		if a == "reset" {
			return max(0, n-2), nil
		}
		return n + 1, nil
	})
	r := lm.Conform(m, forgets, lm.Options{})
	if r.Failure == nil || r.Failure.Kind != lm.Differs || r.Failure.Replay != "0:0.0.0.1" || r.Failure.Real != 1 {
		t.Fatal(r, r.Failure)
	}
	for name, f := range map[string]func(int, string) (int, error){
		"error": func(int, string) (int, error) { return 0, fmt.Errorf("disk full") },
		"panic": func(int, string) (int, error) { panic("disk full") },
	} {
		r := lm.Conform(m, lm.Func(f), lm.Options{})
		if r.Failure == nil || r.Failure.Kind != lm.Errored || !strings.Contains(r.Failure.Rule, "disk full") {
			t.Fatal(name, r, r.Failure)
		}
	}
}

type fields struct{ N, Twice int }

func TestDifferenceNamesTheField(t *testing.T) {
	m := lm.Model[fields, string]{Init: []fields{{}}, Actions: func(fields) []string { return []string{"up"} },
		Step: func(s fields, _ string) (fields, bool) { return fields{s.N + 1, 2 * (s.N + 1)}, s.N < 2 }}
	r := lm.Conform(m, lm.Func(func(s fields, _ string) (fields, error) { return fields{s.N + 1, 2}, nil }), lm.Options{})
	if r.Failure == nil || !strings.Contains(r.Failure.String(), "field Twice: model 4, real 2") || strings.Contains(r.Failure.String(), "field N:") {
		t.Fatal(r.Failure)
	}
	m.Same = func(model, real fields) bool { return model.N == real.N }
	if r := lm.Conform(m, lm.Func(func(s fields, _ string) (fields, error) { return fields{N: s.N + 1}, nil }), lm.Options{}); r.Failure != nil {
		t.Fatal(r.Failure)
	}
}

// The real thing can be several goroutines: one step lets them all run.
type hits struct{ Total int }

type counterSut struct {
	mu    sync.Mutex
	total int
}

func (c *counterSut) Reset(s hits) error     { c.total = s.Total; return nil }
func (c *counterSut) Observe() (hits, error) { return hits{c.total}, nil }
func (c *counterSut) Apply(workers int) error {
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.mu.Lock()
			defer c.mu.Unlock()
			c.total++
		}()
	}
	wg.Wait()
	return nil
}

func TestConformGoroutines(t *testing.T) {
	m := lm.Model[hits, int]{Init: []hits{{}}, Actions: func(hits) []int { return []int{1, 8} },
		Step: func(s hits, n int) (hits, bool) { return hits{s.Total + n}, s.Total < 20 }}
	lm.Check(t, m, &counterSut{}, lm.Options{Depth: 4})
}
