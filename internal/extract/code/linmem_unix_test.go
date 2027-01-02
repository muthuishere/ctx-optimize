//go:build darwin || linux

package code

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/tetratelabs/wazero/experimental"
)

// Guest mappings are not garbage collected: a gather must unmap every one, or
// a long-lived process (serve, autosync) grows on each re-gather.
func TestExtractFreesEveryGuestMemory(t *testing.T) {
	if nativeEngine {
		t.Skip("no guest memory: the embedded languages do not run in wasm here")
	}
	var made, freed atomic.Int64
	prev := guestMemory
	defer func() { guestMemory = prev }()
	guestMemory = experimental.MemoryAllocatorFunc(func(c, max uint64) experimental.LinearMemory {
		made.Add(1)
		return countedMemory{newGuestMemory(c, max), &freed}
	})
	root := t.TempDir()
	for _, name := range []string{"a.go", "b.go", "c.py"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("package a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Extract(root); err != nil {
		t.Fatal(err)
	}
	if made.Load() == 0 || made.Load() != freed.Load() {
		t.Fatalf("made %d guest memories, freed %d", made.Load(), freed.Load())
	}
}

type countedMemory struct {
	experimental.LinearMemory
	freed *atomic.Int64
}

func (c countedMemory) Free() {
	c.freed.Add(1)
	c.LinearMemory.Free()
}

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
