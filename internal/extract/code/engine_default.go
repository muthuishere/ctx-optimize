//go:build !(nativets && cgo)

package code

import "context"

const nativeEngine = false

// NewEngine hosts the embedded grammar bundle.
func NewEngine(ctx context.Context) (*Engine, error) {
	return NewEngineFromBytes(ctx, wasmModule)
}
