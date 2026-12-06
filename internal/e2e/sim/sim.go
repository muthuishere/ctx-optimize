// Package sim is the scripted fake model: a deterministic Backend that answers a host's model
// requests from a Script, on either wire. Turn logic is stateless: the step served is the number
// of tool results the request already carries, so replaying or retrying a request cannot desync it.
package sim

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/e2e/proxy"
	"github.com/muthuishere/ctx-optimize/internal/e2e/wire"
)

// Step is one scripted model turn. Exactly one field is set.
type Step struct {
	// Shell asks the host to run this shell command; the tool and its argument shape are
	// resolved from the schema of the tools the host offered.
	Shell string `json:"shell,omitempty"`
	// Tool is an explicit tool call (name + input) for hosts/tools Shell cannot resolve.
	Tool *ToolStep `json:"tool,omitempty"`
	// Text is a plain assistant answer (ends the conversation).
	Text string `json:"text,omitempty"`
	// Parallel asks for several tool calls in ONE turn (each a Shell or Tool step).
	Parallel []Step `json:"parallel,omitempty"`
}

// ToolStep is an explicit tool call: by Name (input used as is), or host-neutral by Kind (read |
// subagent | write | edit | search ...): the offered tool of that kind is picked and its input built
// from its own schema (Path into the path-like property, Prompt into the prompt-like ones, Input
// keys the schema has applied, every other required property filled deterministically).
type ToolStep struct {
	Name   string         `json:"name,omitempty"`
	Kind   string         `json:"kind,omitempty"`
	Path   string         `json:"path,omitempty"`
	Prompt string         `json:"prompt,omitempty"`
	Input  map[string]any `json:"input,omitempty"`
}

// Thread is a scripted conversation for a subagent: a request whose first user message contains
// Match is answered from Steps instead of the main script.
type Thread struct {
	Match string `json:"match"`
	Steps []Step `json:"steps"`
}

// Script is the ordered list of turns. After the last step the model answers "MOCK-DONE ...".
type Script struct {
	Steps   []Step   `json:"steps"`
	Threads []Thread `json:"threads,omitempty"`
}

// Sim is a proxy.Backend.
type Sim struct {
	Script Script
	// Model name echoed back (the host's own value is used when empty).
	Model string
	// Vars are expanded as ${NAME} in shell commands and tool inputs (e.g. PROJ, the run's repo).
	Vars map[string]string
}

// New returns a simulator for the script.
func New(s Script) *Sim { return &Sim{Script: s} }

var _ proxy.Backend = (*Sim)(nil)

// UsageFor is the deterministic usage the n-th model request (1-based) reports.
func UsageFor(n int) wire.Usage { return wire.Usage{In: 100 + n, Out: 7} }

// width is how many tool results a step's turn produces.
func width(st Step) int {
	switch {
	case len(st.Parallel) > 0:
		return len(st.Parallel)
	case st.Shell != "" || st.Tool != nil:
		return 1
	}
	return 0
}

// position is the step to serve: the number of whole turns already answered by tool results.
func position(steps []Step, results int) int {
	i, used := 0, 0
	for i < len(steps) {
		w := width(steps[i])
		if w == 0 || used+w > results {
			break
		}
		used += w
		i++
	}
	return i
}

