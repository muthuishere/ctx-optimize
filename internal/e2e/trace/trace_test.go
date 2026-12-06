package trace

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/ctx-optimize/internal/e2e/proxy"
	"github.com/muthuishere/ctx-optimize/internal/e2e/tape"
)

var t0 = time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC)

func newB() *Builder {
	return NewBuilder("sc", "claude", "1.0", "script", t0, tape.NewNormalizer("/tmp/ctxe2e-1"))
}

func types(t *Trace) string {
	var s []string
	for _, e := range t.Events {
		s = append(s, e.Type)
	}
	return strings.Join(s, ",")
}

func find(t *Trace, typ string) []Event {
	var out []Event
	for _, e := range t.Events {
		if e.Type == typ {
			out = append(out, e)
		}
	}
	return out
}

func TestBuildOrdersNumbersAndLinks(t *testing.T) {
	b := newB()
	b.Add(Event{Type: "tool.call", Source: SrcNative, ToolCallID: "c1", Tool: "Bash"}, t0.Add(20*time.Millisecond))
	b.Add(Event{Type: "tool.call.requested", Source: SrcProxy, ToolCallID: "c1", Tool: "Bash"}, t0.Add(10*time.Millisecond))
	b.Add(Event{Type: "usage", Source: SrcAudit}, time.Time{}) // a source with no clock
	tr := b.Build()
	if got := types(tr); got != "tool.call.requested,tool.call,usage,tool.correlated" {
		t.Fatalf("order: %s", got)
	}
	for i, e := range tr.Events {
		if e.Seq != i || !strings.HasPrefix(e.EventID, tr.Header.RunID) || e.TraceID != tr.Header.TraceID {
			t.Fatalf("numbering: %+v", e)
		}
	}
	if c := tr.Events[1].Causes; len(c) != 1 || c[0] != 0 {
		t.Fatalf("the native call must be caused by the requested one: %v", c)
	}
	if tr.Events[0].SpanID != tr.Events[1].SpanID || tr.Events[0].ParentSpanID == "" {
		t.Fatal("one tool call, one span, under the agent span")
	}
	if !strings.Contains(tr.Events[2].Attrs["e2e.time"].(string), "unknown") {
		t.Fatal("an event without a clock must say so")
	}
	if tr.Events[1].MonoUs != 20000 {
		t.Fatalf("mono_us=%d", tr.Events[1].MonoUs)
	}
}

func TestPayloadIsBoundedNormalisedAndWithholdsCredentials(t *testing.T) {
	b := newB()
	p, red := b.Payload("/tmp/ctxe2e-1/proj/x "+strings.Repeat("a", 500), 40)
	if p.Bytes != 521 || !p.Truncated || len(p.Preview) != 40 || !strings.HasPrefix(p.Preview, "${ROOT}") || len(red) != 0 {
		t.Fatalf("%+v %v", p, red)
	}
	fake := "sk-" + strings.Repeat("Q", 30) // credential-SHAPED, not a credential
	p, red = b.Payload("key "+fake, 100)
	if strings.Contains(p.Preview, fake) || len(red) != 1 || p.SHA256 == "" {
		t.Fatalf("a credential-shaped value was previewed: %+v %v", p, red)
	}
}

func TestJSONLRoundTrip(t *testing.T) {
	b := newB()
	b.Add(Event{Type: "model.request", Source: SrcProxy, Attrs: map[string]any{"e2e.request_n": 1}}, t0)
	tr := b.Build()
	var buf bytes.Buffer
	if err := tr.WriteJSONL(&buf); err != nil {
		t.Fatal(err)
	}
	back, err := ReadJSONL(bytes.NewReader(append(buf.Bytes(), []byte("{\"seq\":9,\"ty")...))) // truncated last line ignored
	if err != nil || len(back.Events) != 1 || back.Header.Schema != Schema || back.Events[0].Type != "model.request" {
		t.Fatalf("%v %+v", err, back)
	}
	if _, err := ReadJSONL(strings.NewReader("{\"schema\":\"other\"}\n")); err == nil {
		t.Fatal("a non-trace file must be refused")
	}
}

