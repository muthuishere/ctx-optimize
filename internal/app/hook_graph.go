package app

import (
	"encoding/json"
	"io"
	"os"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/store"
	"github.com/muthuishere/ctx-optimize/internal/switches"
)

// payloadCwd reads the host's hook payload from stdin and returns its "cwd".
// It reads only a piped stdin (never a terminal) and gives up after a short
// wait, so a hook run by something that leaves stdin open can never hang a prompt.
func payloadCwd(stdin io.Reader) string {
	if stdin == nil {
		return ""
	}
	if f, ok := stdin.(*os.File); ok {
		if st, err := f.Stat(); err != nil || st.Mode()&os.ModeCharDevice != 0 {
			return ""
		}
	}
	type res struct{ cwd string }
	ch := make(chan res, 1)
	go func() {
		b, _ := io.ReadAll(io.LimitReader(stdin, 1<<20))
		var p struct {
			Cwd string `json:"cwd"`
		}
		_ = json.Unmarshal(b, &p)
		ch <- res{p.Cwd}
	}()
	select {
	case r := <-ch:
		return r.cwd
	case <-time.After(400 * time.Millisecond):
		return ""
	}
}

// graphHookGate resolves the graph-injection switch for a user-prompt or
// session-start hook from the PAYLOAD's cwd (not the process's), and returns the
// args pointing the scope walk at that directory. on=false means stay silent
// (ADR 2026-12-06-config-scope, 8). An unreadable store root leaves the default (on).
func graphHookGate(args []string, stdin io.Reader) ([]string, bool) {
	f := parseFlags(args)
	dir := f.strs["path"]
	if dir == "" {
		if cwd := payloadCwd(stdin); cwd != "" {
			dir = cwd
			args = append(append([]string{}, args...), "--path", cwd)
		}
	}
	if dir == "" {
		dir, _ = os.Getwd()
	}
	root, err := store.Root(f.strs["store"])
	if err != nil {
		return args, true
	}
	return args, switches.Enabled(root, dir, switches.GraphInjection)
}
