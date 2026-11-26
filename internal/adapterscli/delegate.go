package adapterscli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"

	"github.com/muthuishere/ctx-optimize/internal/delegate"
	"github.com/muthuishere/ctx-optimize/internal/model"
	"github.com/muthuishere/ctx-optimize/internal/sources"
)

// cmdDelegate is the ToolNexus-linked half of `delegate` (ADR 43). It resolves
// the credential reference, THEN clears the process environment, then runs the
// bounded loop and prints one JSON status object. The key is never on argv or
// in the output.
func cmdDelegate(args []string, stdout io.Writer) error {
	kv := map[string]string{}
	var rest []string
	for i := 0; i < len(args); i++ {
		if len(args[i]) > 2 && args[i][:2] == "--" && i+1 < len(args) {
			kv[args[i][2:]] = args[i+1]
			i++
			continue
		}
		rest = append(rest, args[i])
	}
	if kv["store"] == "" || len(rest) == 0 {
		return fmt.Errorf("usage: %s delegate <run|cancel> --store DIR", sources.CompanionName)
	}
	stateDir := filepath.Join(kv["store"], "delegate")
	switch rest[0] {
	case "cancel":
		if len(rest) != 2 {
			return fmt.Errorf("usage: delegate cancel SESSION")
		}
		return delegate.Cancel(stateDir, rest[1])
	case "run":
		// Checked BEFORE ScrubEnv (which clears the variable): the companion can
		// be invoked directly by a process inside a worker.
		if os.Getenv(delegate.DepthEnv) != "" {
			return fmt.Errorf("delegation does not recurse: already inside a delegated worker")
		}
		cfg, err := model.Load(kv["store"])
		if err != nil {
			return err
		}
		if cfg.Worker == nil {
			return fmt.Errorf("worker is not configured; nothing was called")
		}
		task, err := os.ReadFile(kv["task-file"])
		if err != nil {
			return fmt.Errorf("task file: %w", err)
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		secret, err := model.ResolveSecret(ctx, &cfg.Worker.Section)
		if err != nil {
			return err
		}
		delegate.ScrubEnv() // after the credential is resolved, before any tool can run
		num := func(k string) int { n, _ := strconv.Atoi(kv[k]); return n }
		st, err := delegate.Run(ctx, cfg.Worker, secret, delegate.Options{
			Task: string(task), Workspace: kv["workspace"], Resume: kv["resume"], StateDir: stateDir,
			MaxTurns: num("max-turns"), RunSeconds: num("run-seconds"), RunTokens: num("run-tokens"),
		})
		if err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(st)
	}
	return fmt.Errorf("unknown delegate command %q", rest[0])
}