func TestFromProxy(t *testing.T) {
	b := newB()
	b.FromProxy([]proxy.Record{
		{N: 1, Model: true, Wire: "anthropic-messages", ModelName: "m", Status: 200, StartMs: t0.UnixMilli(), DurationMs: 5, Reply: "tool",
			Usage: &proxyUsage, Calls: []proxy.CallRef{{ID: "a", Name: "Bash", Input: `{"command":"echo 1"}`}, {ID: "b", Name: "Read", Input: `{"path":"x.png"}`}}},
		{N: 2, Model: true, Wire: "anthropic-messages", Status: 200, StartMs: t0.UnixMilli() + 10, ToolResultBytes: []int{2, 9}, ToolResults: []string{"1\n", "[image]"},
			ToolResultIDs: []string{"a", "b"}, Images: []wireImage{{ToolResult: 1, MediaType: "image/png", Bytes: 300, SHA256: "s", Width: 96, Height: 64}}},
		{N: 3, Method: "GET", Path: "/v1/models", Status: 200},
	})
	tr := b.Build()
	req := find(tr, "tool.call.requested")
	if len(req) != 2 || req[0].Attrs["e2e.parallel_width"] != 2 || req[1].ToolKind != "read" {
		t.Fatalf("%+v", req)
	}
	del := find(tr, "tool.result.delivered")
	if len(del) != 2 || del[0].ToolCallID != "a" || del[1].Output.Bytes != 9 {
		t.Fatalf("%+v", del)
	}
	im := find(tr, "image.delivered")
	if len(im) != 1 || im[0].Output.Width != 96 || im[0].Attrs["e2e.image_tokens_estimated"] != 8 {
		t.Fatalf("%+v", im)
	}
	if len(find(tr, "net.http")) != 1 {
		t.Fatal("non-model traffic")
	}
	if r := find(tr, "model.response")[0]; r.Attrs["e2e.usage_measurement"] == nil {
		t.Fatal("usage must say how it was measured")
	}
}

func TestFromProxyCorrelatesIdlessResultsByOrder(t *testing.T) {
	b := newB()
	b.FromProxy([]proxy.Record{
		{N: 1, Model: true, Status: 200, Calls: []proxy.CallRef{{ID: "c1", Name: "run_command"}, {ID: "c2", Name: "run_command"}}},
		{N: 2, Model: true, Status: 200, ToolResultBytes: []int{3, 4}, ToolResults: []string{"one", "two!"}},
	})
	del := find(b.Build(), "tool.result.delivered")
	if len(del) != 2 || del[0].ToolCallID != "c1" || del[1].ToolCallID != "c2" || del[0].Attrs["e2e.call_id_by_order"] == nil {
		t.Fatalf("%+v", del)
	}
}

