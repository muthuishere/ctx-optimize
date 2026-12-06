package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/ctx-optimize/internal/compressstats"
)

// The payloads are what the embedded OpenCode plugin builds (internal/skills/
// opencode_plugin.js) from OpenCode v2's execute.after event; the event shapes
// come from the v2 source (packages/core/src/tool.ts, tool/plugin/shell.ts,
// tool/plugin/read.ts), see openspec/changes/2026-12-06-opencode-host. The
// real-host proof is the klark e2e (e2e/opencode/run.sh).

var opencodeArgs = []string{"post-tool", "--host", "opencode"}

func opencodePayload(tool string, input map[string]any, resp map[string]any, caps ...string) string {
	if caps == nil {
		caps = []string{"updatedToolOutput"}
	}
	b, _ := json.Marshal(map[string]any{
		"session_id": "ses_test", "tool_name": tool, "tool_input": input,
		"tool_response": resp, "capabilities": caps, "cwd": "/work/repo",
	})
	return string(b)
}

func opencodeShell(output string, exit int) string {
	return opencodePayload("shell", map[string]any{"command": "go test ./..."},
		map[string]any{"output": output, "isError": false, "exit_code": exit})
}

func opencodeRows(t *testing.T, root string) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(root, "compress.ndjson"))
	return string(b)
}

func TestOpenCodeShellIsCompressedWithTheSharedDecision(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	big := manyLines(600)
	o := karyaReply(t, runHook(t, opencodeShell(big, 0), opencodeArgs...))
	if !strings.Contains(o, "40 | ERROR: Compilation failed") || !strings.Contains(o, "Original: ") || len(o) >= len(big) {
		t.Fatalf("not compressed like every other host:\n%s", o)
	}
	if b, err := os.ReadFile(artifactOf(t, o)); err != nil || string(b) != big {
		t.Fatal("artifact must hold exactly the tool output")
	}
	rows := opencodeRows(t, root)
	if !strings.Contains(rows, `"host":"opencode"`) || !strings.Contains(rows, `"tool":"shell"`) || !strings.Contains(rows, `"outcome":"compressed"`) {
		t.Fatalf("want an opencode/shell/compressed row:\n%s", rows)
	}
}

// OpenCode reports a command that exited non-zero as a COMPLETED call: the real
// exit status rides in the payload and the preview says so.
func TestOpenCodeFailedCommandKeepsItsErrorsAndExitStatus(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	o := karyaReply(t, runHook(t, opencodeShell(manyLines(600), 2), opencodeArgs...))
	if !strings.Contains(o, "exit status: 2") || !strings.Contains(o, "ERROR: Compilation failed") {
		t.Fatalf("a failing command must keep its error lines and show its status:\n%s", o)
	}
}

func TestOpenCodeBackgroundShellNoticeIsNotCompressed(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	p := opencodePayload("shell", map[string]any{"command": "sleep 99"},
		map[string]any{"output": manyLines(600), "isError": false, "status": "running"})
	if out := runHook(t, p, opencodeArgs...); strings.TrimSpace(out) != "" {
		t.Fatalf("a running command's notice must pass through: %q", out)
	}
	if !strings.Contains(opencodeRows(t, root), `"reason":"not-final"`) {
		t.Fatalf("want a not-final passthrough row:\n%s", opencodeRows(t, root))
	}
}

func TestOpenCodeOtherToolsReadGlobGrepWebfetchAndMCP(t *testing.T) {
	big := manyLines(600)
	for _, c := range []struct {
		tool  string
		input map[string]any
	}{
		{"read", map[string]any{"path": "/work/repo/big.log"}},
		{"glob", map[string]any{"pattern": "**/*.go"}},
		{"grep", map[string]any{"pattern": "TODO"}},
		{"webfetch", map[string]any{"url": "https://example.com"}},
		{"DocStore_getIssue", map[string]any{"id": "7"}}, // an MCP tool: the plugin marks it from its namespace
	} {
		t.Run(c.tool, func(t *testing.T) {
			t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
			resp := map[string]any{"output": big, "isError": false}
			if c.tool == "DocStore_getIssue" {
				resp["mcp"] = true
			}
			p := opencodePayload(c.tool, c.input, resp)
			if o := karyaReply(t, runHook(t, p, opencodeArgs...)); !strings.Contains(o, "Original: ") {
				t.Fatalf("not compressed:\n%s", o)
			}
		})
	}
}

// skill and subagent results carry instructions and a report the model must read whole; only the
// allowlist (shell, read, glob, grep, webfetch, MCP) is ever replaced.
func TestOpenCodeToolsOutsideTheAllowlistPassThroughWhole(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	big := manyLines(800)
	for _, tool := range []string{"skill", "subagent", "question", "todo", "edit", "write", "apply_patch", "execute", "unknown_tool", "DocStore_getIssue"} {
		// DocStore_getIssue WITHOUT the mcp mark is just an unknown tool name
		p := opencodePayload(tool, map[string]any{"x": "y"}, map[string]any{"output": big, "isError": false})
		if out := runHook(t, p, opencodeArgs...); strings.TrimSpace(out) != "" {
			t.Fatalf("%s must pass through whole, got a reply: %.120s", tool, out)
		}
	}
	rows := opencodeRows(t, root)
	if strings.Count(rows, `"reason":"tool-not-allowed"`) != 10 || strings.Contains(rows, `"outcome":"compressed"`) {
		t.Fatalf("want 10 tool-not-allowed passthrough rows and no compression:\n%s", rows)
	}
}

