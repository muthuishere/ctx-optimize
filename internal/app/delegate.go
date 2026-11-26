package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/muthuishere/ctx-optimize/internal/model"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// delegateDepthEnv marks a process already inside a delegated worker (same
// name as internal/delegate.DepthEnv; the main binary must not import that
// package, it links ToolNexus).
const delegateDepthEnv = "CTX_OPTIMIZE_DELEGATE_DEPTH"

const delegateUsage = "usage: ctx-optimize delegate <status | run --task-file FILE [--workspace DIR] [--resume ID] [--max-turns N] [--run-seconds N] [--run-tokens N] | cancel ID>"

// cmdDelegate is the user-invoked surface of the bounded worker loop (ADR 43,
// issue #31). `status` is local and free. `run` and `cancel` go through the
// companion (the only binary that links ToolNexus). Nothing here runs
// automatically, nothing has a default model, and a delegated worker can never
// delegate again.
func cmdDelegate(args []string, stdout, stderr io.Writer) error {
	f := parseFlags(args)
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return err
	}
	cfg, err := model.Load(root)
	if err != nil {
		return err
	}
	if len(f.args) == 0 {
		return fmt.Errorf("%s", delegateUsage)
	}
	switch f.args[0] {
	case "status":
		if cfg.Worker == nil {
			fmt.Fprintf(stdout, "worker: not configured (%s) — delegation is off; nothing will run\n", model.Path(root))
			return nil
		}
		model.Status(stdout, root, &model.Config{Worker: cfg.Worker})
		return nil
	case "run":
		if os.Getenv(delegateDepthEnv) != "" {
			return fmt.Errorf("delegation does not recurse: already inside a delegated worker")
		}
		if cfg.Worker == nil {
			return fmt.Errorf("worker is not configured in %s (see config.example.yaml); nothing was called", model.Path(root))
		}
		tf := f.strs["task-file"]
		if tf == "" {
			return fmt.Errorf("%s", delegateUsage)
		}
		ws := f.strs["workspace"]
		if ws == "" {
			ws = "."
		}
		absWS, err := filepath.Abs(ws)
		if err != nil {
			return err
		}
		absTF, err := filepath.Abs(tf)
		if err != nil {
			return err
		}
		a := []string{"run", "--task-file", absTF, "--workspace", absWS}
		for _, k := range []string{"resume", "max-turns", "run-seconds", "run-tokens"} {
			if v := f.strs[k]; v != "" {
				a = append(a, "--"+k, v)
			}
		}
		return model.RunCompanionVerb(context.Background(), "delegate", root, a, nil, stdout, stderr)
	case "cancel":
		if len(f.args) != 2 {
			return fmt.Errorf("usage: ctx-optimize delegate cancel SESSION")
		}
		return model.RunCompanionVerb(context.Background(), "delegate", root, []string{"cancel", f.args[1]}, nil, stdout, stderr)
	}
	return fmt.Errorf("unknown delegate command %q — %s", f.args[0], delegateUsage)
}
