// Package run is the orchestrator: it loads versioned scenarios, starts the proxy and its backend,
// prepares the host in an isolated root, runs it under a timeout and evaluates the assertions.
package run

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/e2e/host"
	"github.com/muthuishere/ctx-optimize/internal/e2e/proxy"
	"github.com/muthuishere/ctx-optimize/internal/e2e/sim"
	"github.com/muthuishere/ctx-optimize/internal/e2e/trace"
)

// ScenarioSchema is the first field of every scenario file.
const ScenarioSchema = "e2e.scenario/v1"

// Scenario is one end-to-end case. It is data: the engine knows nothing about what a setup
// hook does, it only runs the named ones the Registry provides.
type Scenario struct {
	Schema      string            `json:"schema"`
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Prompt      string            `json:"prompt"`
	Script      sim.Script        `json:"script"`
	Setup       []string          `json:"setup,omitempty"`  // named setup hooks, run in order after isolation, before the host
	Faults      string            `json:"faults,omitempty"` // e.g. "429@1" (see proxy.ParseFaults)
	Hosts       []string          `json:"hosts,omitempty"`  // empty = every verified host
	Modes       []string          `json:"modes,omitempty"`  // empty = every mode; e.g. ["script"] for a fault scenario that has no tape
	TimeoutSec  int               `json:"timeout_sec,omitempty"`
	Expect      Expect            `json:"expect"`
	HostExpect  map[string]Expect `json:"host_expect,omitempty"` // replaces Expect for that host
}

// Expect are the assertions of one scenario (for one host).
type Expect struct {
	Note        string             `json:"note,omitempty"` // e.g. "expected: passthrough"
	Skip        string             `json:"skip,omitempty"` // skip this host with this reason
	ExitCode    *int               `json:"exit_code,omitempty"`
	TimedOut    *bool              `json:"timed_out,omitempty"`
	MinRequests *int               `json:"min_requests,omitempty"` // model requests
	MaxRequests *int               `json:"max_requests,omitempty"`
	ToolResults []ToolResultExpect `json:"tool_results,omitempty"`
	Usage       string             `json:"usage,omitempty"` // "" ignore | "if-reported" | "required": host-reported tokens consistent with the scripted usage
	MaxCostUSD  *float64           `json:"max_cost_usd,omitempty"`
	// ModelRequestContains must each appear in the FIRST model request's text that carries
	// tools (the routing/steering scenarios: did the hook's text reach the model).
	RequestContains []string `json:"request_contains,omitempty"`
	// RequestAbsent must appear in NO model request (a host with no adapter must not receive the text).
	RequestAbsent []string `json:"request_absent,omitempty"`
	// Checks are named post-run checks the Registry provides (project-specific assertions on files
	// the setup hooks created, e.g. an audit log). Each returns failures.
	Checks []string `json:"checks,omitempty"`
	// Trace are assertions on the run's execution trace (which agent/model called which tool or
	// subagent, in what order, hook decisions, image transformations, savings). Setting it turns
	// tracing on for the run (hooks recorded where the host has them).
	Trace *trace.Expect `json:"trace,omitempty"`
}

// ToolResultExpect is a strict assertion on the i-th tool result the host sent back to the model.
type ToolResultExpect struct {
	Index       int      `json:"index"`
	MinBytes    *int     `json:"min_bytes,omitempty"`
	MaxBytes    *int     `json:"max_bytes,omitempty"`
	Contains    []string `json:"contains,omitempty"`
	NotContains []string `json:"not_contains,omitempty"`
	Matches     string   `json:"matches,omitempty"`
	Equals      string   `json:"equals,omitempty"` // normalised text, exact
}

