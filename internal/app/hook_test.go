package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Payload shapes below are the ones captured from real hosts: Claude Code
// 2.1.332 (Bash tool_response {stdout, stderr, interrupted, isImage, ...}) and
// Devin 3000.15.14 (tool "exec", tool_response {success, output, error}; see hook_devin_test.go).

func claudeBashPayload(cmd, stdout, stderr string, extra map[string]any) string {
	resp := map[string]any{"stdout": stdout, "stderr": stderr, "interrupted": false, "isImage": false, "noOutputExpected": false}
	for k, v := range extra {
		resp[k] = v
	}
	b, _ := json.Marshal(map[string]any{
		"session_id": "s", "cwd": "/x", "hook_event_name": "PostToolUse", "tool_name": "Bash",
		"tool_input": map[string]any{"command": cmd, "description": "d"}, "tool_response": resp, "tool_use_id": "t",
	})
	return string(b)
}

// runHook runs a hook with the compression switches ON (the product default is
// off — ADR 2026-11-29-switches-default-off): it seeds {"all":"on"} into the
// store's global config unless the test set "all" itself. Tests of the
// default itself use runHookDefault.
func runHook(t *testing.T, payload string, args ...string) string {
	t.Helper()
	seedAllOn(os.Getenv("CTX_OPTIMIZE_STORE"))
	return runHookDefault(t, payload, args...)
}

func seedAllOn(root string) {
	if root == "" {
		return
	}
	cfg := filepath.Join(root, "config.json")
	m := map[string]any{}
	if b, err := os.ReadFile(cfg); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	_, setAll := m["all"]
	_, setAudit := m["compress_audit"]
	if !setAll || !setAudit {
		if !setAll {
			m["all"] = "on"
		}
		if !setAudit { // existing tests assert rows; the audit switch is its own (default-off) key
			m["compress_audit"] = "on"
		}
		os.MkdirAll(root, 0o755)
		b, _ := json.MarshalIndent(m, "", "  ")
		os.WriteFile(cfg, b, 0o644)
	}
}

// runHookDefault runs a hook against whatever config the test set up (none = the dark default).
func runHookDefault(t *testing.T, payload string, args ...string) string {
	t.Helper()
	seedAuditOn(os.Getenv("CTX_OPTIMIZE_STORE")) // rows are asserted by the callers; audit has its own tests (runHookRaw)
	return runHookRaw(t, payload, args...)
}

// seedAuditOn sets compress_audit=on in the store's global config unless the test set it.
func seedAuditOn(root string) {
	if root == "" {
		return
	}
	cfg := filepath.Join(root, "config.json")
	m := map[string]any{}
	if b, err := os.ReadFile(cfg); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	if _, set := m["compress_audit"]; !set {
		m["compress_audit"] = "on"
		os.MkdirAll(root, 0o755)
		b, _ := json.MarshalIndent(m, "", "  ")
		os.WriteFile(cfg, b, 0o644)
	}
}

// runHookRaw runs a hook against exactly the config the test wrote (no seeding at all).
func runHookRaw(t *testing.T, payload string, args ...string) string {
	t.Helper()
	rc, out, errb := runWithStdin(t, payload, append([]string{"hook"}, args...)...)
	if rc != 0 || errb != "" {
		t.Fatalf("a hook must never fail the host: rc=%d stderr=%q", rc, errb)
	}
	return out
}

func manyLines(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		if i == 40 {
			b.WriteString("ERROR: Compilation failed\n")
			continue
		}
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}

