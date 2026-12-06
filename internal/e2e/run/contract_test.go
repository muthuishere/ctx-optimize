package run

import (
	"context"
	"strings"
	"testing"
)

func TestExpandPayload(t *testing.T) {
	b, err := ExpandPayload(map[string]any{"cwd": "${ROOT}/proj", "id": "${UUID:7}", "out": map[string]any{"s": "${LINES:3}"}, "n": 5, "l": []any{"${LINES:1}"}}, "/tmp/r")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`"cwd":"/tmp/r/proj"`, `"id":"00000000-0000-4000-8000-000000000007"`, `"s":"1\n2\n3\n"`, `"n":5`, `"l":["1\n"]`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in %s", want, s)
		}
	}
}

func TestContractParseValidation(t *testing.T) {
	if _, err := ParseContract([]byte(`{"schema":"e2e.contract/v9","name":"x"}`)); err == nil {
		t.Fatal("v9 accepted")
	}
	if _, err := ParseContract([]byte(`{"schema":"e2e.contract/v1","name":"x"}`)); err == nil {
		t.Fatal("incomplete contract accepted")
	}
}

// cat echoes the payload, so the expectations below are checked against a known stdout.
func contractFor(t *testing.T, expect string) Contract {
	t.Helper()
	c, err := ParseContract([]byte(`{"schema":"e2e.contract/v1","name":"c","host":"claude","host_version":"1","event":"PostToolUse","argv":["cat"],
	  "payload":{"hook_event_name":"PostToolUse","tool_response":{"stdout":"${LINES:50}"}},"expect":` + expect + `}`))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRunContractPassesAndFailsOnTheExpectation(t *testing.T) {
	o := Options{TmpParent: t.TempDir()}
	ok := contractFor(t, `{"exit_code":0,"stdout_empty":false,"stdout_json":[{"path":"hook_event_name","equals":"PostToolUse"},{"path":"tool_response.stdout","contains":"50"}]}`)
	if r := RunContract(context.Background(), ok, o); !r.Pass {
		t.Fatalf("%v", r.Failures)
	}
	for name, exp := range map[string]string{
		"empty":    `{"stdout_empty":true}`,
		"exit":     `{"exit_code":3}`,
		"equals":   `{"stdout_json":[{"path":"hook_event_name","equals":"Nope"}]}`,
		"contains": `{"stdout_json":[{"path":"tool_response.stdout","contains":"999"}]}`,
		"max":      `{"stdout_json":[{"path":"tool_response.stdout","max_bytes":10}]}`,
		"nopath":   `{"stdout_json":[{"path":"tool_response.missing","contains":"x"}]}`,
		"bytes":    `{"stdout_max_bytes":10}`,
		"check":    `{"checks":["nope"]}`,
	} {
		if r := RunContract(context.Background(), contractFor(t, exp), o); r.Pass {
			t.Errorf("%s: a violated expectation passed", name)
		}
	}
}

func TestContractSetupFailureAndUnknownHook(t *testing.T) {
	c := contractFor(t, `{}`)
	c.Setup = []string{"missing"}
	if r := RunContract(context.Background(), c, Options{TmpParent: t.TempDir()}); r.Pass || !strings.Contains(strings.Join(r.Failures, ""), "not registered") {
		t.Fatalf("%v", r.Failures)
	}
}