// Parse decodes and validates a scenario.
func Parse(b []byte) (Scenario, error) {
	var s Scenario
	dec := json.NewDecoder(strings.NewReader(string(b)))
	if err := dec.Decode(&s); err != nil {
		return s, fmt.Errorf("scenario: %v", err)
	}
	if !strings.HasPrefix(s.Schema, "e2e.scenario/v1") {
		return s, fmt.Errorf("scenario %q: unsupported schema %q (this reader understands %s)", s.Name, s.Schema, ScenarioSchema)
	}
	if s.Name == "" || strings.ContainsAny(s.Name, "/\\ ") {
		return s, fmt.Errorf("scenario: name is required and must have no spaces or slashes")
	}
	if s.Prompt == "" {
		return s, fmt.Errorf("scenario %q: prompt is required", s.Name)
	}
	if len(s.Script.Steps) == 0 {
		return s, fmt.Errorf("scenario %q: script has no steps", s.Name)
	}
	check := func(where string, steps []sim.Step) error {
		for i, st := range steps {
			n := 0
			for _, set := range []bool{st.Shell != "", st.Tool != nil, st.Text != "", len(st.Parallel) > 0} {
				if set {
					n++
				}
			}
			if n != 1 {
				return fmt.Errorf("scenario %q: %sstep %d must set exactly one of shell, tool, text, parallel", s.Name, where, i)
			}
			for j, p := range st.Parallel {
				if (p.Shell == "") == (p.Tool == nil) || p.Text != "" || len(p.Parallel) > 0 {
					return fmt.Errorf("scenario %q: %sstep %d parallel entry %d must set exactly one of shell, tool", s.Name, where, i, j)
				}
			}
			if st.Tool != nil && (st.Tool.Name == "") == (st.Tool.Kind == "") {
				return fmt.Errorf("scenario %q: %sstep %d tool must set exactly one of name, kind", s.Name, where, i)
			}
		}
		return nil
	}
	if err := check("", s.Script.Steps); err != nil {
		return s, err
	}
	for _, th := range s.Script.Threads {
		if th.Match == "" || len(th.Steps) == 0 {
			return s, fmt.Errorf("scenario %q: a thread needs a match marker and steps", s.Name)
		}
		if err := check("thread "+th.Match+" ", th.Steps); err != nil {
			return s, err
		}
	}
	if s.Faults != "" {
		if _, err := proxy.ParseFaults(s.Faults); err != nil {
			return s, fmt.Errorf("scenario %q: %v", s.Name, err)
		}
	}
	for _, h := range s.Hosts {
		if _, ok := host.ByName(h); !ok {
			return s, fmt.Errorf("scenario %q: unknown host %q (known: %s)", s.Name, h, strings.Join(host.Names(), ", "))
		}
	}
	for _, m := range s.Modes {
		if m != "script" && m != "replay" && m != "record" {
			return s, fmt.Errorf("scenario %q: unknown mode %q", s.Name, m)
		}
	}
	for h := range s.HostExpect {
		if _, ok := host.ByName(h); !ok {
			return s, fmt.Errorf("scenario %q: host_expect for unknown host %q", s.Name, h)
		}
	}
	return s, nil
}

// ExpectFor returns the assertions that apply to a host.
func (s Scenario) ExpectFor(h string) Expect {
	if e, ok := s.HostExpect[h]; ok {
		return e
	}
	return s.Expect
}

// AllowsMode reports whether the scenario runs in the traffic mode.
func (s Scenario) AllowsMode(m Mode) bool {
	if len(s.Modes) == 0 {
		return true
	}
	for _, x := range s.Modes {
		if x == string(m) {
			return true
		}
	}
	return false
}

// AppliesTo reports whether the scenario targets the host.
func (s Scenario) AppliesTo(h string) bool {
	if len(s.Hosts) == 0 {
		return true
	}
	for _, x := range s.Hosts {
		if x == h {
			return true
		}
	}
	return false
}

// LoadAll reads every *.json scenario at the top of fsys.
func LoadAll(fsys fs.FS) ([]Scenario, error) {
	ents, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	var out []Scenario
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := fs.ReadFile(fsys, e.Name())
		if err != nil {
			return nil, err
		}
		s, err := Parse(b)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", e.Name(), err)
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
