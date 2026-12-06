package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/e2e/proxy"
	"github.com/muthuishere/ctx-optimize/internal/e2e/trace"
)

func TestTraceShowTreeCoverage(t *testing.T) {
	b := trace.NewBuilder("sc", "codex", "1", "replay", time.Unix(1, 0), nil)
	b.FromProxy([]proxy.Record{{N: 1, Model: true, Status: 200, Calls: []proxy.CallRef{{ID: "c1", Name: "exec_command"}}},
		{N: 2, Model: true, Status: 200, ToolResultBytes: []int{1}, ToolResults: []string{"x"}, ToolResultIDs: []string{"c1"}}})
	p := filepath.Join(t.TempDir(), "sc.codex.trace.jsonl")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Build().WriteJSONL(f); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if code, out, _ := runCLI(t, Extra{}, "trace", "show", p); code != 0 || !strings.Contains(out, "tool.call.requested") || !strings.Contains(out, "exec_command") {
		t.Fatalf("%d %s", code, out)
	}
	if code, out, _ := runCLI(t, Extra{}, "trace", "tree", p); code != 0 || !strings.Contains(out, "tool exec_command c1") {
		t.Fatalf("%d %s", code, out)
	}
	code, out, _ := runCLI(t, Extra{}, "trace", "coverage", "--unsupported", "devin=login gate", p)
	if code != 0 || !strings.Contains(out, "| category | codex | devin |") || !strings.Contains(out, "unsupported (codex exec --json reports tokens, never a cost)") || !strings.Contains(out, "devin: unsupported: login gate") {
		t.Fatalf("%d %s", code, out)
	}
	if code, _, _ := runCLI(t, Extra{}, "trace", "show", filepath.Join(t.TempDir(), "missing")); code != 1 {
		t.Fatal(code)
	}
	if code, _, _ := runCLI(t, Extra{}, "trace"); code != 2 {
		t.Fatal(code)
	}
}