// Serve implements proxy.Backend.
func (s *Sim) Serve(c *proxy.Call) (*proxy.Reply, error) {
	rq := c.Req
	model := rq.Model
	if s.Model != "" {
		model = s.Model
	}
	id := fmt.Sprintf("mock_%d", c.N)
	steps, thread := s.Script.Steps, ""
	for _, th := range s.Script.Threads {
		if th.Match != "" && strings.Contains(rq.FirstUser, th.Match) {
			steps, thread = th.Steps, th.Match
			break
		}
	}
	var turn wire.Turn
	switch {
	case len(rq.Tools) == 0:
		turn = wire.Turn{Text: "mock side reply"} // title / summary side calls
	default:
		step := position(steps, len(rq.ToolResults))
		if step < len(steps) {
			st := steps[step]
			switch {
			case st.Text != "":
				turn = wire.Turn{Text: s.expand(st.Text)}
			case len(st.Parallel) > 0:
				for i, p := range st.Parallel {
					call, err := s.call(rq, p, fmt.Sprintf("call_mock_%d_%d", c.N, i+1))
					if err != nil {
						if side, ok := sideCall(rq, c.N); ok {
							turn.Calls = []wire.Call{side}
							break
						}
						return nil, err
					}
					turn.Calls = append(turn.Calls, call)
				}
			case st.Shell != "" || st.Tool != nil:
				call, err := s.call(rq, st, fmt.Sprintf("call_mock_%d", c.N))
				if err != nil {
					side, ok := sideCall(rq, c.N)
					if !ok {
						return nil, err
					}
					call = side
				}
				turn.Calls = []wire.Call{call}
			default:
				return nil, fmt.Errorf("sim: step %d is empty", step)
			}
		} else {
			last := 0
			if n := len(rq.ToolResults); n > 0 {
				last = len(rq.ToolResults[n-1])
			}
			turn = wire.Turn{Text: fmt.Sprintf("MOCK-DONE: saw %d bytes", last)}
		}
	}
	u := UsageFor(c.N)
	c.Note.Reply = replyKind(turn)
	c.Note.Usage = &u
	c.Note.Thread = thread
	for _, cl := range turn.Calls {
		in, _ := json.Marshal(cl.Input)
		if len(in) > 2048 {
			in = in[:2048]
		}
		c.Note.Calls = append(c.Note.Calls, proxy.CallRef{ID: cl.ID, Name: cl.Name, Input: string(in)})
	}
	if !rq.Stream && rq.Wire != wire.Responses {
		return proxy.JSON(200, string(wire.JSONBody(rq.Wire, id, model, turn, u))), nil
	}
	return proxy.SSE(rq.Wire, wire.Events(rq.Wire, id, model, turn, u)), nil
}

// sideCall answers a request that offers exactly one tool the scripted step cannot use (Grok's
// session_title side call): that tool, called with schema-filled arguments.
func sideCall(rq wire.Request, n int) (wire.Call, bool) {
	if len(rq.Tools) != 1 {
		return wire.Call{}, false
	}
	t := rq.Tools[0]
	return wire.Call{ID: fmt.Sprintf("call_mock_%d", n), Name: t.Name, Input: FillRequired(t.Schema)}, true
}

// call builds one tool call for a Shell or Tool step.
func (s *Sim) call(rq wire.Request, st Step, id string) (wire.Call, error) {
	if st.Shell != "" {
		name, in, err := ResolveShell(rq.Tools, s.expand(st.Shell))
		return wire.Call{ID: id, Name: name, Input: in}, err
	}
	if st.Tool != nil && st.Tool.Kind != "" {
		in, _ := s.expandAny(st.Tool.Input).(map[string]any)
		name, args, err := ResolveKind(rq.Tools, st.Tool.Kind, s.expand(st.Tool.Path), s.expand(st.Tool.Prompt), in)
		return wire.Call{ID: id, Name: name, Input: args}, err
	}
	if st.Tool != nil {
		in, _ := s.expandAny(st.Tool.Input).(map[string]any)
		return wire.Call{ID: id, Name: st.Tool.Name, Input: in}, nil
	}
	return wire.Call{}, fmt.Errorf("sim: a parallel entry needs shell or tool")
}

func (s *Sim) expand(v string) string {
	for k, val := range s.Vars {
		v = strings.ReplaceAll(v, "${"+k+"}", val)
	}
	return v
}

