//go:build nativets && cgo

package code

import (
	"context"
	"fmt"
	"os"

	"github.com/muthuishere/ctx-optimize/internal/extract/code/nativets"
)

const nativeEngine = true

// NewEngine parses the embedded languages with the linked C parsers. Grammar
// packs still go through NewEngineFromBytes, which is wazero.
func NewEngine(context.Context) (*Engine, error) {
	if os.Getenv("CTX_TS_TRACE") == "1" {
		fmt.Fprintln(os.Stderr, "ctx-optimize: parser engine: native")
	}
	return &Engine{native: nativeParsers{}}, nil
}

type nativeParsers struct{}

func (nativeParsers) Symbols(langID int) ([]string, error) { return nativets.Symbols(langID) }

func (nativeParsers) Parse(langID int, src []byte) (nodes []RawNode, err error) {
	err = nativets.Parse(langID, src, func(r []uint32) {
		nodes = make([]RawNode, len(r)/6)
		for k := range nodes {
			w := r[k*6 : k*6+6]
			nodes[k] = RawNode{Symbol: w[0], Start: w[1], End: w[2], StartRow: w[3], EndRow: w[4], Depth: w[5] >> 1, Named: w[5]&1 == 1}
		}
	})
	return nodes, err
}
