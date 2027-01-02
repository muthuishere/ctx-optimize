//go:build !(nativets && cgo)

package code

import "context"

const nativeEngine = false

// engineSignature: the wasm engine takes no limit, but a bad one is still
// reported.
func engineSignature() (string, error) {
	_, err := parseLimitMB(0)
	return "", err
}

// NewEngine hosts the embedded grammar bundle.
func NewEngine(ctx context.Context) (*Engine, error) {
	return NewEngineFromBytes(ctx, wasmModule)
}
