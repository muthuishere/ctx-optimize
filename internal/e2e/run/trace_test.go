package run

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/e2e/trace"
)

const tracedTwoShells = `{"schema":"e2e.scenario/v1","name":"traced","prompt":"go",
 "script":{"steps":[{"shell":"echo one"},{"shell":"echo two"},{"text":"done"}]},
 "expect":{"min_requests":3,"trace":{"sources":["proxy","native","harness"],"no_unexpected_tools":true,
  "require":[{"type":"tool.call.requested","tool_kind":"shell","min":2,"max":2},{"type":"tool.result.delivered","min":2},{"type":"agent.process.end"}],
  "sequence":[{"type":"model.request"},{"type":"tool.call.requested","tool":"Bash"},{"type":"tool.result.delivered"},{"type":"tool.call.requested"},{"type":"tool.result.delivered"},{"type":"model.response"}]}}}`

// A traced run writes the JSONL trace, its timeline and tree, and its assertions pass in script,
// record and strict replay (the replayed trace names the same tools: calls travel in the tape).
func TestTracedRun_ScriptRecordReplay(t *testing.T) {
	sc := scen(t, tracedTwoShells)
	tapes := t.TempDir()
	for _, m := range []Mode{Script, Record, Replay} {
		t.Run(string(m), func(t *testing.T) {
			o := opts(t)
			o.Mode, o.TapeDir, o.TraceDir = m, tapes, t.TempDir()
			r := RunOne(context.Background(), sc, fakeAdapter{wire: "anthropic"}, o)
			if !r.Pass {
				t.Fatalf("failed: %v\nstdout: %s", r.Failures, r.StdoutTail)
			}
			if r.Trace == nil || r.Trace.Path == "" {
				t.Fatalf("no trace written: %+v", r.Trace)
			}
			f, err := os.Open(r.Trace.Path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			tr, err := trace.ReadJSONL(f)
			if err != nil {
				t.Fatal(err)
			}
			if tr.Header.Schema != trace.Schema || tr.Header.Mode != string(m) || tr.Header.Model != "mock" {
				t.Fatalf("header: %+v", tr.Header)
			}
			var names []string
			for _, e := range tr.Events {
				if e.Type == "tool.call.requested" {
					names = append(names, e.Tool+":"+e.ToolCallID)
				}
			}
			if strings.Join(names, ",") != "Bash:call_mock_1,Bash:call_mock_2" {
				t.Fatalf("requested calls in %s: %v", m, names)
			}
			for _, ext := range []string{".timeline.txt", ".tree.txt"} {
				b, err := os.ReadFile(strings.TrimSuffix(r.Trace.Path, ".trace.jsonl") + ext)
				if err != nil || !strings.Contains(string(b), "tool.call.requested") {
					t.Fatalf("%s: %v %q", ext, err, b)
				}
			}
		})
	}
}

// A trace assertion that does not hold fails the run with a readable reason.
func TestTraceExpectationFailsTheRun(t *testing.T) {
	sc := scen(t, strings.Replace(tracedTwoShells, `"min":2,"max":2`, `"min":3`, 1))
	o := opts(t)
	o.TraceDir = t.TempDir()
	r := RunOne(context.Background(), sc, fakeAdapter{wire: "responses"}, o)
	if r.Pass || !hasFail(r, "expected at least 3 event(s) {type=tool.call.requested tool_kind=shell}, found 2") {
		t.Fatalf("want a trace failure, got pass=%v %v", r.Pass, r.Failures)
	}
}

func TestScenarioValidationParallelThreadsToolKind(t *testing.T) {
	bad := []string{
		`{"schema":"e2e.scenario/v1","name":"a","prompt":"p","script":{"steps":[{"parallel":[{"text":"no"}]}]}}`,
		`{"schema":"e2e.scenario/v1","name":"a","prompt":"p","script":{"steps":[{"tool":{"name":"Read","kind":"read"}}]}}`,
		`{"schema":"e2e.scenario/v1","name":"a","prompt":"p","script":{"steps":[{"text":"x"}],"threads":[{"match":"","steps":[{"text":"y"}]}]}}`,
		`{"schema":"e2e.scenario/v1","name":"a","prompt":"p","script":{"steps":[{"text":"x"}],"threads":[{"match":"M","steps":[{"shell":"a","text":"b"}]}]}}`,
	}
	for _, s := range bad {
		if _, err := Parse([]byte(s)); err == nil {
			t.Errorf("accepted: %s", s)
		}
	}
	if _, err := Parse([]byte(`{"schema":"e2e.scenario/v1","name":"a","prompt":"p","script":{"steps":[{"parallel":[{"shell":"a"},{"tool":{"kind":"read","path":"x"}}]}],"threads":[{"match":"M","steps":[{"text":"y"}]}]}}`)); err != nil {
		t.Fatal(err)
	}
}

// Tracing is off unless asked: no trace, no files.
func TestTracingIsOptIn(t *testing.T) {
	o := opts(t)
	r := RunOne(context.Background(), scen(t, bigShell), fakeAdapter{wire: "anthropic"}, o)
	if !r.Pass || r.Trace != nil {
		t.Fatalf("pass=%v trace=%+v", r.Pass, r.Trace)
	}
	if m, _ := filepath.Glob(filepath.Join(o.TmpParent, "*.trace.jsonl")); len(m) > 0 {
		t.Fatal(m)
	}
}
