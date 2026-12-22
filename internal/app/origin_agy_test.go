package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// agy has no origin field: the transcript decides.
func TestToolCallOriginAgy(t *testing.T) {
	dir := t.TempDir()
	workflow := filepath.Join(dir, "workflow.jsonl")
	if err := os.WriteFile(workflow, []byte(`{"tool_calls":[{"name":"run_workflow","args":{"Script":"await call_tool(1)"}}]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		raw  []byte
		want callOrigin
	}{
		{"no workflow", agyPayloadFor(t, ""), originDirect},
		{"a workflow that may call tools", agyPayloadFor(t, workflow), originScript},
		{"unreadable payload", []byte("{"), originUnknown},
	} {
		if got := toolCallOrigin("agy", c.raw); got != c.want {
			t.Errorf("%s: origin %q, want %q", c.name, got, c.want)
		}
	}
}

func agyPayloadFor(t *testing.T, transcript string) []byte {
	t.Helper()
	m := agyCapture(t, "posttool-run-command")
	m["transcriptPath"] = transcript
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