func TestOpenCodeMCPRowsAreLabelledMCP(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	p := opencodePayload("DocStore_getIssue", map[string]any{"id": "7"}, map[string]any{"output": manyLines(600), "isError": false, "mcp": true})
	karyaReply(t, runHook(t, p, opencodeArgs...))
	if !strings.Contains(opencodeRows(t, root), `"tool":"mcp"`) {
		t.Fatalf("want an mcp-labelled row:\n%s", opencodeRows(t, root))
	}
}

func TestOpenCodeSmallResultsErrorsAndSwitchOffPassThrough(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	if out := runHook(t, opencodeShell("ok\n", 0), opencodeArgs...); strings.TrimSpace(out) != "" {
		t.Fatalf("small output must produce no reply: %q", out)
	}
	p := opencodePayload("shell", map[string]any{"command": "x"}, map[string]any{"output": manyLines(600), "isError": true})
	if out := runHook(t, p, opencodeArgs...); strings.TrimSpace(out) != "" {
		t.Fatalf("an error result must reach the model whole: %q", out)
	}
	if out := runHook(t, "not json", opencodeArgs...); out != "" {
		t.Fatalf("bad payload must be silent: %q", out)
	}
	if err := os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"all":"off"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := runHookRaw(t, opencodeShell(manyLines(600), 0), opencodeArgs...); strings.TrimSpace(out) != "" {
		t.Fatalf("switch off: output must be untouched, got %q", out)
	}
}

func TestOpenCodeShipsDarkAndNeedsTheReplaceCapability(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	if out := runHookRaw(t, opencodeShell(manyLines(600), 0), opencodeArgs...); strings.TrimSpace(out) != "" {
		t.Fatalf("ships dark: nothing on until the owner turns it on, got %q", out)
	}
	p := opencodePayload("shell", map[string]any{"command": "x"}, map[string]any{"output": manyLines(600), "isError": false}, "somethingElse")
	if out := runHook(t, p, opencodeArgs...); strings.TrimSpace(out) != "" {
		t.Fatalf("no replace capability: no reply, got %q", out)
	}
	if !strings.Contains(opencodeRows(t, root), `"reason":"no-replace-support"`) {
		t.Fatalf("want a no-replace-support row:\n%s", opencodeRows(t, root))
	}
}

func TestOpenCodeOwnCommandsAndArtifactReadsAreNeverCompressed(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	p := opencodePayload("shell", map[string]any{"command": "ctx-optimize read-lines /x --from 1 --to 900"},
		map[string]any{"output": manyLines(600), "isError": false, "exit_code": 0})
	if out := runHook(t, p, opencodeArgs...); strings.TrimSpace(out) != "" {
		t.Fatalf("our own command must pass through: %q", out)
	}
	p = opencodePayload("read", map[string]any{"path": filepath.Join(root, "artifacts", "abc.txt")},
		map[string]any{"output": manyLines(600), "isError": false})
	if out := runHook(t, p, opencodeArgs...); strings.TrimSpace(out) != "" {
		t.Fatalf("reading a saved output is a deliberate recovery: %q", out)
	}
}

func TestOpenCodePreToolShrinksAnImageRead(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	dir := t.TempDir()
	img := bigPNG(t, dir, "big.png", 1920, 1080)
	// OpenCode v2's read input is {path, offset, limit}; the plugin passes it through as tool_input.
	b, _ := json.Marshal(map[string]any{"session_id": "ses_test", "tool_name": "read", "cwd": dir,
		"tool_input": map[string]any{"path": img}})
	in := updatedInput(t, runHook(t, string(b), "pre-tool", "--host", "opencode"))
	p, _ := in["path"].(string)
	if p == "" || p == img || !strings.HasPrefix(p, filepath.Join(root, "artifacts", "images")) {
		t.Fatalf("want a shrunk copy in the store, got %q", p)
	}
	if w, h := dimsOf(t, p); w != 1024 || h != 576 {
		t.Fatalf("copy is %dx%d, want 1024x576", w, h)
	}
	rows := opencodeRows(t, root)
	if !strings.Contains(rows, `"host":"opencode"`) || !strings.Contains(rows, `"kind":"image"`) {
		t.Fatalf("want an opencode image row:\n%s", rows)
	}
}

// Metrics need no OpenCode-specific code: the rows carry host "opencode" and land in the same
// summary the usage verb and the dashboard read.
func TestOpenCodeRowsReachTheSharedSessionSummary(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	runHook(t, opencodeShell(manyLines(600), 0), opencodeArgs...)
	sum, err := compressstats.Summarize(root, "")
	if err != nil {
		t.Fatal(err)
	}
	var seen bool
	for _, r := range sum.Sessions {
		seen = seen || r.Host == "opencode"
	}
	if !seen {
		t.Fatalf("no opencode session row in the summary: %+v", sum.Sessions)
	}
}

func TestOpenCodePreToolLeavesTextReadsAndOurOwnCopiesAlone(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	dir := t.TempDir()
	b, _ := json.Marshal(map[string]any{"tool_name": "read", "cwd": dir, "tool_input": map[string]any{"path": filepath.Join(dir, "notes.txt")}})
	if out := runHook(t, string(b), "pre-tool", "--host", "opencode"); strings.TrimSpace(out) != "" {
		t.Fatalf("a text read must pass through: %q", out)
	}
	if err := os.MkdirAll(filepath.Join(root, "artifacts", "images"), 0o755); err != nil {
		t.Fatal(err)
	}
	own := bigPNG(t, filepath.Join(root, "artifacts", "images"), "x.png", 1920, 1080)
	b, _ = json.Marshal(map[string]any{"tool_name": "read", "cwd": dir, "tool_input": map[string]any{"path": own}})
	if out := runHook(t, string(b), "pre-tool", "--host", "opencode"); strings.TrimSpace(out) != "" {
		t.Fatalf("a read of one of our copies must pass through: %q", out)
	}
}
