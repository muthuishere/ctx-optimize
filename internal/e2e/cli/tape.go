package cli

import (
	"fmt"
	"io"
	"os"

	"github.com/muthuishere/ctx-optimize/internal/e2e/tape"
)

func cmdTape(args []string, stdout, stderr io.Writer) int {
	if len(args) != 2 || args[0] != "check" {
		fmt.Fprintln(stderr, "usage: tape check FILE")
		return 2
	}
	b, err := os.ReadFile(args[1])
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	t, err := tape.Read(bytesReader(b))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if tape.HasCredential(string(b)) {
		fmt.Fprintln(stderr, "tape holds a credential-shaped string")
		return 1
	}
	chunks := 0
	for _, e := range t.Exchanges {
		chunks += len(e.Chunks)
	}
	fmt.Fprintf(stdout, "ok: %s, wire %s, host %s %s, %d exchanges, %d chunks\n", t.Header.Schema, t.Header.Wire, t.Header.Host, t.Header.HostVersion, len(t.Exchanges), chunks)
	return 0
}
