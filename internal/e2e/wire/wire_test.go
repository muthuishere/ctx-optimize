package wire

import (
	"strings"
	"testing"
)

func TestParseAnthropic(t *testing.T) {
	body := `{"model":"m","stream":true,"tools":[{"name":"Bash","input_schema":{"properties":{"command":{"type":"string"}}}}],
	"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{}}]},
	{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"A"},{"type":"text","text":"B"}]}]}]}`
	rq, err := Parse("/v1/messages", []byte(body))
	if err != nil || rq.Wire != Anthropic || !rq.Stream || len(rq.Tools) != 1 || rq.Tools[0].Schema == nil || len(rq.ToolResults) != 1 || rq.ToolResults[0] != "AB" || rq.NMessages != 3 {
		t.Fatalf("%v %+v", err, rq)
	}
	if k := Key("POST", "/v1/messages", rq, false); k != "POST /v1/messages tools=true tool_results=1" {
		t.Fatal(k)
	}
}

func TestParseResponsesAndChat(t *testing.T) {
	r := `{"model":"m","stream":true,"tools":[{"type":"function","name":"exec_command","parameters":{"properties":{"cmd":{"type":"string"}}}}],
	"input":[{"type":"message"},{"type":"function_call","call_id":"c"},{"type":"function_call_output","call_id":"c","output":"OUT"}]}`
	rq, err := Parse("/v1/responses", []byte(r))
	if err != nil || rq.Wire != Responses || rq.Tools[0].Name != "exec_command" || rq.ToolResults[0] != "OUT" {
		t.Fatalf("%v %+v", err, rq)
	}
	c := `{"model":"m","tools":[{"type":"function","function":{"name":"sh","parameters":{}}}],"messages":[{"role":"user","content":"x"},{"role":"tool","content":"R"}]}`
	rq, err = Parse("/v1/chat/completions", []byte(c))
	if err != nil || rq.Wire != Chat || rq.Tools[0].Name != "sh" || rq.ToolResults[0] != "R" {
		t.Fatalf("%v %+v", err, rq)
	}
	if _, err := Parse("/v1/messages", []byte("not json")); err == nil {
		t.Fatal("non-JSON must error")
	}
}

func TestKeyForNonModelAndWebsocket(t *testing.T) {
	if k := Key("GET", "/v1/responses", Request{}, true); k != "GET /v1/responses upgrade=websocket" {
		t.Fatal(k)
	}
	if IsModelCall("GET", "/v1/messages") || !IsModelCall("POST", "/v1/messages") || IsModelCall("POST", "/v1/messages/count_tokens") {
		t.Fatal("IsModelCall")
	}
}

func TestEventsAreWellFormedPerWire(t *testing.T) {
	turn := Turn{Calls: []Call{{ID: "c1", Name: "Bash", Input: map[string]any{"command": "ls"}}}}
	for _, k := range []Kind{Anthropic, Responses, Chat} {
		ev := Events(k, "id1", "m", turn, Usage{In: 11, Out: 7})
		all := strings.Join(ev, "")
		for _, e := range ev {
			if !strings.HasSuffix(e, "\n\n") {
				t.Fatalf("%s: event does not end with a blank line: %q", k, e)
			}
		}
		if !strings.Contains(all, "c1") || !strings.Contains(all, "ls") {
			t.Fatalf("%s: tool call missing: %s", k, all)
		}
		if u, ok := ScanUsage(all); !ok || u.In != 11 {
			t.Fatalf("%s: usage not readable back: %+v %v", k, u, ok)
		}
	}
}

func TestScanUsageFirstInLastOut(t *testing.T) {
	u, ok := ScanUsage(`{"usage":{"input_tokens":101,"output_tokens":1}} {"usage":{"output_tokens":7}}`)
	if !ok || u.In != 101 || u.Out != 7 {
		t.Fatalf("%+v", u)
	}
}

// Shapes measured from Antigravity CLI 1.5.25 in gateway mode (2026-12-06).
func TestGeminiParseAndEvents(t *testing.T) {
	path := "/v1beta/models/gemini-3.1-pro-preview:streamGenerateContent"
	if Detect(path) != Gemini || !IsModelCall("POST", path) {
		t.Fatal("gemini path not detected")
	}
	body := []byte(`{"contents":[{"role":"user","parts":[{"text":"go"}]},{"role":"model","parts":[{"functionCall":{"name":"run_command","args":{}}}]},{"role":"user","parts":[{"functionResponse":{"name":"run_command","response":{"output":"hi\n"}}}]}],
	  "tools":[{"functionDeclarations":[{"name":"run_command","parameters":{"type":"OBJECT","properties":{"CommandLine":{"type":"STRING"}}}},{"name":"view_file","parameters":{"type":"OBJECT"}}]}]}`)
	rq, err := Parse(path, body)
	if err != nil || rq.Model != "gemini-3.1-pro-preview" || !rq.Stream || len(rq.Tools) != 2 || rq.Tools[0].Name != "run_command" ||
		len(rq.ToolResults) != 1 || rq.ToolResults[0] != "hi\n" || rq.NMessages != 3 || rq.Side {
		t.Fatalf("%+v %v", rq, err)
	}
	ev := Events(Gemini, "r1", "m", Turn{Calls: []Call{{ID: "c1", Name: "run_command", Input: map[string]any{"CommandLine": "echo hi"}}}}, Usage{In: 101, Out: 7})
	if len(ev) != 1 || !strings.HasPrefix(ev[0], "data: ") || !strings.Contains(ev[0], `"functionCall":{"args":{"CommandLine":"echo hi"},"id":"c1","name":"run_command"}`) {
		t.Fatalf("%q", ev)
	}
	if u, ok := ScanUsage(ev[0]); !ok || u.In != 101 || u.Out != 7 {
		t.Fatalf("usage %+v %v", u, ok)
	}
	if b := string(JSONBody(Gemini, "r1", "m", Turn{Text: "done"}, Usage{In: 1, Out: 2})); !strings.Contains(b, `"text":"done"`) {
		t.Fatal(b)
	}
}

// A side call (title/summary) offers at most one tool; faults count agent-loop requests only.
func TestSideCalls(t *testing.T) {
	for body, side := range map[string]bool{
		`{"model":"m","messages":[]}`: true,
		`{"model":"m","input":[],"tools":[{"type":"function","name":"session_title"}],"tool_choice":"auto"}`: true,
		`{"model":"m","messages":[],"tools":[{"name":"Bash"},{"name":"Read"}]}`:                              false,
	} {
		if rq, _ := Parse("/v1/messages", []byte(body)); rq.Side != side {
			t.Errorf("%s: side=%v", body, rq.Side)
		}
	}
}
