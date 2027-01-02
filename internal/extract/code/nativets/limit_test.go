//go:build nativets && cgo

package nativets

import (
	"errors"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The ids of langs-embedded.c.
const (
	python = 1
	cpp    = 7
	sql    = 11
)

// Each of these makes its scanner allocate.
var scanned = map[int]string{
	python: "def f():\n    if x:\n        return f'{a!r:>{w}}' + \"\"\"\n  {b}\n  \"\"\"\n    y = (1,\n         2)\n" + strings.Repeat("class C:\n    def g(self):\n        pass\n", 20),
	sql:    "CREATE FUNCTION f() RETURNS int AS $body$ SELECT 1 $body$ LANGUAGE sql;\n" + strings.Repeat("SELECT a, $x$q$x$ FROM t WHERE b IN (SELECT c FROM d);\n", 20),
	cpp:    "auto s = R\"tag(x)tag\"; template<class T> struct A { A<A<A<T>>> x; };\n" + strings.Repeat("int f(int a) { return a < 1 ? f(a) : 0; }\n", 20),
}

func dump(lang int, src string, limit, big int) (words []uint32, peak int, err error) {
	peak, err = Parse(lang, []byte(src), limit, big, func(r []uint32) { words = slices.Clone(r) })
	return words, peak, err
}

// clean fails unless nothing of any parse is left.
func clean(t *testing.T, when string) {
	t.Helper()
	if n := LiveBlocks(); n != 0 {
		t.Fatalf("%s: %d blocks still allocated", when, n)
	}
	if !TurnFree() {
		t.Fatalf("%s: the turn is still taken", when)
	}
}

// The jump from every allocation a parse makes: tree-sitter's, the scanners'
// and the record buffer's. big is 1, so each of them also holds the turn.
func TestAbandonAtEveryAllocation(t *testing.T) {
	defer FailAt(0)
	for lang, src := range scanned {
		FailAt(0)
		want, _, err := dump(lang, src, 1<<30, 1)
		if err != nil {
			t.Fatal(err)
		}
		n := 1
		for ; ; n++ {
			FailAt(n)
			got, _, err := dump(lang, src, 1<<30, 1)
			if err == nil {
				if !slices.Equal(got, want) {
					t.Fatalf("lang %d: a different tree after %d abandoned parses", lang, n-1)
				}
				break
			}
			if !errors.Is(err, ErrOverLimit) {
				t.Fatalf("lang %d, allocation %d: %v", lang, n, err)
			}
			clean(t, "lang "+strconv.Itoa(lang)+", allocation "+strconv.Itoa(n))
		}
		if n < 20 {
			t.Fatalf("lang %d: only %d allocations, the sweep proves little", lang, n)
		}
		t.Logf("lang %d: abandoned at each of %d allocations", lang, n-1)
	}
}

func TestTenThousandAbandonedParses(t *testing.T) {
	src := strings.Repeat(scanned[cpp], 10)
	_, whole, err := dump(cpp, src, 1<<30, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	var before int
	for i := range 10_000 {
		// Limits from next to nothing up to just short of enough.
		limit := 1 + i%100*(whole/128)
		peak, err := Parse(cpp, []byte(src), limit, 32<<10, func([]uint32) {})
		if !errors.Is(err, ErrOverLimit) || peak > limit {
			t.Fatalf("limit %d: peak %d, %v", limit, peak, err)
		}
		if i == 999 {
			before = residentMB()
		}
	}
	clean(t, "after 10000 abandoned parses")
	// A leak the counter cannot see (memory not taken through the counter)
	// would show here; 0 where the resident size cannot be read.
	if after := residentMB(); after-before > 64 {
		t.Fatalf("resident memory grew from %d to %d MB", before, after)
	}
}

// Many threads at once, most parses past the turn's threshold, some abandoned:
// it ends (no deadlock), and nothing is left.
func TestParsesInParallel(t *testing.T) {
	var wg sync.WaitGroup
	for w := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 300 {
				lang := []int{python, sql, cpp}[(w+i)%3]
				limit := 1 << 30
				if i%4 == 0 {
					limit = 20_000 + i*100
				}
				if _, _, err := dump(lang, scanned[lang], limit, 16<<10); err != nil && (limit == 1<<30 || !errors.Is(err, ErrOverLimit)) {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	clean(t, "after parallel parses")
}

// While one parse has the turn, a small one runs and a big one waits.
func TestOneBigParseAtATime(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	release := HoldTurn()
	if _, _, err := dump(cpp, "int x;\n", 1<<30, 1<<20); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := dump(cpp, scanned[cpp], 1<<30, 1<<10)
		done <- err
	}()
	select {
	case err := <-done:
		t.Errorf("a big parse did not wait for the turn (%v)", err)
	case <-time.After(300 * time.Millisecond):
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	clean(t, "after waiting")
}
