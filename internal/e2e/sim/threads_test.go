package sim

import (
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/e2e/proxy"
	"github.com/muthuishere/ctx-optimize/internal/e2e/wire"
)

func shellTools() []wire.Tool {
	return []wire.Tool{tool("Bash", map[string]any{"command": map[string]any{"type": "string"}}, "command"),
		tool("Agent", map[string]any{"prompt": map[string]any{"type": "string"}}, "prompt")}
}

// Parallel steps ask for several calls in one turn; a thread answers the subagent conversation
// whose first user message carries its marker; ${VARS} expand; the note names every call.
func TestParallelThreadsAndVars(t *testing.T) {
	s := New(Script{
		Steps: []Step{
			{Parallel: []Step{{Shell: "echo ${PROJ}/a"}, {Shell: "echo b"}}},
			{Tool: &ToolStep{Kind: "subagent", Prompt: "SUB-A: do it"}},
			{Text: "main done"},
		},
		Threads: []Thread{{Match: "SUB-A", Steps: []Step{{Shell: "echo sub"}, {Text: "sub done"}}}},
	})
	s.Vars = map[string]string{"PROJ": "/r/proj"}
	serve := func(n int, first string, results int) *proxy.Note {
		rq := wire.Request{Wire: wire.Anthropic, Stream: true, Tools: shellTools(), FirstUser: first, ToolResults: make([]string, results)}
		note := &proxy.Note{}
		if _, err := s.Serve(&proxy.Call{N: n, Req: rq, Note: note}); err != nil {
			t.Fatal(err)
		}
		return note
	}
	n := serve(1, "go", 0)
	if len(n.Calls) != 2 || n.Calls[0].ID != "call_mock_1_1" || n.Calls[1].ID != "call_mock_1_2" || !strings.Contains(n.Calls[0].Input, "/r/proj/a") {
		t.Fatalf("parallel: %+v", n.Calls)
	}
	n = serve(2, "go", 2) // both parallel results back: the next whole turn
	if len(n.Calls) != 1 || n.Calls[0].Name != "Agent" || !strings.Contains(n.Calls[0].Input, "SUB-A") {
		t.Fatalf("subagent call: %+v", n.Calls)
	}
	n = serve(3, "SUB-A: do it", 0)
	if n.Thread != "SUB-A" || len(n.Calls) != 1 || n.Calls[0].Name != "Bash" {
		t.Fatalf("thread: %+v", n)
	}
	if n = serve(4, "SUB-A: do it", 1); n.Thread != "SUB-A" || n.Reply != "text" {
		t.Fatalf("thread end: %+v", n)
	}
	if n = serve(5, "go", 3); n.Thread != "" || n.Reply != "text" {
		t.Fatalf("main end: %+v", n)
	}
}
