package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Payload shape captured from devin 3000.15.14: tool "exec", tool_response
// {success, output, error[, overflow_path]}, output wrapped as
// "Output from command in shell <id>:\n<body>\n\nExit code: N".

func devinPayload(cmd, output string, extra map[string]any) string {
	resp := map[string]any{"success": true, "output": output, "error": nil}
	for k, v := range extra {
		resp[k] = v
	}
	b, _ := json.Marshal(map[string]any{"hook_event_name": "PostToolUse", "tool_name": "exec",
		"tool_input": map[string]any{"command": cmd}, "tool_response": resp,
		"tool_use_id": "call-1", "session_id": "s", "prompt_id": "p"})
	return string(b)
}

func devinWrap(body string, code string) string {
	return "Output from command in shell c2f130:\n" + body + "\n\nExit code: " + code
}

func devinReplacement(t *testing.T, out string) map[string]any {
	t.Helper()
	var r struct {
		HookSpecificOutput struct {
			HookEventName     string         `json:"hookEventName"`
			UpdatedToolOutput map[string]any `json:"updatedToolOutput"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.HookSpecificOutput.HookEventName != "PostToolUse" {
		t.Fatalf("not a PostToolUse replacement: %q", out)
	}
	return r.HookSpecificOutput.UpdatedToolOutput
}

func artifactOf(t *testing.T, preview string) string {
	t.Helper()
	for _, l := range strings.Split(preview, "\n") {
		if strings.HasPrefix(l, "Original: ") {
			return strings.TrimPrefix(l, "Original: ")
		}
	}
	t.Fatalf("no Original: line in %q", preview)
	return ""
}

func TestPostToolCompressesDevinExec(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	body := manyLines(600)
	r := devinReplacement(t, runHook(t, devinPayload("make", devinWrap(body, "0"), nil), "post-tool"))
	o, _ := r["output"].(string)
	if !strings.Contains(o, "40 | ERROR: Compilation failed") || !strings.Contains(o, "exit status: 0") {
		t.Fatalf("not compressed:\n%s", o)
	}
	if r["success"] != true || r["error"] != nil || len(r) != 3 {
		t.Fatalf("must keep Devin's own shape {success, output, error}: %v", r)
	}
	b, err := os.ReadFile(artifactOf(t, o))
	if err != nil || string(b) != body {
		t.Fatal("artifact must hold exactly the command body, without Devin's wrapper")
	}
}

func TestPostToolDevinKeepsFailingExitCode(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	r := devinReplacement(t, runHook(t, devinPayload("make", devinWrap(manyLines(600), "2"), nil), "post-tool"))
	if o, _ := r["output"].(string); !strings.Contains(o, "exit status: 2") {
		t.Fatalf("real exit code lost:\n%s", o)
	}
}

func TestPostToolDevinReadsOverflowFile(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	full := manyLines(20000)
	dir := filepath.Join(tmp, "devin-overflows-501", "shell-x")
	os.MkdirAll(dir, 0o755)
	of := filepath.Join(dir, "content.txt")
	os.WriteFile(of, []byte(full), 0o644)
	view := "Output from command in shell x. The full terminal output is being written live to " + of +
		"; read or grep it. Preview:\n<file-view>\n" + strings.Repeat("1|1\n", 3000) + "</file-view>\n\nExit code: 1"
	r := devinReplacement(t, runHook(t, devinPayload("make", view, map[string]any{"overflow_path": of}), "post-tool"))
	o, _ := r["output"].(string)
	if !strings.Contains(o, "exit status: 1") {
		t.Fatalf("exit code lost:\n%s", o)
	}
	if _, ok := r["overflow_path"]; ok {
		t.Error("overflow_path must not be passed back")
	}
	b, err := os.ReadFile(artifactOf(t, o))
	if err != nil || string(b) != full {
		t.Fatal("artifact must be the full overflow text")
	}
}

func TestPostToolDevinOverflowGuards(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	full := manyLines(5000)
	outside := filepath.Join(t.TempDir(), "content.txt")
	os.WriteFile(outside, []byte(full), 0o644)
	wrongDir := filepath.Join(tmp, "other", "content.txt")
	os.MkdirAll(filepath.Dir(wrongDir), 0o755)
	os.WriteFile(wrongDir, []byte(full), 0o644)
	od := filepath.Join(tmp, "devin-overflows-501", "s")
	os.MkdirAll(od, 0o755)
	link := filepath.Join(od, "link.txt")
	os.Symlink(outside, link)
	bad := filepath.Join(od, "bad.txt")
	os.WriteFile(bad, []byte("ok\n\xff\xfe\n"+full), 0o644)
	sub := filepath.Join(od, "adir")
	os.MkdirAll(sub, 0o755)
	for name, p := range map[string]string{
		"outside tmp":     outside,
		"not devin dir":   wrongDir,
		"symlink escapes": link,
		"invalid utf8":    bad,
		"directory":       sub,
		"missing":         filepath.Join(od, "nope.txt"),
		"dotdot":          filepath.Join(od, "..", "..", "other", "content.txt"),
	} {
		view := "Output from command in shell x. The full terminal output is being written live to " + p +
			"; read it. Preview:\n" + strings.Repeat("preview line\n", 3000) + "\n\nExit code: 0"
		if out := runHook(t, devinPayload("make", view, map[string]any{"overflow_path": p}), "post-tool"); out != "" {
			t.Errorf("%s: must pass through untouched, got %q", name, out[:min(len(out), 120)])
		}
	}
}

func TestPostToolDevinOverflowNeedsDevinHeader(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	of := filepath.Join(tmp, "devin-overflows-501", "s", "content.txt")
	os.MkdirAll(filepath.Dir(of), 0o755)
	os.WriteFile(of, []byte(manyLines(5000)), 0o644)
	// overflow_path present but the output does not name it: unexpected shape.
	if out := runHook(t, devinPayload("make", devinWrap(manyLines(3000), "0"), map[string]any{"overflow_path": of}), "post-tool"); out != "" {
		t.Fatal("an overflow_path the output does not name must pass through")
	}
}

func TestPostToolDevinPassesThrough(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	big := manyLines(600)
	cases := map[string]string{
		"small":            devinPayload("ls", devinWrap("a\nb", "0"), nil),
		"own command":      devinPayload("ctx-optimize query x", devinWrap(big, "0"), nil),
		"artifact read":    devinPayload("cat "+filepath.Join(root, "artifacts", "a.txt"), devinWrap(big, "0"), nil),
		"no exit trailer":  devinPayload("make", "Output from command in shell a:\n"+big, nil),
		"no header":        devinPayload("make", big+"\n\nExit code: 0", nil),
		"success false":    `{"tool_name":"exec","tool_input":{"command":"make"},"tool_response":{"success":false,"output":` + mustJSON(devinWrap(big, "0")) + `,"error":"boom"}}`,
		"error set":        devinPayload("make", devinWrap(big, "0"), map[string]any{"error": "x"}),
		"error object":     devinPayload("make", devinWrap(big, "0"), map[string]any{"error": map[string]any{"code": 1}}),
		"output not text":  `{"tool_name":"exec","tool_input":{"command":"make"},"tool_response":{"success":true,"output":5}}`,
		"bash-shaped exec": `{"tool_name":"exec","tool_input":{"command":"make"},"tool_response":{"stdout":"x"}}`,
	}
	for name, payload := range cases {
		if out := runHook(t, payload, "post-tool"); out != "" {
			t.Errorf("%s: must pass through, got %q", name, out[:min(len(out), 120)])
		}
	}
	// Already compressed: feed a replacement back in.
	r := devinReplacement(t, runHook(t, devinPayload("make", devinWrap(big, "0"), nil), "post-tool"))
	o, _ := r["output"].(string)
	if out := runHook(t, devinPayload("make", devinWrap(o+strings.Repeat("pad line\n", 600), "0"), nil), "post-tool"); out != "" {
		t.Error("already-compressed output must pass through")
	}
}

func mustJSON(s string) string { b, _ := json.Marshal(s); return string(b) }