func TestNativeParsers(t *testing.T) {
	cases := map[string]struct {
		out  string
		want string
	}{
		"claude": {`{"type":"system","subtype":"init","session_id":"s","model":"m","tools":["Bash"],"timestamp":"2026-12-06T08:00:00.001Z"}
{"type":"assistant","message":{"model":"m","content":[{"type":"thinking","thinking":"SECRET-REASONING"},{"type":"tool_use","id":"c1","name":"Bash","input":{"command":"ls"}}],"usage":{"input_tokens":3,"output_tokens":1}},"timestamp":"2026-12-06T08:00:00.002Z"}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"c1","content":"a\nb","is_error":true}]},"tool_result_meta":[{"id":"c1","permission_decision":{"behavior":"allow"}}],"timestamp":"2026-12-06T08:00:00.003Z"}
{"type":"assistant","parent_tool_use_id":"c0","message":{"content":[{"type":"text","text":"sub says hi"}]}}
{"type":"result","subtype":"success","duration_ms":9,"total_cost_usd":0.01,"usage":{"input_tokens":3,"output_tokens":1}}`,
			"agent.start,tool.call,usage,tool.result,assistant.message,agent.end"},
		"codex": {`{"type":"thread.started","thread_id":"t"}
{"type":"item.started","item":{"id":"i1","type":"command_execution","command":"ls"}}
{"type":"item.completed","item":{"id":"i1","type":"command_execution","aggregated_output":"x","exit_code":2,"status":"failed"}}
{"type":"item.completed","item":{"id":"i2","type":"agent_message","text":"done"}}
{"type":"turn.completed","usage":{"input_tokens":5,"output_tokens":2}}`, "agent.start,tool.call,tool.result,assistant.message,usage"},
		"copilot": {`{"type":"session.start","timestamp":"2026-12-06T08:00:00.001Z","data":{"sessionId":"s"}}
{"type":"user.message","timestamp":"2026-12-06T08:00:00.002Z","data":{"content":"go"}}
{"type":"tool.execution_start","timestamp":"2026-12-06T08:00:00.003Z","data":{"toolCallId":"c1","toolName":"bash","arguments":{"command":"ls"}}}
{"type":"tool.execution_complete","timestamp":"2026-12-06T08:00:00.004Z","data":{"toolCallId":"c1","success":false,"result":{"content":"no"}}}
{"type":"subagent.started","timestamp":"2026-12-06T08:00:00.005Z","data":{"toolCallId":"c2","agentName":"explore"}}
{"type":"result","timestamp":"2026-12-06T08:00:00.006Z","exitCode":0}`, "agent.start,prompt.user,tool.call,tool.result,subagent.start,agent.end"},
		"opencode": {`{"type":"tool_use","timestamp":1765008000010,"sessionID":"s","part":{"callID":"c1","tool":"bash","state":{"status":"completed","input":{"command":"ls"},"output":"x","time":{"start":1765008000005,"end":1765008000009}}}}
{"type":"text","timestamp":1765008000011,"part":{"text":"ok"}}
{"type":"step_finish","timestamp":1765008000012,"part":{"tokens":{"input":4,"output":1},"cost":0}}`, "tool.call,tool.result,assistant.message,usage"},
		"grok": {`{"type":"system","session_id":"s","model":"g","timestamp_ms":1765008000001}
{"type":"tool_call","subtype":"started","call_id":"c1","timestamp_ms":1765008000002,"tool_call":{"startedAtMs":1765008000002,"shellToolCall":{"args":{"command":"ls"}}}}
{"type":"tool_call","subtype":"completed","call_id":"c1","timestamp_ms":1765008000004,"tool_call":{"startedAtMs":1765008000002,"completedAtMs":1765008000004,"shellToolCall":{"result":{"stdout":"x"}}}}
{"type":"result","duration_ms":5,"usage":{"inputTokens":4,"outputTokens":1},"timestamp_ms":1765008000005}`, "agent.start,tool.call,tool.result,agent.end"},
		"agy": {`{"event":"init","conversation_id":"c","init":{"tools":["a","b"]}}
{"event":"step_update","step_update":{"state":"DONE","step_type":"user_input"}}
{"event":"step_update","step_update":{"state":"RUNNING","step_type":"tool","tool_name":"run_command"}}
{"event":"step_update","step_update":{"state":"DONE","step_type":"tool","tool_name":"run_command","tool_info":{"parameters":{"CommandLine":"ls"}}}}
{"event":"result","result":{"status":"SUCCESS","response":"done","usage":{"input_tokens":4,"output_tokens":1}}}`, "agent.start,prompt.user,tool.call,agent.end"},
	}
	for host, c := range cases {
		t.Run(host, func(t *testing.T) {
			b := NewBuilder("sc", host, "1", "script", t0, nil)
			if n := b.Native(host, []byte(c.out)); n == 0 {
				t.Fatal("nothing parsed")
			}
			tr := b.Build()
			var got []string
			for _, e := range tr.Events {
				got = append(got, e.Type)
				if e.Source != SrcNative || e.Provenance != Observed {
					t.Fatalf("%+v", e)
				}
			}
			if strings.Join(got, ",") != c.want {
				t.Fatalf("got %s\nwant %s", strings.Join(got, ","), c.want)
			}
			var buf bytes.Buffer
			_ = tr.WriteJSONL(&buf)
			if strings.Contains(buf.String(), "SECRET-REASONING") {
				t.Fatal("hidden reasoning must never enter a trace")
			}
		})
	}
	if NewBuilder("sc", "x", "1", "script", t0, nil).Native("devin", []byte("{}")) != 0 {
		t.Fatal("no parser, no events")
	}
}

