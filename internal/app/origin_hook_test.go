package app

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// fixturePayload is a captured Claude Code payload with its placeholder content
// replaced by values a test needs.
func fixturePayload(t *testing.T, name string, edit func(p map[string]any)) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/hook_origin/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var p map[string]any
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	edit(p)
	b, _ := json.Marshal(p)
	return string(b)
}

// A script parses what it reads: a preview in place of the data breaks it
// (ADR 2026-12-22-script-internal-tool-output).
func TestScriptInternalResultsPassThrough(t *testing.T) {
	big := manyLines(3000)
	bash := func(p map[string]any) { p["tool_response"].(map[string]any)["stdout"] = big }
	read := func(p map[string]any) {
		p["tool_response"] = map[string]any{"type": "text", "file": map[string]any{"filePath": "/work/repo/file", "content": big}}
	}
	for _, c := range []struct {
		fixture string
		edit    func(map[string]any)
		script  bool
	}{
		{"claude-script-bash-post", bash, true},
		{"claude-script-subagent-bash-post", bash, true},
		{"claude-script-read-post", read, true},
		{"claude-direct-bash-post", bash, false},
		{"claude-direct-read-post", read, false},
	} {
		root := t.TempDir()
		t.Setenv("CTX_OPTIMIZE_STORE", root)
		out := runHook(t, fixturePayload(t, c.fixture, c.edit), "post-tool")
		ev := statsEvents(t, root)
		if len(ev) != 1 {
			t.Fatalf("%s: want one row, got %+v", c.fixture, ev)
		}
		if c.script {
			if out != "" || ev[0].Reason != "script-internal" || ev[0].Origin != "script" || ev[0].Outcome != "passthrough" || ev[0].BytesOut != ev[0].BytesShown {
				t.Errorf("%s: want an untouched script-internal result, got %d bytes of reply and %+v", c.fixture, len(out), ev[0])
			}
			continue
		}
		if !strings.Contains(out, "updatedToolOutput") || ev[0].Origin != "direct" || ev[0].Outcome != "compressed" {
			t.Errorf("%s: want a compressed direct result, got %d bytes of reply and %+v", c.fixture, len(out), ev[0])
		}
	}
}

func TestShuntNeverDeniesAScript(t *testing.T) {
	e := newShuntEnv(t)
	big := e.file(t, "big.go", 900)
	script := map[string]any{"tool_use_id": "repl_1"}
	wantPass(t, "script Read", e.call(t, "Read", map[string]any{"file_path": big}, script))
	wantPass(t, "script cat", e.call(t, "Bash", map[string]any{"command": "cat " + big}, script))
	ev := statsEvents(t, e.store)
	if len(ev) != 2 || ev[0].Reason != "script-internal" || ev[0].Origin != "script" || ev[1].Reason != "script-internal" {
		t.Fatalf("want two script-internal shunt rows, got %+v", ev)
	}
	// and the script's read did not use up the one denial of a later direct read
	wantDeny(t, e.call(t, "Read", map[string]any{"file_path": big}, map[string]any{"tool_use_id": "toolu_1"}))
}
