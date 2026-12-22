//go:build !darwin && !linux

package code

import "github.com/tetratelabs/wazero/experimental"

// No allocator: wazero's default heap-backed memory (see linmem_unix.go).
var guestMemory experimental.MemoryAllocator