func TestNativeClaudeDetails(t *testing.T) {
	b := newB()
	b.Native("claude", []byte(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"c1","content":"x","is_error":true}]},"tool_result_meta":[{"id":"c1","permission_decision":{"behavior":"deny"}}]}`+"\n"+
		`{"type":"assistant","parent_tool_use_id":"c0","message":{"content":[{"type":"tool_use","id":"c2","name":"Agent","input":{"subagent_type":"general-purpose","model":"haiku"}}]}}`))
	tr := b.Build()
	r := find(tr, "tool.result")[0]
	if r.Status != "error" || r.Decision != "deny" {
		t.Fatalf("%+v", r)
	}
	c := find(tr, "tool.call")[0]
	if c.Agent.Role != "subagent" || c.Agent.Parent != "c0" || c.ToolKind != "subagent" || c.Attrs["e2e.requested_subagent_type"] != "general-purpose" || c.Attrs["e2e.requested_model"] != "haiku" {
		t.Fatalf("%+v %+v", c, c.Agent)
	}
}

func TestFromHooks(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string, at time.Time) {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(p, at, at)
	}
	write("PreToolUse.aaa", `{"hook_event_name":"PreToolUse","session_id":"s","tool_name":"Bash","tool_use_id":"c1","tool_input":{"command":"ls"}}`, t0.Add(1*time.Millisecond))
	write("PostToolUse.bbb", `{"hook_event_name":"PostToolUse","tool_name":"Bash","tool_use_id":"c1","tool_response":{"stdout":"0123456789"}}`, t0.Add(2*time.Millisecond))
	write("SubagentStart.ccc", `{"hook_event_name":"SubagentStart","agent_id":"ag1","agent_type":"general-purpose"}`, t0.Add(3*time.Millisecond))
	write("postToolUse.ddd", `{"sessionId":"s","toolName":"bash","toolArgs":"{}","toolResult":{"resultType":"failure","textResultForLlm":"boom"}}`, t0.Add(4*time.Millisecond))
	write("junk.eee", "not json", t0.Add(5*time.Millisecond))
	b := newB()
	if n := b.FromHooks(dir); n != 4 {
		t.Fatalf("n=%d", n)
	}
	tr := b.Build()
	if got := types(tr); got != "hook.pre_tool,hook.post_tool,subagent.start,hook.post_tool" {
		t.Fatal(got)
	}
	if e := tr.Events[1]; e.Output.Bytes != 10 || e.ToolCallID != "c1" || e.ToolKind != "shell" {
		t.Fatalf("%+v", e)
	}
	if e := tr.Events[2]; e.Agent == nil || e.Agent.ID != "ag1" || e.Agent.Name != "general-purpose" {
		t.Fatalf("%+v", e.Agent)
	}
	if e := tr.Events[3]; e.Output.Preview != "boom" {
		t.Fatalf("copilot payload: %+v", e.Output)
	}
}

func TestReconcileInfersButNeverClaimsObservation(t *testing.T) {
	dir := t.TempDir()
	png := filepath.Join(dir, "f.png")
	if err := os.WriteFile(png, tinyPNG(), 0o600); err != nil {
		t.Fatal(err)
	}
	b := newB()
	b.Fixture(png)
	b.FromProxy([]proxy.Record{
		{N: 1, Model: true, Status: 200, Calls: []proxy.CallRef{{ID: "c1", Name: "Bash"}, {ID: "c2", Name: "Agent", Input: `{"prompt":"SUB-A: go"}`}}},
		{N: 2, Model: true, Status: 200, Thread: "SUB-A", FirstUserSHA: "x"},
		{N: 3, Model: true, Status: 200, ToolResultBytes: []int{20, 5}, ToolResults: []string{strings.Repeat("y", 20), "spawn"}, ToolResultIDs: []string{"c1", "c2"},
			Images: []wireImage{{ToolResult: 0, MediaType: "image/png", Bytes: 50, SHA256: "other", Width: 2, Height: 2}}},
	})
	b.Add(Event{Type: "hook.post_tool", Source: SrcHook, ToolCallID: "c1", Tool: "Bash", Output: &Payload{Bytes: 100}}, t0)
	tr := b.Build()
	tf := find(tr, "tool.output.transformed")
	if len(tf) != 1 || tf[0].Provenance != Inferred || tf[0].Attrs["e2e.bytes_saved"] != 80 || tf[0].Attrs["e2e.tokens_saved_estimated"] != 20 {
		t.Fatalf("%+v", tf)
	}
	ic := find(tr, "image.compare")
	if len(ic) != 1 || ic[0].Provenance != Inferred || ic[0].Attrs["e2e.transformed"] != true || ic[0].Input.Width != 3 {
		t.Fatalf("%+v", ic)
	}
	sa := find(tr, "subagent.start")
	if len(sa) != 1 || sa[0].Provenance != Inferred || sa[0].Agent.Parent != "c2" {
		t.Fatalf("%+v", sa)
	}
	for _, e := range tr.Events {
		if e.Type == "model.request" && e.Agent != nil && e.Agent.Name == "SUB-A" && e.Agent.Parent != "c2" {
			t.Fatal("the subagent conversation must hang under the call that spawned it")
		}
	}
	if !strings.Contains(tr.Tree(), "subagent SUB-A") {
		t.Fatal(tr.Tree())
	}
	if len(Check(tr, Expect{})) != 0 {
		t.Fatal(Check(tr, Expect{}))
	}
	tr.Events[0].Type, tr.Events[0].Provenance = "tool.output.transformed", Observed
	if f := Check(tr, Expect{}); len(f) != 1 || !strings.Contains(f[0], "can only be inferred") {
		t.Fatal(f)
	}
}

func TestMislabelIsCheckedBothWays(t *testing.T) {
	cases := []struct {
		e    Event
		want string
	}{
		{Event{Type: "subagent.start", Source: SrcProxy, Provenance: Observed}, "can only be inferred"},
		{Event{Type: "tool.correlated", Source: SrcHarness, Provenance: Observed}, "can only be inferred"},
		{Event{Type: "image.compare", Source: SrcHarness, Provenance: Observed}, "can only be inferred"},
		{Event{Type: "model.request", Source: SrcProxy, Provenance: Inferred}, "can only be observed"},
		{Event{Type: "hook.pre_tool", Source: SrcHook, Provenance: Inferred}, "can only be observed"},
		{Event{Type: "tool.call", Source: SrcNative, Provenance: Inferred}, "can only be observed"},
		{Event{Type: "compress.decision", Source: SrcAudit, Provenance: Inferred}, "can only be observed"},
		{Event{Type: "subagent.start", Source: SrcHook, Provenance: Observed}, ""},
		{Event{Type: "subagent.start", Source: SrcProxy, Provenance: Inferred}, ""},
	}
	for _, c := range cases {
		f := Mislabeled(&Trace{Events: []Event{c.e}})
		if (c.want == "") != (len(f) == 0) || (c.want != "" && !strings.Contains(f[0], c.want)) {
			t.Errorf("%s/%s/%s: %v", c.e.Type, c.e.Source, c.e.Provenance, f)
		}
	}
}

func TestHookSubagentIsTiedToItsSpawningCall(t *testing.T) {
	b := newB()
	b.Native("claude", []byte(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"c1","content":"Async agent launched. agentId: a15d9b8c698f40272 (internal)"}]}}`))
	b.Add(Event{Type: "subagent.start", Source: SrcHook, Agent: &Agent{Role: "subagent", ID: "a15d9b8c698f40272", Name: "general-purpose"}}, t0)
	b.Add(Event{Type: "tool.call", Source: SrcNative, ToolCallID: "c9", Agent: &Agent{Role: "subagent", Parent: "c1"}}, t0)
	tr := b.Build()
	s := find(tr, "subagent.start")[0]
	if s.Agent.Parent != "c1" || s.Attrs["e2e.parent_inferred_from"] == nil || s.SpanID != find(tr, "tool.call")[0].ParentSpanID {
		t.Fatalf("%+v %+v", s, s.Agent)
	}
}

