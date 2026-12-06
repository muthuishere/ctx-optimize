package sim

import (
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/e2e/wire"
)

func tool(name string, props map[string]any, req ...string) wire.Tool {
	r := []any{}
	for _, x := range req {
		r = append(r, x)
	}
	return wire.Tool{Name: name, Schema: map[string]any{"type": "object", "properties": props, "required": r}}
}

func TestResolveKindFromSchemas(t *testing.T) {
	str := map[string]any{"type": "string"}
	tools := []wire.Tool{
		tool("Bash", map[string]any{"command": str}, "command"),
		tool("NotebookRead", map[string]any{"notebook_path": str}, "notebook_path"),
		tool("Read", map[string]any{"file_path": str, "limit": map[string]any{"type": "integer"}}, "file_path"),
		tool("Agent", map[string]any{"description": str, "prompt": str, "subagent_type": str, "model": map[string]any{"type": "string", "enum": []any{"haiku", "opus"}}}, "description", "prompt", "subagent_type"),
		tool("invoke_subagent", map[string]any{"Prompt": str, "TypeName": str}, "Prompt", "TypeName"),
	}
	name, in, err := ResolveKind(tools, "read", "/p/x.png", "", nil)
	if err != nil || name != "Read" || in["file_path"] != "/p/x.png" || len(in) != 1 {
		t.Fatalf("%s %v %v", name, in, err)
	}
	name, in, err = ResolveKind(tools, "subagent", "", "SUB-A: go", map[string]any{"subagent_type": "general-purpose", "not_in_schema": 1})
	if err != nil || name != "Agent" || in["prompt"] != "SUB-A: go" || in["subagent_type"] != "general-purpose" || in["description"] == nil || in["not_in_schema"] != nil {
		t.Fatalf("%s %v %v", name, in, err)
	}
	name, in, _ = ResolveKind(tools[4:], "subagent", "", "SUB-A: go", nil)
	if name != "invoke_subagent" || in["Prompt"] != "SUB-A: go" || in["TypeName"] == nil {
		t.Fatalf("%s %v", name, in)
	}
	if _, _, err := ResolveKind(tools[:1], "read", "/x", "", nil); err == nil {
		t.Fatal("no read tool must be an error")
	}
	if v := fill("model", map[string]any{"type": "string", "enum": []any{"haiku", "opus"}}); v != "haiku" {
		t.Fatalf("an enum fills with its first value, got %v", v)
	}
}
