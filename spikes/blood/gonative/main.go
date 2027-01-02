//go:build spike_native

// Go with the parsers linked natively through cgo: how much of the gain is the
// native parsers, and how much is Blood? See README.md to build it.
package main

/*
#cgo LDFLAGS: ${SRCDIR}/libts.a
#include <stdint.h>
#include <stddef.h>
uint64_t spk_parse(uint32_t, const uint8_t *, size_t);
uint64_t spk_len(uint64_t);
void spk_copy(uint64_t, uint8_t *, size_t);
void spk_free(uint64_t);
*/
import "C"

import (
	"bufio"
	"fmt"
	"hash/fnv"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"
)

func line(lang int, path string) string {
	src, err := os.ReadFile(path)
	if err != nil {
		return "unreadable " + path
	}
	if len(src) == 0 {
		return "0 0 " + path
	}
	h := C.spk_parse(C.uint32_t(lang), (*C.uint8_t)(unsafe.Pointer(&src[0])), C.size_t(len(src)))
	d := make([]byte, int(C.spk_len(h)))
	C.spk_copy(h, (*C.uint8_t)(unsafe.Pointer(&d[0])), C.size_t(len(d)))
	C.spk_free(h)
	f := fnv.New64a()
	f.Write(d)
	return fmt.Sprintf("%d %d %s", len(d)/24, f.Sum64(), path)
}

func main() {
	b, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	jobs := strings.Split(strings.TrimSpace(string(b)), "\n")
	out := make([]string, len(jobs))
	workers, _ := strconv.Atoi(os.Getenv("WORKERS"))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range max(workers, 1) {
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < len(jobs); i = int(next.Add(1)) - 1 {
				id, p, _ := strings.Cut(jobs[i], "\t")
				n, _ := strconv.Atoi(id)
				out[i] = line(n, p)
			}
		})
	}
	wg.Wait()
	w := bufio.NewWriter(os.Stdout)
	defer w.Flush()
	for _, l := range out {
		fmt.Fprintln(w, l)
	}
}