func TestCheck(t *testing.T) {
	b := newB()
	b.FromProxy([]proxy.Record{
		{N: 1, Model: true, Status: 200, Calls: []proxy.CallRef{{ID: "c1", Name: "Bash"}}},
		{N: 2, Model: true, Status: 200, ToolResultBytes: []int{3}, ToolResults: []string{"abc"}, ToolResultIDs: []string{"c1"}},
	})
	b.Add(Event{Type: "tool.call", Source: SrcNative, ToolCallID: "c1", Tool: "Bash", ToolKind: "shell"}, t0.Add(time.Second))
	ok := b.Build()
	three := 3
	pass := Expect{NoUnexpectedTools: true, Sources: []string{"proxy", "native"},
		Require:  []Match{{Type: "tool.*", Min: 3}, {Type: "tool.result.delivered", Contains: "ab", MaxBytes: &three}},
		Sequence: []Match{{Type: "model.request"}, {Type: "tool.call.requested", ToolKind: "shell"}, {Type: "tool.result.delivered"}},
		Forbid:   []Match{{Type: "subagent.start"}}}
	if f := Check(ok, pass); len(f) != 0 {
		t.Fatal(f)
	}
	fails := Check(ok, Expect{Require: []Match{{Type: "image.delivered"}}, Forbid: []Match{{Tool: "Bash"}},
		Sequence: []Match{{Type: "tool.result.delivered"}, {Type: "tool.call.requested"}}, Sources: []string{"hook"}})
	if len(fails) != 4 {
		t.Fatalf("%d: %v", len(fails), fails)
	}
	// a host that ran a tool the model never asked for, and a call never delivered
	b2 := newB()
	b2.FromProxy([]proxy.Record{{N: 1, Model: true, Status: 200, Calls: []proxy.CallRef{{ID: "c1", Name: "Bash"}}}})
	b2.Add(Event{Type: "tool.call", Source: SrcNative, ToolCallID: "rogue", Tool: "Bash"}, t0)
	f := Check(b2.Build(), Expect{NoUnexpectedTools: true})
	if len(f) != 2 || !strings.Contains(strings.Join(f, "|"), "unexpected tool call") || !strings.Contains(strings.Join(f, "|"), "never reached the model") {
		t.Fatal(f)
	}
}

