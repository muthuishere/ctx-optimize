//go:build nativets && cgo

// Package nativets links the shipped tree-sitter C parsers straight into the
// binary. The sources are not committed: run spikes/blood/fetch.sh first.
// Experiment (issue #57), see spikes/native-go/README.md.
package nativets

/*
#cgo CFLAGS: -std=c11 -D_DEFAULT_SOURCE -D_DARWIN_C_SOURCE
// char is signed in wasm and unsigned on arm64 Linux.
#cgo CFLAGS: -fsigned-char
#cgo CFLAGS: -I${SRCDIR}/../../../../spikes/blood/app/vendor
#cgo CFLAGS: -I${SRCDIR}/../../../../spikes/blood/app/vendor/tree-sitter/lib/include
#cgo CFLAGS: -I${SRCDIR}/../../../../spikes/blood/app/vendor/tree-sitter/lib/src
#cgo CFLAGS: -I${SRCDIR}/../../../../spikes/blood/app/vendor/tree-sitter-typescript/typescript/src
#include <stdint.h>
#include <stdlib.h>
uint32_t co_symbol_count(int lang);
const char *co_symbol_name(int lang, uint32_t i);
int co_parse(int lang, const char *src, uint32_t len, uint32_t **out, uint32_t *count);
void co_use_cache(void);
*/
import "C"

import (
	"fmt"
	"os"
	"unsafe"
)

func init() {
	if os.Getenv("CTX_TS_ALLOC_CACHE") == "1" {
		C.co_use_cache()
	}
}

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
func Parse(lang int, src []byte, use func(records []uint32)) error {
	var out *C.uint32_t
	var count C.uint32_t
	rc := C.co_parse(C.int(lang), (*C.char)(unsafe.Pointer(unsafe.SliceData(src))), C.uint32_t(len(src)), &out, &count)
	if rc != 0 {
		return fmt.Errorf("co_parse rc=%d", rc)
	}
	defer C.free(unsafe.Pointer(out))
	use(unsafe.Slice((*uint32)(unsafe.Pointer(out)), int(count)*6))
	return nil
}
