package sim

import (
	"testing"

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
