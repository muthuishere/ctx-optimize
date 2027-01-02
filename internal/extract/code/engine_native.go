//go:build nativets && cgo

package code

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/muthuishere/ctx-optimize/internal/extract/code/nativets"
)

const nativeEngine = true

// NewEngine parses the embedded languages with the linked C parsers. Grammar
// packs still go through NewEngineFromBytes, which is wazero.
func NewEngine(context.Context) (*Engine, error) {
	if os.Getenv("CTX_TS_TRACE") == "1" {
		fmt.Fprintln(os.Stderr, "ctx-optimize: parser engine: native")
	}
	mb, err := parseLimitMB(totalMemory())
	if err != nil {
		return nil, err
	}
	return &Engine{native: nativeParsers{limitMB: mb}}, nil
}

// bigParse is the memory past which a parse waits its turn: one big file at a
// time, so the worst case is one limit plus this per other worker.
const bigParse = 64 << 20

type nativeParsers struct{ limitMB int }

func engineSignature() (string, error) {
	mb, err := parseLimitMB(totalMemory())
	if err != nil {
		return "", err
	}
	return "native " + strconv.Itoa(mb), nil
}

func (nativeParsers) Symbols(langID int) ([]string, error) { return nativets.Symbols(langID) }

func (p nativeParsers) Parse(langID int, src []byte) (nodes []RawNode, err error) {
	_, err = nativets.Parse(langID, src, p.limitMB<<20, bigParse, func(r []uint32) {
		nodes = make([]RawNode, len(r)/6)
		for k := range nodes {
			w := r[k*6 : k*6+6]
			nodes[k] = RawNode{Symbol: w[0], Start: w[1], End: w[2], StartRow: w[3], EndRow: w[4], Depth: w[5] >> 1, Named: w[5]&1 == 1}
		}
	})
	if errors.Is(err, nativets.ErrOverLimit) {
		err = fmt.Errorf("needs more than %d MB to parse", p.limitMB)
	}
	return nodes, err
}
