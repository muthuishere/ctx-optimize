//go:build nativets && cgo

package nativets

import (
	"errors"
	"testing"
)

// Arbitrary bytes under a small limit: the parse ends or is abandoned, and
// nothing is left either way.
func FuzzLimit(f *testing.F) {
	for lang, src := range scanned {
		f.Add(byte(lang), uint16(0), []byte(src))
		f.Add(byte(lang), uint16(64), []byte(src))
	}
	f.Fuzz(func(t *testing.T, lang byte, kb uint16, src []byte) {
		if len(src) == 0 || len(src) > 64<<10 {
			return
		}
		limit := 1 + int(kb%2048)<<10
		peak, err := Parse(int(lang)%13, src, limit, 32<<10, func([]uint32) {})
		if err != nil && !errors.Is(err, ErrOverLimit) {
			t.Fatal(err)
		}
		if peak > limit {
			t.Fatalf("limit %d, held %d", limit, peak)
		}
		clean(t, "after a parse")
	})
}
