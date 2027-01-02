//go:build nativets && cgo

package code

import (
	"os"
	"path"
	"strconv"
	"strings"
)

// totalMemory is the machine's memory, or the container's limit when that is
// less; 0 when neither can be read. Never free memory.
func totalMemory() uint64 { return totalMemoryUnder("/") }

func totalMemoryUnder(root string) uint64 {
	var total uint64
	least := func(n uint64) {
		if n > 0 && (total == 0 || n < total) {
			total = n
		}
	}
	read := func(p string) string {
		b, _ := os.ReadFile(path.Join(root, p))
		return string(b)
	}
	for _, line := range strings.Split(read("proc/meminfo"), "\n") {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "MemTotal:" {
			kb, _ := strconv.ParseUint(f[1], 10, 64)
			least(kb << 10)
		}
	}
	// A cgroup limit holds for everything under it, so every level up to the
	// mount counts. "max" (v2) does not parse, and v1's "no limit" is huge.
	walk := func(mount, dir, file string) {
		for dir = path.Clean("/" + dir); ; dir = path.Dir(dir) {
			n, err := strconv.ParseUint(strings.TrimSpace(read(path.Join(mount, dir, file))), 10, 64)
			if err == nil {
				least(n)
			}
			if dir == "/" {
				return
			}
		}
	}
	for _, line := range strings.Split(read("proc/self/cgroup"), "\n") {
		// id:controllers:path, with no controllers for v2.
		f := strings.SplitN(line, ":", 3)
		switch {
		case len(f) != 3:
		case f[0] == "0" && f[1] == "":
			walk("sys/fs/cgroup", f[2], "memory.max")
		case strings.Contains(","+f[1]+",", ",memory,"):
			walk("sys/fs/cgroup/memory", f[2], "memory.limit_in_bytes")
		}
	}
	return total
}