func TestCoverageAndMatrix(t *testing.T) {
	b := newB()
	b.FromProxy([]proxy.Record{{N: 1, Model: true, Status: 200, Fault: "429", Calls: []proxy.CallRef{{ID: "a", Name: "Bash"}, {ID: "b", Name: "Bash"}}}})
	b.Add(Event{Type: "hook.pre_tool", Source: SrcHook, ToolCallID: "a", Tool: "Bash"}, t0)
	tr := b.Build()
	cov := tr.Coverage()
	if strings.Join(cov["hook.pre"], ",") != "hook" || strings.Join(cov["parallel"], ",") != "proxy" || strings.Join(cov["fault"], ",") != "proxy" {
		t.Fatalf("%v", cov)
	}
	if cov["image"] != nil || cov["decision"] != nil && strings.Join(cov["decision"], ",") != "hook" {
		t.Fatalf("overclaim: %v", cov)
	}
	fx := newB()
	fx.Add(Event{Type: "image.fixture", Source: SrcHarness}, t0)
	fx.Add(Event{Type: "net.egress.denied", Source: SrcHarness, Decision: "deny"}, t0)
	fx.Add(Event{Type: "agent.process.end", Source: SrcHarness}, t0)
	if c := fx.Build().Coverage(); c["image"] != nil || c["decision"] != nil || c["lifecycle"] != nil || c["process"] == nil {
		t.Fatalf("the harness's own fixture/egress/process must not count as host coverage: %v", c)
	}
	col := Column{Host: "claude", NoSource: map[string]string{"cost": "never reported"}}
	col.Merge(tr)
	m := Matrix([]Column{col, {Host: "devin", Unsupported: "login gate"}})
	for _, want := range []string{"| hook.pre | observed: hook | unsupported |", "| cost | unsupported (never reported) | unsupported |", "| image | not seen |", "MOCK model"} {
		if !strings.Contains(m, want) {
			t.Fatalf("missing %q in\n%s", want, m)
		}
	}
}

func TestToolKind(t *testing.T) {
	for name, want := range map[string]string{"Bash": "shell", "exec_command": "shell", "run_command": "shell", "Read": "read", "view_image": "read", "read_file": "read",
		"Agent": "subagent", "task": "subagent", "spawn_subagent": "subagent", "multi_agent_v1": "subagent", "mcp__x__y": "mcp", "Skill": "skill", "Edit": "edit", "Grep": "search"} {
		if got := ToolKind(name); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}
