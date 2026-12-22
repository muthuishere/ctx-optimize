//go:build darwin || linux

package code

import (
	"syscall"

	"github.com/tetratelabs/wazero/experimental"
)

// Guest linear memory lives OUTSIDE the Go heap (ADR
// 2026-12-22-guest-memory-outside-go-heap). wazero's default is one
// make([]byte, 64 MB) per instance: live heap the GC then doubles, and a copy
// on every memory.grow. Here each instance reserves its maximum as address
// space and commits only what the guest asks for; the OS backs a page when the
// guest first touches it, and the base address never moves.
var guestMemory experimental.MemoryAllocator = experimental.MemoryAllocatorFunc(newGuestMemory)

func newGuestMemory(_, max uint64) experimental.LinearMemory {
	region, err := syscall.Mmap(-1, 0, int(max), syscall.PROT_NONE, syscall.MAP_PRIVATE|syscall.MAP_ANON)
	if err != nil {
		return &heapMemory{} // e.g. an address-space ulimit: slower, never wrong
	}
	return &mappedMemory{region: region}
}

type mappedMemory struct {
	region    []byte
	committed uint64
}

func (m *mappedMemory) Reallocate(size uint64) []byte {
	if size > uint64(len(m.region)) {
		return nil
	}
	if size > m.committed {
		if err := syscall.Mprotect(m.region[m.committed:size], syscall.PROT_READ|syscall.PROT_WRITE); err != nil {
			return nil // out of memory: the guest sees a failed memory.grow
		}
		m.committed = size
	}
	return m.region[:size:len(m.region)]
}

func (m *mappedMemory) Free() {
	if m.region != nil {
		_ = syscall.Munmap(m.region)
		m.region, m.committed = nil, 0
	}
}

// heapMemory is the fallback when the reservation is refused.
type heapMemory struct{ buf []byte }

func (h *heapMemory) Reallocate(size uint64) []byte {
	if size > uint64(len(h.buf)) {
		h.buf = append(h.buf, make([]byte, size-uint64(len(h.buf)))...)
	}
	return h.buf[:size]
}

func (h *heapMemory) Free() { h.buf = nil }