func TestPostToolCompressesClaudeBashResult(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	orig := manyLines(600)
	out := runHook(t, claudeBashPayload("go build ./...", orig, "", map[string]any{"bashEditDiff": nil}), "post-tool")
	var r struct {
		HookSpecificOutput struct {
			HookEventName     string         `json:"hookEventName"`
			UpdatedToolOutput map[string]any `json:"updatedToolOutput"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("not JSON: %q", out)
	}
	h := r.HookSpecificOutput
	if h.HookEventName != "PostToolUse" {
		t.Fatal("wrong event name")
	}
	so, _ := h.UpdatedToolOutput["stdout"].(string)
	if !strings.Contains(so, "40 | ERROR: Compilation failed") || !strings.Contains(so, "exit status: 0") || !strings.Contains(so, "Original: ") {
		t.Fatalf("stdout not compressed:\n%s", so)
	}
	// Same shape as the host's own tool_response, so the host accepts it.
	for _, k := range []string{"stdout", "stderr", "interrupted", "isImage", "noOutputExpected"} {
		if _, ok := h.UpdatedToolOutput[k]; !ok {
			t.Errorf("replacement lost field %q", k)
		}
	}
	if h.UpdatedToolOutput["stderr"] != "" {
		t.Error("stderr is folded into the preview")
	}
}

func TestPostToolPassesThroughEverythingElse(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	big := manyLines(600)
	cases := map[string]string{
		"small output":          claudeBashPayload("ls", "a\nb\n", "", nil),
		"ctx-optimize command":  claudeBashPayload("ctx-optimize code run - --json", big, "", nil),
		"ctx-optimize pipeline": claudeBashPayload("cd r && ctx-optimize query x | cat", big, "", nil),
		"interrupted":           claudeBashPayload("sleep 9", big, "", map[string]any{"interrupted": true}),
		"image":                 claudeBashPayload("cat x.png", big, "", map[string]any{"isImage": true}),
		"unknown tool":          `{"tool_name":"WebSearch","tool_input":{},"tool_response":{"results":"` + strings.Repeat("x\\n", 900) + `"}}`,
		"not json":              "{{{",
		"empty":                 "",
		"missing response":      `{"tool_name":"Bash"}`,
	}
	for name, payload := range cases {
		if out := runHook(t, payload, "post-tool"); out != "" {
			t.Errorf("%s: must pass through with no output, got %q", name, out)
		}
	}
}

func TestPostToolBypassesIntentionalRecoveryReads(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	out := runHook(t, claudeBashPayload("cat "+filepath.Join(root, "artifacts", "abc.txt"), manyLines(600), "", nil), "post-tool")
	if out != "" {
		t.Fatal("reading an artifact back must never be recompressed")
	}
}

func TestPostToolStorageFailureLeavesOriginal(t *testing.T) {
	f := filepath.Join(t.TempDir(), "afile")
	os.WriteFile(f, []byte("x"), 0o644)
	t.Setenv("CTX_OPTIMIZE_STORE", f) // artifacts dir cannot be created under a file
	if out := runHook(t, claudeBashPayload("make", manyLines(600), "", nil), "post-tool"); out != "" {
		t.Fatalf("must pass the original through, got %q", out)
	}
}

func TestPostToolHonoursGlobalThreshold(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	runWithStdin(t, "", "config", "compress.lines", "10")
	out := runHook(t, claudeBashPayload("make", strings.Repeat("a reasonably long line of build output here...\n", 60), "", nil), "post-tool")
	if !strings.Contains(out, "updatedToolOutput") {
		t.Fatal("a lowered global threshold must apply to the hook (same implementation as the CLI)")
	}
}

func TestSessionStartIsSilentUnlessRepoNeedsUp(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	empty := t.TempDir()
	t.Chdir(empty)
	if out := runHook(t, `{"hook_event_name":"SessionStart"}`, "session-start"); out != "" {
		t.Fatalf("no .ctxoptimize config: must be silent, got %q", out)
	}
	repo := codeFixture(t) // gathered: has a store
	t.Chdir(repo)
	if out := runHook(t, "", "session-start"); out != "" {
		t.Fatalf("a repo with a populated store must be silent, got %q", out)
	}
}

func TestUnsupportedAndExtensionEventsAreInert(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	for _, ev := range []string{"pre-tool", "nonsense", ""} {
		args := []string{}
		if ev != "" {
			args = append(args, ev)
		}
		if out := runHook(t, `{"tool_name":"Bash"}`, args...); out != "" {
			t.Errorf("event %q must do nothing, got %q", ev, out)
		}
	}
}

func TestHookDoesNotChangeCtxOptimizeCommandsRegardlessOfSize(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	var out, errb bytes.Buffer
	if rc := Run([]string{"code", "eval", "1+1", "--json"}, &out, &errb); rc != 0 || !strings.Contains(out.String(), `"ok": true`) && !strings.Contains(out.String(), `"ok":true`) {
		t.Fatalf("code mode unaffected: rc=%d %s", rc, out.String())
	}
}

type panicReader struct{}

func (panicReader) Read([]byte) (int, error) { panic("boom") }

func TestHookFailsOpenOnPanic(t *testing.T) {
	var out bytes.Buffer
	if err := cmdHook([]string{"post-tool"}, &out, panicReader{}); err != nil || out.Len() != 0 {
		t.Fatalf("a panic must be a silent pass-through, got err=%v out=%q", err, out.String())
	}
}

func TestHookUnknownFlagsExitZero(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	rc, out, errb := runWithStdin(t, claudeBashPayload("ls", "a\n", "", nil), "hook", "post-tool", "--bogus", "--nope=1")
	if rc != 0 || out != "" || errb != "" {
		t.Fatalf("hook must fail open on unknown flags: rc=%d out=%q err=%q", rc, out, errb)
	}
}

func TestHookOutputIsNotHTMLEscaped(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	body := strings.Repeat("<tag> a && b -> c\n", 200)
	out := runHook(t, claudeBashPayload("make", body, "", nil), "post-tool")
	if !strings.Contains(out, "<tag> a && b") || strings.Contains(out, esc("003c")) || strings.Contains(out, esc("0026")) {
		t.Fatalf("hook output was HTML-escaped:\n%s", out)
	}
}

// esc builds a JSON \\uXXXX escape without writing the sequence in source.
func esc(hex string) string { return "\\" + "u" + hex }

func TestDevinPointerIsInjectedExactlyOnceAfterCompaction(t *testing.T) {
	home, _ := firstRunHome(t)
	_ = home
	run := func(ev string) string {
		var out bytes.Buffer
		if err := cmdHook([]string{ev}, &out, strings.NewReader(`{"summary":"x"}`)); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := run("pointer"); got != "" {
		t.Fatalf("no compaction yet, but pointer printed: %q", got)
	}
	if got := run("post-compaction"); got != "" {
		t.Fatalf("post-compaction must print nothing (Devin ignores it): %q", got)
	}
	first := run("pointer")
	if !strings.Contains(first, PointerText) || !strings.Contains(first, `"UserPromptSubmit"`) {
		t.Fatalf("first prompt after compaction must carry the pointer: %q", first)
	}
	if got := run("pointer"); got != "" {
		t.Fatalf("pointer must be one-shot, got again: %q", got)
	}
	// two compactions in a row still produce one injection
	run("post-compaction")
	run("post-compaction")
	if run("pointer") == "" || run("pointer") != "" {
		t.Fatal("repeated flag writes must still inject once")
	}
}

func TestPointerTextIsFixedAndShort(t *testing.T) {
	if len(PointerText) > 160 || strings.ContainsAny(PointerText, "\n") {
		t.Fatalf("pointer must be one short line: %q", PointerText)
	}
}
