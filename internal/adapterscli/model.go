package adapterscli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/model"
	"github.com/muthuishere/ctx-optimize/internal/model/call"
	"github.com/muthuishere/ctx-optimize/internal/sources"
)

// cmdModel is the ToolNexus-linked half of the optional model foundation
// (ADR 39). Only the companion links ToolNexus; the main binary execs here.
//
//	model test decision|completion --store DIR   one tiny real call, human output
//	model decide   --store DIR   stdin {"state":..,"questions":[..]} -> JSON answers
//	model complete --store DIR   stdin prompt -> JSON {"text","model"}
//
// Credentials are resolved here from the config's NAME/exec reference; no
// value is ever on argv, stdout, or in an error.
func cmdModel(args []string, stdin io.Reader, stdout io.Writer) error {
	var rest []string
	store := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--store" && i+1 < len(args) {
			store = args[i+1]
			i++
			continue
		}
		rest = append(rest, args[i])
	}
	if store == "" || len(rest) == 0 {
		return fmt.Errorf("usage: %s model <test decision|test completion|decide|complete> --store DIR", sources.CompanionName)
	}
	cfg, err := model.Load(store)
	if err != nil {
		return err
	}
	ctx := context.Background()
	switch rest[0] {
	case "test":
		if len(rest) != 2 {
			return fmt.Errorf("usage: model test decision|completion")
		}
		return modelTest(ctx, cfg, rest[1], stdout)
	case "decide":
		var in struct {
			State     any             `json:"state"`
			Questions []call.Question `json:"questions"`
		}
		if err := json.NewDecoder(stdin).Decode(&in); err != nil {
			return fmt.Errorf("decide: stdin must be JSON {state, questions}")
		}
		ans, err := call.Decide(ctx, cfg.Decision, in.State, in.Questions)
		if err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(ans)
	case "complete":
		b, err := io.ReadAll(io.LimitReader(stdin, 1<<20))
		if err != nil {
			return err
		}
		res, err := call.Complete(ctx, cfg.Completion, string(b))
		if err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(res)
	}
	return fmt.Errorf("unknown model command %q", rest[0])
}

func modelTest(ctx context.Context, cfg *model.Config, which string, stdout io.Writer) error {
	switch which {
	case "decision":
		ans, err := call.Decide(ctx, cfg.Decision, "ctx-optimize connectivity test",
			[]call.Question{{Name: "is_text", Instructions: "Is `state` a non-empty piece of text?"}})
		if err != nil {
			return err
		}
		a := ans[0]
		fmt.Fprintf(stdout, "decision ok: %s = %.3f (%s)\n", a.Name, a.Value, a.Band)
	case "completion":
		res, err := call.Complete(ctx, cfg.Completion, "Reply with the single word: ok")
		if err != nil {
			return err
		}
		t := strings.TrimSpace(res.Text)
		if len(t) > 200 {
			t = t[:200] + "..."
		}
		fmt.Fprintf(stdout, "completion ok: model=%s reply=%q\n", res.Model, t)
	default:
		return fmt.Errorf("model test: want decision or completion, got %q", which)
	}
	return nil
}
