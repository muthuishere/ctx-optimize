// Package ctxe2e holds ctx-optimize's own scenarios and setup hooks for the cross-agent e2e engine
// (internal/e2e). It is the ONLY place that knows what ctx-optimize is: the engine never imports it.
package ctxe2e

import (
	"context"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/e2e/cli"
	"github.com/muthuishere/ctx-optimize/internal/e2e/run"
)

//go:embed scenarios/*.json
var scenarioFS embed.FS

// Scenarios is the embedded scenario directory.
func Scenarios() fs.FS {
	sub, _ := fs.Sub(scenarioFS, "scenarios")
	return sub
}

//go:embed contracts/*.json
var contractFS embed.FS

// Contracts is the embedded replay-contract directory.
func Contracts() fs.FS {
	sub, _ := fs.Sub(contractFS, "contracts")
	return sub
}

// Extra wires the ctx-optimize scenarios, hooks and the --ctx-optimize flag into the generic CLI.
func Extra() cli.Extra {
	var bin string
	return cli.Extra{
		Name:      "ctx-e2e",
		Scenarios: Scenarios(),
		Contracts: Contracts(),
		Registry:  Registry(func() string { return bin }),
		Flags: func(fl *flag.FlagSet) func() error {
			fl.StringVar(&bin, "ctx-optimize", "", "the ctx-optimize binary under test (default: CTX_OPTIMIZE_BIN, then PATH)")
			return nil
		},
	}
}

// Registry returns the setup hooks, checks and tripwire paths. binFn returns the binary under test.
func Registry(binFn func() string) *run.Registry {
	r := &ctxRegistry{binFn: binFn}
	return &run.Registry{
		Setups: map[string]run.SetupFunc{
			"ctxo.compress":  r.setupCompress,
			"ctxo.pointer":   r.setupPointer,
			"trace.fixtures": setupTraceFixtures,
		},
		TraceSource: traceSource,
		Checks: map[string]run.CheckFunc{
			"ctxo.compress-row":    r.checkCompressRow,
			"ctxo.no-compress-row": r.checkNoCompressRow,
			"ctxo.row-outcome":     r.checkRowOutcome,
			"ctxo.row-reason":      r.checkRowReason,
		},
		// the owner's REAL ctx-optimize store config and audit log must never move during a run
		GuardPaths: func(home string) []string {
			return []string{filepath.Join(home, "ctxoptimize", "config.json"), filepath.Join(home, "ctxoptimize", "audit.ndjson")}
		},
	}
}

type ctxRegistry struct{ binFn func() string }

// bin resolves the binary under test: flag, then CTX_OPTIMIZE_BIN, then PATH.
func (r *ctxRegistry) bin() (string, error) {
	p := ""
	if r.binFn != nil {
		p = r.binFn()
	}
	if p == "" {
		p = os.Getenv("CTX_OPTIMIZE_BIN")
	}
	if p == "" {
		var err error
		if p, err = exec.LookPath("ctx-optimize"); err != nil {
			return "", fmt.Errorf("ctx-optimize is not on PATH (use --ctx-optimize or CTX_OPTIMIZE_BIN)")
		}
	}
	return filepath.Abs(p)
}

// ctxEnv pins everything ctx-optimize resolves a path from inside the run's root, and REFUSES
// to run when one of them is not inside (the guard.sh rule: an empty CTX_OPTIMIZE_STORE falls
// back to the owner's real ~/ctxoptimize).
func ctxEnv(s *run.SetupCtx) (map[string]string, error) {
	store := filepath.Join(s.Env.Root, "store")
	if err := os.MkdirAll(store, 0o755); err != nil {
		return nil, err
	}
	extra := map[string]string{"CTX_OPTIMIZE_STORE": store, "CTX_OPTIMIZE_NO_AUTO_INSTALL": "1"}
	// the HOST process and its hooks must see the same pinned store, or a hook reads (and could
	// write) the owner's real one
	s.Env.Extra = extra
	all := s.Env.Base()
	for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "COPILOT_HOME", "CTX_OPTIMIZE_STORE"} {
		if !s.Env.Inside(all[k]) {
			return nil, fmt.Errorf("refusing to run ctx-optimize: %s=%q is not inside the isolated root %s", k, all[k], s.Env.Root)
		}
	}
	return extra, nil
}

