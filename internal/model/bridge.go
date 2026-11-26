package model

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"

	"github.com/muthuishere/ctx-optimize/internal/sources"
)

// RunCompanion execs `ctx-optimize-adapters model <args...> --store <root>`
// (the only binary that links ToolNexus, ADR 41). The child inherits the
// environment; argv carries the store PATH and verb words only — never a
// credential. stdin/stdout/stderr are passed through untouched.
func RunCompanion(ctx context.Context, storeRoot string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	bin, err := sources.CompanionPath()
	if err != nil {
		return fmt.Errorf("model calls need the %s companion: %w", sources.CompanionName, err)
	}
	argv := append([]string{"model"}, args...)
	argv = append(argv, "--store", storeRoot)
	cmd := exec.CommandContext(ctx, bin, argv...)
	cmd.Env = os.Environ()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	if err := cmd.Run(); err != nil {
		// The child already printed its (scrubbed) reason on stderr.
		return fmt.Errorf("model call failed")
	}
	return nil
}
