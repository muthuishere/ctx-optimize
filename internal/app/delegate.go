package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/compress"
	"github.com/muthuishere/ctx-optimize/internal/delegatehost"
	"github.com/muthuishere/ctx-optimize/internal/model"
	"github.com/muthuishere/ctx-optimize/internal/store"
	"github.com/muthuishere/ctx-optimize/internal/switches"
	"github.com/muthuishere/ctx-optimize/internal/verify"
)

// delegateDepthEnv marks a process already inside a delegated worker (same
// name as internal/delegate.DepthEnv; the main binary must not import that
// package, it links ToolNexus).
const delegateDepthEnv = "CTX_OPTIMIZE_DELEGATE_DEPTH"

const delegateUsage = "usage: ctx-optimize delegate <status | run --task-file FILE [--workspace DIR] [--resume ID] [--max-turns N] [--run-seconds N] [--run-tokens N] | cancel ID | verify --workspace DIR --baseline DIR --criteria FILE [--expect-hash H] | snapshot --workspace DIR>"

// cmdDelegate is the user-invoked surface of the bounded worker loop (ADR 43,
// issue #31). `status` is local and free. `run` and `cancel` go through the
// companion (the only binary that links ToolNexus). Nothing here runs
// automatically, nothing has a default model, and a delegated worker can never
// delegate again.
func cmdDelegate(args []string, stdout, stderr io.Writer) error {
	f := parseFlags(args)
	// Host-native delegation routing (ADR 2026-12-05): explicit per host (e.g. `delegate claude ...`, `delegate hosts`).
	if len(f.args) > 0 && (f.args[0] == "hosts" || delegatehost.IsKnownHost(f.args[0])) {
		return cmdDelegateHost(args, stdout, stderr)
	}
	// verify and snapshot are local, model-free and need no config.
	if len(f.args) > 0 && (f.args[0] == "verify" || f.args[0] == "snapshot") {
		return cmdDelegateVerify(f, stdout)
	}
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
	cwd, _ := os.Getwd()
	off := switches.Load(root, cwd).Effective(switches.OutputDelegation)
	switch f.args[0] {
	case "status":
		if !off.On {
			fmt.Fprintf(stdout, "%s — nothing will run\n", off.OffMessage("delegation"))
			return nil
		}
		if cfg.Worker == nil {
			fmt.Fprintf(stdout, "worker: not configured (%s) — delegation is off; nothing will run\n", model.Path(root))
			return nil
		}
		model.Status(stdout, root, &model.Config{Worker: cfg.Worker})
		return nil
	case "run":
		if !off.On { // refuse before any config check or dial
			return fmt.Errorf("%s", off.OffMessage("delegate run"))
		}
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
		var buf bytes.Buffer
		if err := model.RunCompanionVerb(context.Background(), "delegate", root, a, nil, &buf, stderr); err != nil {
			return err
		}
		opts, keep := compressOptions(f, root)
		_, err = io.WriteString(stdout, compressDelegateStatus(root, buf.String(), opts, keep))
		return err
	case "cancel":
		if len(f.args) != 2 {
			return fmt.Errorf("usage: ctx-optimize delegate cancel SESSION")
		}
		return model.RunCompanionVerb(context.Background(), "delegate", root, []string{"cancel", f.args[1]}, nil, stdout, stderr)
	}
	return fmt.Errorf("unknown delegate command %q — %s", f.args[0], delegateUsage)
}

// compressDelegateStatus keeps the run's JSON status intact (state, session,
// paths, commands) and swaps only a large worker "text" for the recoverable
// preview, recording where the original lives in "text_artifact". Any
// surprise returns the companion's output unchanged.
func compressDelegateStatus(root, raw string, o compress.Options, keep int) string {
	var m map[string]any
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber() // keep large integers exact
	if dec.Decode(&m) != nil {
		return raw
	}
	t, ok := m["text"].(string)
	if !ok {
		return raw
	}
	out, changed, artifact := compress.Process(root, compress.Input{Text: t}, o, keep)
	if !changed {
		return raw
	}
	m["text"] = out
	m["text_artifact"] = artifact
	b, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return string(b) + "\n"
}

// cmdDelegateVerify is the parent's independent check (issue #32, ADR 44):
// it runs the project's tests itself and prints one JSON verdict. Exit status
// is 0 only for "verified"; incomplete, blocked and unknown are errors.
func cmdDelegateVerify(f *flags, stdout io.Writer) error {
	ws := f.strs["workspace"]
	if ws == "" {
		ws = "."
	}
	if f.args[0] == "snapshot" {
		h, err := verify.Snapshot(ws)
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, h)
		return nil
	}
	if f.strs["baseline"] == "" || f.strs["criteria"] == "" {
		return fmt.Errorf("%s", delegateUsage)
	}
	var v verify.Verdict
	if c, err := verify.LoadCriteria(f.strs["criteria"]); err != nil {
		v = verify.Verdict{State: verify.Unknown, Reasons: []string{"criteria unreadable: " + err.Error()}}
	} else {
		v = verify.Run(context.Background(), ws, f.strs["baseline"], c, verify.Options{ExpectHash: f.strs["expect-hash"]})
	}
	b, _ := json.Marshal(v)
	fmt.Fprintln(stdout, string(b))
	if v.State != verify.Verified {
		return fmt.Errorf("verification: %s", v.State)
	}
	return nil
}