func (r *ctxRegistry) ctxo(s *run.SetupCtx, extra map[string]string, args ...string) error {
	bin, err := r.bin()
	if err != nil {
		return err
	}
	res := s.Exec(extra, append([]string{bin}, args...)...)
	if res.ExitCode != 0 {
		return fmt.Errorf("ctx-optimize %s: exit %d: %s", strings.Join(args, " "), res.ExitCode, firstLine(string(res.Stdout)+string(res.Stderr)))
	}
	return nil
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i > 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// putBinOnPath makes the host's hooks (which run "ctx-optimize ...") resolve the binary UNDER TEST.
func (r *ctxRegistry) putBinOnPath(s *run.SetupCtx) error {
	bin, err := r.bin()
	if err != nil {
		return err
	}
	s.Env.PathEnv = filepath.Dir(bin) + string(os.PathListSeparator) + s.Env.PathEnv
	return nil
}

// hooksFor installs the hooks main supports for this host. A host main has no adapter for gets
// none: the scenario then asserts the honest passthrough.
func hooksFor(host string, compress bool) []string {
	switch host {
	case "claude":
		if compress {
			return []string{"install", "--claude", "--compress"}
		}
		return []string{"install", "--claude", "--hooks"}
	case "codex":
		return []string{"install", "--codex", "--hooks"}
	case "copilot":
		return []string{"install", "--copilot", "--hooks"}
	case "agy":
		if compress {
			return []string{"install", "--agy", "--compress"}
		}
	}
	return nil
}

// ctxo.compress: tool-result compression on, audit rows on, the host's hooks installed.
func (r *ctxRegistry) setupCompress(_ context.Context, s *run.SetupCtx) error {
	extra, err := ctxEnv(s)
	if err != nil {
		return err
	}
	if err := r.putBinOnPath(s); err != nil {
		return err
	}
	for _, a := range [][]string{{"config", "input-compress", "on"}, {"config", "input-compress", "audit", "on"}} {
		if err := r.ctxo(s, extra, a...); err != nil {
			return err
		}
	}
	if h := hooksFor(s.Adapter.Name(), true); h != nil {
		return r.ctxo(s, extra, h...)
	}
	return nil
}

// ctxo.pointer: a synthetic repo with a committed .ctxoptimize config and a built store, and the
// host's prompt-context hook installed (the routing pointer).
func (r *ctxRegistry) setupPointer(_ context.Context, s *run.SetupCtx) error {
	extra, err := ctxEnv(s)
	if err != nil {
		return err
	}
	if err := r.putBinOnPath(s); err != nil {
		return err
	}
	src := "package demo\n\n// Add adds two numbers.\nfunc Add(a, b int) int { return a + b }\n\n// Sub subtracts.\nfunc Sub(a, b int) int { return a - b }\n"
	if err := os.WriteFile(filepath.Join(s.Env.Proj, "demo.go"), []byte(src), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(s.Env.Proj, "go.mod"), []byte("module demo\n\ngo 1.21\n"), 0o644); err != nil {
		return err
	}
	if err := r.ctxo(s, extra, "up"); err != nil {
		return err
	}
	if h := hooksFor(s.Adapter.Name(), false); h != nil {
		return r.ctxo(s, extra, h...)
	}
	return nil
}

type compressRow struct {
	Kind     string `json:"kind"`
	Reason   string `json:"reason"`
	Outcome  string `json:"outcome"`
	BytesIn  int    `json:"bytes_in"`
	BytesOut int    `json:"bytes_out"`
}

func readRows(root string) ([]compressRow, error) {
	b, err := os.ReadFile(filepath.Join(root, "store", "compress.ndjson"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []compressRow
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var row compressRow
		if l != "" && json.Unmarshal([]byte(l), &row) == nil {
			out = append(out, row)
		}
	}
	return out, nil
}

// ctxo.compress-row: the audit log recorded a compressed firing and its bytes_out is what the
// model actually received (within the host's own framing: 2 bytes), proving the hook's text
// reached the model and not just the log.
func (r *ctxRegistry) checkCompressRow(_ context.Context, c *run.CheckCtx) []string {
	rows, err := readRows(c.Env.Root)
	if err != nil {
		return []string{err.Error()}
	}
	var comp []compressRow
	for _, row := range rows {
		if row.Kind == "decision" && row.Outcome == "compressed" {
			comp = append(comp, row)
		}
	}
	if len(comp) == 0 {
		return []string{fmt.Sprintf("no compressed firing in compress.ndjson (%d rows)", len(rows))}
	}
	sizes := map[int]bool{}
	for _, rq := range c.Requests {
		for _, n := range rq.ToolResultBytes {
			sizes[n] = true
		}
	}
	for _, row := range comp {
		for d := -2; d <= 2; d++ {
			if sizes[row.BytesOut+d] {
				return nil
			}
		}
	}
	return []string{fmt.Sprintf("the audit says bytes_out=%d but the model never received a tool result of that size (it saw %v): the compressed text did not reach it unchanged", comp[0].BytesOut, keys(sizes))}
}

// ctxo.no-compress-row: for a host with no compression adapter on main, nothing was compressed.
func (r *ctxRegistry) checkNoCompressRow(_ context.Context, c *run.CheckCtx) []string {
	rows, err := readRows(c.Env.Root)
	if err != nil {
		return []string{err.Error()}
	}
	for _, row := range rows {
		if row.Kind == "decision" && row.Outcome == "compressed" {
			return []string{"a compressed firing was recorded for a host that has no compression adapter on main"}
		}
	}
	return nil
}

// ctxo.row-outcome=<outcome>: a decision row with that outcome was audited (contract replays).
func (r *ctxRegistry) checkRowOutcome(_ context.Context, c *run.CheckCtx) []string {
	rows, err := readRows(c.Env.Root)
	if err != nil {
		return []string{err.Error()}
	}
	for _, row := range rows {
		if row.Kind == "decision" && row.Outcome == c.Arg {
			return nil
		}
	}
	return []string{fmt.Sprintf("no decision row with outcome %q in compress.ndjson (%d rows)", c.Arg, len(rows))}
}

// ctxo.row-reason=<reason>: a decision row with that reason was audited.
func (r *ctxRegistry) checkRowReason(_ context.Context, c *run.CheckCtx) []string {
	rows, err := readRows(c.Env.Root)
	if err != nil {
		return []string{err.Error()}
	}
	var seen []string
	for _, row := range rows {
		if row.Kind == "decision" && row.Reason == c.Arg {
			return nil
		}
		seen = append(seen, row.Outcome+"/"+row.Reason)
	}
	return []string{fmt.Sprintf("no decision row with reason %q (rows: %v)", c.Arg, seen)}
}

func keys(m map[int]bool) []int {
	var out []int
	for k := range m {
		out = append(out, k)
	}
	return out
}
