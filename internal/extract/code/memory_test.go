package code

import (
	"runtime"
	"testing"
)

// The pool is the memory bill, so a many-core host must not set its size.
func TestWorkerPoolIsCappedOnManyCores(t *testing.T) {
	prev := runtime.GOMAXPROCS(64)
	defer runtime.GOMAXPROCS(prev)
	got := reserveWorkers(1000)
	defer releaseWorkers(got)
	if got > maxWorkers {
		t.Fatalf("reserved %d workers, cap is %d", got, maxWorkers)
	}
}
