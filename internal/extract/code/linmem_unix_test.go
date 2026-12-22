//go:build unix

package code

import (
	"context"
	"runtime"
	"testing"
)

// Peak RSS moves with load and GC timing; the Go heap held by live instances
// does not. With wazero's default memory each instance adds its whole 64 MB
// linear memory to the heap, so this fails by an order of magnitude if the
// allocator is ever unwired.
func TestInstanceMemoryStaysOutsideGoHeap(t *testing.T) {
	ctx := context.Background()
	eng, err := NewEngine(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close(ctx)
	heap := func() uint64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	before := heap()
	const n = 4
	for range n {
		inst, err := eng.NewInstance(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer inst.Close(ctx)
	}
	if grew := int64(heap()) - int64(before); grew > 32<<20 {
		t.Fatalf("%d instances added %d MB of Go heap; guest memory must live outside it", n, grew>>20)
	}
}

// The fallback for a refused reservation may move, but must keep the bytes.
func TestHeapMemoryFallbackKeepsBytes(t *testing.T) {
	h := &heapMemory{}
	h.Reallocate(8)[0] = 7
	if b := h.Reallocate(1 << 16); len(b) != 1<<16 || b[0] != 7 {
		t.Fatal("grow lost guest memory")
	}
}

// memory.grow must keep the bytes and the base address.
func TestGuestMemoryGrowsInPlace(t *testing.T) {
	m := newGuestMemory(1<<16, 1<<24)
	defer m.Free()
	a := m.Reallocate(1 << 16)
	a[0], a[len(a)-1] = 7, 9
	b := m.Reallocate(1 << 20)
	b[len(b)-1] = 1
	if len(b) != 1<<20 || &a[0] != &b[0] || b[0] != 7 || b[1<<16-1] != 9 {
		t.Fatal("grow moved or lost guest memory")
	}
	if m.Reallocate(1<<24+1) != nil {
		t.Fatal("grow past max must fail")
	}
}
