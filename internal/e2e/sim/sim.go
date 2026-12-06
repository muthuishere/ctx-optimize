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
}

// ToolStep is an explicit tool call.
type ToolStep struct {
	Name  string         `json:"name"`
	Input map[string]any `json:"input"`
}

// Script is the ordered list of turns. After the last step the model answers "MOCK-DONE ...".
type Script struct {
	Steps []Step `json:"steps"`
}

// Sim is a proxy.Backend.
type Sim struct {
	Script Script
	// Model name echoed back (the host's own value is used when empty).
	Model string
}

// New returns a simulator for the script.
func New(s Script) *Sim { return &Sim{Script: s} }

var _ proxy.Backend = (*Sim)(nil)

// UsageFor is the deterministic usage the n-th model request (1-based) reports.
func UsageFor(n int) wire.Usage { return wire.Usage{In: 100 + n, Out: 7} }

// Serve implements proxy.Backend.
func (s *Sim) Serve(c *proxy.Call) (*proxy.Reply, error) {
	rq := c.Req
	model := rq.Model
	if s.Model != "" {
		model = s.Model
	}
	id := fmt.Sprintf("mock_%d", c.N)
	var turn wire.Turn
	switch {
	case len(rq.Tools) == 0:
		turn = wire.Turn{Text: "mock side reply"} // title / summary side calls
	default:
		step := len(rq.ToolResults)
		if step < len(s.Script.Steps) {
			st := s.Script.Steps[step]
			switch {
			case st.Text != "":
				turn = wire.Turn{Text: st.Text}
			case st.Shell != "":
				name, in, err := ResolveShell(rq.Tools, st.Shell)
				if err != nil && len(rq.Tools) == 1 {
					// a side call that offers one non-shell tool (Grok's forced session_title): answer it
					// by calling that tool with schema-filled arguments, not with the scripted step
					t := rq.Tools[0]
					turn = wire.Turn{Calls: []wire.Call{{ID: fmt.Sprintf("call_mock_%d", c.N), Name: t.Name, Input: FillRequired(t.Schema)}}}
					break
				}
				if err != nil {
					return nil, err
				}
				turn = wire.Turn{Calls: []wire.Call{{ID: fmt.Sprintf("call_mock_%d", c.N), Name: name, Input: in}}}
			case st.Tool != nil:
				turn = wire.Turn{Calls: []wire.Call{{ID: fmt.Sprintf("call_mock_%d", c.N), Name: st.Tool.Name, Input: st.Tool.Input}}}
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
	if !rq.Stream && rq.Wire != wire.Responses {
		return proxy.JSON(200, string(wire.JSONBody(rq.Wire, id, model, turn, u))), nil
	}
	return proxy.SSE(rq.Wire, wire.Events(rq.Wire, id, model, turn, u)), nil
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
