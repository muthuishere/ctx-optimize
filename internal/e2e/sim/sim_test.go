package sim

import (
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/e2e/proxy"
	"github.com/muthuishere/ctx-optimize/internal/e2e/wire"
)

// The schemas below are the ones the research PoC recorded from the real hosts (requests.ndjson).
func schema(props string) map[string]any {
	rq, _ := wire.Parse("/v1/messages", []byte(`{"tools":[{"name":"t","input_schema":{"properties":`+props+`}}]}`))
	return rq.Tools[0].Schema
}

func TestResolveShellFromRealHostToolShapes(t *testing.T) {
	cases := []struct {
		host  string
		tools []wire.Tool
		want  string
		key   string
	}{
		{"claude", []wire.Tool{{Name: "Read"}, {Name: "Bash", Schema: schema(`{"command":{"type":"string"},"description":{"type":"string"}}`)}}, "Bash", "command"},
		{"copilot", []wire.Tool{{Name: "read_bash"}, {Name: "stop_bash"}, {Name: "bash", Schema: schema(`{"command":{"type":"string"},"description":{"type":"string"},"shellId":{"type":"string"}}`)}}, "bash", "command"},
		{"opencode", []wire.Tool{{Name: "edit"}, {Name: "shell", Schema: schema(`{"command":{"type":"string"},"workdir":{"type":"string"}}`)}, {Name: "execute"}}, "shell", "command"},
		{"codex", []wire.Tool{{Name: "write_stdin"}, {Name: "exec_command", Schema: schema(`{"cmd":{"type":"string"}}`)}}, "exec_command", "cmd"},
		{"codex-legacy", []wire.Tool{{Name: "shell", Schema: schema(`{"command":{"type":"array"}}`)}}, "shell", "command"},
	}
	for _, c := range cases {
		name, in, err := ResolveShell(c.tools, "seq 1 5")
		if err != nil || name != c.want {
			t.Errorf("%s: %q %v", c.host, name, err)
			continue
		}
		if c.host == "codex-legacy" {
			if arr, ok := in["command"].([]any); !ok || arr[2] != "seq 1 5" {
				t.Errorf("%s: array command: %v", c.host, in)
			}
		} else if in[c.key] != "seq 1 5" {
			t.Errorf("%s: %v", c.host, in)
		}
	}
	if _, _, err := ResolveShell([]wire.Tool{{Name: "Read"}}, "x"); err == nil {
		t.Fatal("no shell tool must be an error that lists the tools")
	}
}

// Shell schemas measured on 2026-12-06: Grok 1.0.104 run_terminal_command, AGY 1.5.25 run_command.
func TestResolveShellGrokAndAgy(t *testing.T) {
	grok := []wire.Tool{{Name: "kill_command_or_subagent", Schema: map[string]any{"type": "object", "required": []any{"task_id"}, "properties": map[string]any{"task_id": map[string]any{"type": "string"}}}},
		{Name: "run_terminal_command", Schema: map[string]any{"type": "object", "required": []any{"command", "description"},
			"properties": map[string]any{"command": map[string]any{"type": "string"}, "description": map[string]any{"type": "string"}, "block_until_ms": map[string]any{"type": []any{"integer", "null"}}}}}}
	name, in, err := ResolveShell(grok, "echo hi")
	if err != nil || name != "run_terminal_command" || in["command"] != "echo hi" || in["description"] == nil || len(in) != 2 {
		t.Fatalf("%s %v %v", name, in, err)
	}
	agy := []wire.Tool{{Name: "run_command", Schema: map[string]any{"type": "OBJECT", "required": []any{"CommandLine", "toolSummary", "WaitMsBeforeAsync"},
		"properties": map[string]any{"CommandLine": map[string]any{"type": "STRING"}, "toolSummary": map[string]any{"type": "STRING"}, "WaitMsBeforeAsync": map[string]any{"type": "INTEGER"}, "IsDaemon": map[string]any{"type": "BOOLEAN"}}}}}
	name, in, err = ResolveShell(agy, "echo hi")
	if err != nil || name != "run_command" || in["CommandLine"] != "echo hi" || in["toolSummary"] != "scripted e2e step" || in["WaitMsBeforeAsync"] != 10000 || len(in) != 3 {
		t.Fatalf("%s %v %v", name, in, err)
	}
}

// A request that offers one non-shell tool (Grok's session_title) gets that tool called with
// schema-filled arguments instead of failing the scripted shell step.
func TestSideCallWithOneToolIsAnswered(t *testing.T) {
	s := New(Script{Steps: []Step{{Shell: "echo hi"}}})
	rq := wire.Request{Wire: wire.Responses, Stream: true, Side: true, Tools: []wire.Tool{{Name: "session_title", Schema: map[string]any{"required": []any{"title"}, "properties": map[string]any{"title": map[string]any{"type": "string"}}}}}}
	rep, err := s.Serve(&proxy.Call{N: 1, Req: rq, Note: &proxy.Note{}})
	if err != nil || len(rep.Chunks) == 0 {
		t.Fatal(err)
	}
	var all string
	for _, c := range rep.Chunks {
		all += c.Data
	}
	if !strings.Contains(all, "session_title") || !strings.Contains(all, "scripted e2e step") {
		t.Fatal(all)
	}
}
