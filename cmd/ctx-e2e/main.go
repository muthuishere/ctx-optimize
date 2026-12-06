// Command ctx-e2e runs a real coding-agent CLI against a local fake model and asserts on what it
// did. It is a SEPARATE binary from ctx-optimize: the engine (internal/e2e) is not linked into the
// main binary. Real-host runs belong in the klark session ctx-optimize0test.
package main

import (
	"os"

	"github.com/muthuishere/ctx-optimize/internal/ctxe2e"
	"github.com/muthuishere/ctx-optimize/internal/e2e/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr, ctxe2e.Extra()))
}
