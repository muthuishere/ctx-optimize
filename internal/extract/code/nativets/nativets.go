//go:build nativets && cgo

// Package nativets links the shipped tree-sitter C parsers straight into the
// binary (ADR 2027-01-02-native-parsers). The sources are not committed: run
// scripts/native/fetch.sh first. Builds need -fsigned-char in CGO_CFLAGS.
package nativets

/*
#cgo CFLAGS: -std=c11 -D_DEFAULT_SOURCE -D_DARWIN_C_SOURCE
#cgo CFLAGS: -I${SRCDIR}/_src
#cgo CFLAGS: -I${SRCDIR}/_src/tree-sitter/lib/include
#cgo CFLAGS: -I${SRCDIR}/_src/tree-sitter/lib/src
#cgo CFLAGS: -I${SRCDIR}/_src/tree-sitter-typescript/typescript/src
#cgo !windows LDFLAGS: -lpthread
#include <stdint.h>
#include <stdlib.h>
uint32_t co_symbol_count(int lang);
const char *co_symbol_name(int lang, uint32_t i);
void co_init(void);
int co_parse(int lang, const char *src, uint32_t len, size_t limit, size_t big, uint32_t **out, uint32_t *count, size_t *peak);
void co_release(void *keep);
long long co_live_blocks(void);
int co_turn_free(void);
void co_fail_at(long long n);
void co_hold_turn(void);
void co_drop_turn(void);
*/
import "C"

import (
	"errors"
	"fmt"
	"unsafe"
)

func init() { C.co_init() }

// ErrOverLimit is a parse abandoned because it needed more than its limit.
var ErrOverLimit = errors.New("parse over its memory limit")

// Symbols returns the language's symbol-name table (index = symbol id).
func Symbols(lang int) ([]string, error) {
	n := C.co_symbol_count(C.int(lang))
	if n == 0 {
		return nil, fmt.Errorf("co_symbols(%d) rc=-1", lang)
	}
	names := make([]string, n)
	for i := range names {
		names[i] = C.GoString(C.co_symbol_name(C.int(lang), C.uint32_t(i)))
	}
	return names, nil
}

// Parse hands use the preorder dump of src: six words per node, as the wasm
// shim writes them. The slice is C memory and dies when use returns.
//
// The parse holds at most limit bytes of C memory, the dump included, and grows
// past big only while no other parse in the process does. peak is the most it
// held. The whole of that runs in one C call, so on one thread.
func Parse(lang int, src []byte, limit, big int, use func(records []uint32)) (peak int, err error) {
	var out *C.uint32_t
	var count C.uint32_t
	var most C.size_t
	rc := C.co_parse(C.int(lang), (*C.char)(unsafe.Pointer(unsafe.SliceData(src))), C.uint32_t(len(src)),
		C.size_t(limit), C.size_t(big), &out, &count, &most)
	switch rc {
	case 0:
	case -4:
		return int(most), ErrOverLimit
	default:
		return int(most), fmt.Errorf("co_parse rc=%d", rc)
	}
	defer C.co_release(unsafe.Pointer(out))
	use(unsafe.Slice((*uint32)(unsafe.Pointer(out)), int(count)*6))
	return int(most), nil
}

// LiveBlocks, TurnFree and FailAt are for the tests of the ceiling: the C
// blocks not yet freed, whether the one-big-parse turn is free, and a forced
// abandon at the nth allocation of every parse (0 = off).
func LiveBlocks() int { return int(C.co_live_blocks()) }

func TurnFree() bool { return C.co_turn_free() != 0 }

func FailAt(n int) { C.co_fail_at(C.longlong(n)) }

// HoldTurn takes the turn as a big parse would, until the returned release
// runs. Both must run on the same locked thread.
func HoldTurn() (release func()) {
	C.co_hold_turn()
	return func() { C.co_drop_turn() }
}
