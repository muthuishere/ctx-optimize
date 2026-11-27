package app

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func preTool(t *testing.T, store string, payload map[string]any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(payload)
	var out bytes.Buffer
	_ = cmdHook([]string{"pre-tool", "--store", store}, &out, bytes.NewReader(b))
	if out.Len() == 0 {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(out.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	return m["hookSpecificOutput"].(map[string]any)
}

func TestPreToolTeeKeepsFullOutputExitAndCwd(t *testing.T) {
	store := t.TempDir()
	h := preTool(t, store, map[string]any{"tool_name": "Bash", "tool_use_id": "toolu_01ABC", "tool_input": map[string]any{"command": "cd /tmp && seq 1 20000; false", "description": "x"}})
	if h == nil {
		t.Fatal("no rewrite")
	}
	in := h["updatedInput"].(map[string]any)
	if in["description"] != "x" {
		t.Fatal("other input fields lost")
	}
	cmd := in["command"].(string)
	if unwrapTee(cmd) != "cd /tmp && seq 1 20000; false" {
		t.Fatalf("unwrap: %q", unwrapTee(cmd))
	}
	for _, sh := range []string{"bash", "zsh", "sh"} {
		if _, err := exec.LookPath(sh); err != nil {
			continue
		}
		out, err := exec.Command(sh, "-c", cmd+"; echo; pwd").CombinedOutput()
		_ = err
		s := string(out)
		if !strings.Contains(s, "\n10000\n") || !strings.Contains(s, "/tmp") && !strings.Contains(s, "/private/tmp") {
			t.Fatalf("%s: output or cwd lost:\n%.200s", sh, s)
		}
		code := exec.Command(sh, "-c", cmd).Run()
		if code == nil {
			t.Fatalf("%s: exit status lost (false must fail)", sh)
		}
	}
	tp := teePath(store, "toolu_01ABC")
	b, err := os.ReadFile(tp)
	if err != nil || !strings.Contains(string(b), "\n19999\n") {
		t.Fatalf("tee file lacks full output: %v", err)
	}
	if st, _ := os.Stat(tp); st.Mode().Perm() != 0o600 {
		t.Fatalf("tee mode %v", st.Mode().Perm())
	}
	// PostToolUse with only a head: the preview must point at the FULL original.
	post, _ := json.Marshal(map[string]any{"tool_name": "Bash", "tool_use_id": "toolu_01ABC", "tool_input": map[string]any{"command": cmd},
		"tool_response": map[string]any{"stdout": "1\n2\n3\n", "stderr": "", "interrupted": false, "isImage": false}})
	var out bytes.Buffer
	_ = cmdHook([]string{"post-tool", "--store", store}, &out, bytes.NewReader(post))
	if !strings.Contains(out.String(), "read-lines") {
		t.Fatalf("no compression from the full text: %s", out.String())
	}
	if _, err := os.Stat(tp); err == nil {
		t.Fatal("tee file not removed")
	}
	ents, _ := os.ReadDir(store + "/artifacts")
	found := false
	for _, e := range ents {
		if b, _ := os.ReadFile(store + "/artifacts/" + e.Name()); strings.Contains(string(b), "\n19999\n") {
			found = true
		}
	}
	if !found {
		t.Fatal("artifact is not the full output")
	}
}

func TestPreToolPassThrough(t *testing.T) {
	store := t.TempDir()
	for _, p := range []map[string]any{
		{"tool_name": "Read", "tool_use_id": "a", "tool_input": map[string]any{"file_path": "x"}},
		{"tool_name": "Bash", "tool_use_id": "b", "tool_input": map[string]any{"command": "ctx-optimize query x"}},
		{"tool_name": "Bash", "tool_use_id": "c", "tool_input": map[string]any{"command": "npm run dev", "run_in_background": true}},
		{"tool_name": "Bash", "tool_use_id": "d", "tool_input": map[string]any{"command": "make || exit 1"}},
		{"tool_name": "Bash", "tool_use_id": "../../e", "tool_input": map[string]any{"command": "ls"}},
	} {
		if h := preTool(t, store, p); h != nil && p["tool_use_id"] != "../../e" {
			t.Fatalf("rewrote %v", p)
		} else if h != nil {
			if !strings.Contains(h["updatedInput"].(map[string]any)["command"].(string), "tee-e.txt") {
				t.Fatal("unsanitized id")
			}
		}
	}
}
