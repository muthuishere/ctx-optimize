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
	return RunCompanionVerb(ctx, "model", storeRoot, args, stdin, stdout, stderr)
}

// RunCompanionVerb is RunCompanion for another verb of the companion
// (`delegate`, ADR 43). Same rules: argv carries words and paths only.
func RunCompanionVerb(ctx context.Context, verb, storeRoot string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	bin, err := sources.CompanionPath()
	if err != nil {
		return fmt.Errorf("model calls need the %s companion: %w", sources.CompanionName, err)
	}
	argv := append([]string{verb}, args...)
	argv = append(argv, "--store", storeRoot)
	cmd := exec.CommandContext(ctx, bin, argv...)
	cmd.Env = os.Environ()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	if err := cmd.Run(); err != nil {
		// The child already printed its (scrubbed) reason on stderr.
		return fmt.Errorf("%s failed", verb)
	}
	return nil
}
