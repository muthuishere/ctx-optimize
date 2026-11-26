package app

import (
	"context"
	"fmt"
	"io"

	"github.com/muthuishere/ctx-optimize/internal/model"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// cmdModel is the thin, user-invoked surface of the optional model
// foundation (ADR 41). `status` is local and free: it reads the global
// config and never resolves a credential or dials. `test` makes ONE real
// call through the companion (the only binary that links ToolNexus) and is
// the only way anything here reaches the network. No other verb calls a
// model; a model failure is an error of this verb alone.
func cmdModel(args []string, stdout, stderr io.Writer) error {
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
		return fmt.Errorf("usage: ctx-optimize model <status | test decision|completion>")
	}
	switch f.args[0] {
	case "status":
		model.Status(stdout, root, cfg)
		return nil
	case "test":
		if len(f.args) != 2 || (f.args[1] != "decision" && f.args[1] != "completion") {
			return fmt.Errorf("usage: ctx-optimize model test decision|completion")
		}
		configured := cfg.Decision != nil
		if f.args[1] == "completion" {
			configured = cfg.Completion != nil
		}
		if !configured {
			return fmt.Errorf("%s is not configured in %s (see config.example.yaml); nothing was called", f.args[1], model.Path(root))
		}
		return model.RunCompanion(context.Background(), root, []string{"test", f.args[1]}, nil, stdout, stderr)
	}
	return fmt.Errorf("unknown model command %q — usage: ctx-optimize model <status | test decision|completion>", f.args[0])
}