func (s *Sim) expandAny(v any) any {
	switch t := v.(type) {
	case string:
		return s.expand(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = s.expandAny(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = s.expandAny(x)
		}
		return out
	}
	return v
}

func replyKind(t wire.Turn) string {
	if len(t.Calls) > 0 {
		return "tool_use:" + t.Calls[0].Name
	}
	return "text"
}

var shellNames = regexp.MustCompile(`(?i)^(bash|shell|shell_command|exec_command|run_shell_command|run_terminal_command|powershell|execute|run_command|terminal)$`)

// commandProps are the argument names a shell tool takes its command line in, in preference order.
var commandProps = []string{"command", "cmd", "CommandLine", "command_line", "commandLine"}

// ResolveShell picks the offered tool that runs shell commands and builds its input from its own
// JSON schema: the command goes in its command-line property (command | cmd | CommandLine |
// command_line; an array type gets ["bash","-lc",cmd]); "description" is filled when present; every
// other REQUIRED property gets a deterministic value from its type (string: a fixed sentence;
// integer/number: its maximum, else default, else 10000 for wait/timeout/block names, else 0;
// boolean: false). Schema types are matched case-insensitively (Gemini uses "STRING"). No per-host table.
func ResolveShell(tools []wire.Tool, command string) (string, map[string]any, error) {
	var cands []wire.Tool
	for _, t := range tools {
		if shellNames.MatchString(t.Name) {
			cands = append(cands, t)
		}
	}
	if len(cands) == 0 {
		for _, t := range tools {
			l := strings.ToLower(t.Name)
			if strings.Contains(l, "bash") || strings.Contains(l, "shell") || strings.Contains(l, "terminal") {
				if !strings.HasPrefix(l, "read_") && !strings.HasPrefix(l, "stop_") && !strings.HasPrefix(l, "list_") && !strings.HasPrefix(l, "kill_") && !strings.HasPrefix(l, "get_") {
					cands = append(cands, t)
				}
			}
		}
	}
	// prefer the order: exact bash, exec_command, shell, then the rest by name (deterministic)
	rank := func(n string) int {
		switch strings.ToLower(n) {
		case "bash":
			return 0
		case "exec_command":
			return 1
		case "shell_command":
			return 2
		case "shell":
			return 3
		}
		return 9
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if ri, rj := rank(cands[i].Name), rank(cands[j].Name); ri != rj {
			return ri < rj
		}
		return cands[i].Name < cands[j].Name
	})
	var names []string
	for _, t := range tools {
		names = append(names, t.Name)
	}
	for _, t := range cands {
		props, _ := t.Schema["properties"].(map[string]any)
		if props == nil {
			continue
		}
		in := map[string]any{}
		for _, k := range commandProps {
			p, has := props[k].(map[string]any)
			if !has {
				continue
			}
			if strings.EqualFold(typeOf(p), "array") {
				in[k] = []any{"bash", "-lc", command}
			} else {
				in[k] = command
			}
			break
		}
		if len(in) == 0 {
			continue
		}
		if _, has := props["description"]; has {
			in["description"] = "run the scripted command"
		}
		req, _ := t.Schema["required"].([]any)
		for _, r := range req {
			k, _ := r.(string)
			if _, set := in[k]; set || k == "" {
				continue
			}
			p, _ := props[k].(map[string]any)
			in[k] = fill(k, p)
		}
		return t.Name, in, nil
	}
	b, _ := json.Marshal(names)
	return "", nil, fmt.Errorf("sim: no shell-like tool with a command/cmd argument among the host's tools %s", b)
}

// typeOf reads a JSON-schema type: a string, or the first non-null entry of a type list.
func typeOf(p map[string]any) string {
	switch t := p["type"].(type) {
	case string:
		return t
	case []any:
		for _, x := range t {
			if s, ok := x.(string); ok && !strings.EqualFold(s, "null") {
				return s
			}
		}
	}
	return ""
}

var waitName = regexp.MustCompile(`(?i)wait|timeout|block`)

// fill is the deterministic value of a required argument the script does not set.
func fill(name string, p map[string]any) any {
	if en, ok := p["enum"].([]any); ok && len(en) > 0 {
		return en[0]
	}
	switch strings.ToLower(typeOf(p)) {
	case "integer", "number":
		if v, ok := p["maximum"].(float64); ok {
			return v
		}
		if v, ok := p["default"].(float64); ok {
			return v
		}
		if waitName.MatchString(name) {
			return 10000
		}
		return 0
	case "boolean":
		return false
	case "array":
		return []any{}
	case "object":
		return map[string]any{}
	}
	return "scripted e2e step"
}

// FillRequired builds an input object with a deterministic value for every required property.
func FillRequired(schema map[string]any) map[string]any {
	in := map[string]any{}
	props, _ := schema["properties"].(map[string]any)
	req, _ := schema["required"].([]any)
	for _, r := range req {
		k, _ := r.(string)
		if k == "" {
			continue
		}
		p, _ := props[k].(map[string]any)
		in[k] = fill(k, p)
	}
	return in
}
