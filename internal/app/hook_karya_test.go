package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Payloads are real ones captured from karya dev dfef7ad+ (testdata/karya):
// PostToolUse stdin carries tool_response {output, isError} for every tool, and
// the reply is hookSpecificOutput.updatedToolOutput, a plain string.

func karyaFixture(t *testing.T, name string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "karya", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func karyaPayload(t *testing.T, name, output string) string {
	t.Helper()
	m := karyaFixture(t, name)
	if output != "" {
		tr, _ := m["tool_response"].(map[string]any)
		tr["output"] = output
	}
	m["capabilities"] = []string{"updatedToolOutput"} // what a Karya that honours the reply lists
	m["capabilities"] = []string{"updatedToolOutput"}
	b, _ := json.Marshal(m)
	return string(b)
}

func karyaReply(t *testing.T, out string) string {
	t.Helper()
	var r struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			UpdatedToolOutput string `json:"updatedToolOutput"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.HookSpecificOutput.HookEventName != "PostToolUse" || r.HookSpecificOutput.UpdatedToolOutput == "" {
		t.Fatalf("not a PostToolUse string replacement: %q", out)
	}
	return r.HookSpecificOutput.UpdatedToolOutput
}

var karyaArgs = []string{"post-tool", "--host", "karya"}

func TestKaryaCompressesEveryToolShape(t *testing.T) {
	big := manyLines(600)
	for _, c := range []struct{ fixture, tool string }{
		{"bash-success", "bash"},
		{"read-text", "read"},
		{"glob-success", "glob"},
	} {
		t.Run(c.fixture, func(t *testing.T) {
			t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
			o := karyaReply(t, runHook(t, karyaPayload(t, c.fixture, big), karyaArgs...))
			if !strings.Contains(o, "40 | ERROR: Compilation failed") || !strings.Contains(o, "Original: ") {
				t.Fatalf("not compressed:\n%s", o)
			}
			if len(o) >= len(big) {
				t.Fatalf("preview (%d) not smaller than the output (%d)", len(o), len(big))
			}
			if b, err := os.ReadFile(artifactOf(t, o)); err != nil || string(b) != big {
				t.Fatal("artifact must hold exactly the tool output")
			}
		})
	}
}

func TestKaryaMCPToolNamesCompressToo(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	m := karyaFixture(t, "glob-success")
	m["tool_name"] = "DocStore_getIssue" // Karya names MCP tools Server_tool, not mcp__
	m["tool_response"] = map[string]any{"output": manyLines(600), "isError": false}
	m["capabilities"] = []string{"updatedToolOutput"}
	b, _ := json.Marshal(m)
	if o := karyaReply(t, runHook(t, string(b), karyaArgs...)); !strings.Contains(o, "Original: ") {
		t.Fatalf("not compressed:\n%s", o)
	}
}

func TestKaryaSmallResultsAndImageNotesPassThrough(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	for _, f := range []string{"bash-success", "read-text", "glob-success", "read-image"} {
		if out := runHook(t, karyaPayload(t, f, ""), karyaArgs...); strings.TrimSpace(out) != "" {
			t.Fatalf("%s: small output must produce no reply, got %q", f, out)
		}
	}
}

func TestKaryaErrorResultIsNeverReplaced(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	// the real PostToolUseFailure shape (we never register it) and a PostToolUse with isError set
	if out := runHook(t, karyaPayload(t, "bash-failure", manyLines(600)), karyaArgs...); strings.TrimSpace(out) != "" {
		t.Fatalf("an error result must reach the model whole: %q", out)
	}
}

func TestKaryaUnknownShapesPassThrough(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	for name, resp := range map[string]any{
		"string response": manyLines(600),
		"no output":       map[string]any{"isError": false},
		"array":           []any{manyLines(600)},
		"output not text": map[string]any{"output": 12, "isError": false},
	} {
		m := karyaFixture(t, "bash-success")
		m["tool_response"] = resp
		b, _ := json.Marshal(m)
		if out := runHook(t, string(b), karyaArgs...); strings.TrimSpace(out) != "" {
			t.Fatalf("%s: unknown shape must pass through, got %q", name, out)
		}
	}
	if out := runHook(t, "not json", karyaArgs...); out != "" {
		t.Fatalf("bad payload must be silent: %q", out)
	}
}

func TestKaryaSwitchOffLeavesOutputAlone(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	if err := os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"all":"off"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := runHookRaw(t, karyaPayload(t, "bash-success", manyLines(600)), karyaArgs...); strings.TrimSpace(out) != "" {
		t.Fatalf("switch off: output must be untouched, got %q", out)
	}
}

func TestKaryaDefaultIsOff(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	if out := runHookRaw(t, karyaPayload(t, "bash-success", manyLines(600)), karyaArgs...); strings.TrimSpace(out) != "" {
		t.Fatalf("ships dark: nothing on until the owner turns it on, got %q", out)
	}
}

func TestKaryaOwnCommandsAndArtifactReadsAreNeverCompressed(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	m := karyaFixture(t, "bash-success")
	m["tool_input"] = map[string]any{"command": "ctx-optimize read-lines /x --from 1 --to 900"}
	m["tool_response"] = map[string]any{"output": manyLines(600), "isError": false}
	m["capabilities"] = []string{"updatedToolOutput"}
	b, _ := json.Marshal(m)
	if out := runHook(t, string(b), karyaArgs...); strings.TrimSpace(out) != "" {
		t.Fatalf("our own command must pass through: %q", out)
	}
	m = karyaFixture(t, "read-text")
	m["tool_input"] = map[string]any{"path": filepath.Join(root, "artifacts", "abc.txt")}
	m["tool_response"] = map[string]any{"output": manyLines(600), "isError": false}
	m["capabilities"] = []string{"updatedToolOutput"}
	b, _ = json.Marshal(m)
	if out := runHook(t, string(b), karyaArgs...); strings.TrimSpace(out) != "" {
		t.Fatalf("reading a saved output is a deliberate recovery: %q", out)
	}
}

func TestKaryaPreToolShrinksAnImageRead(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	dir := t.TempDir()
	img := bigPNG(t, dir, "big.png", 1920, 1080)
	m := karyaFixture(t, "pretool-read-image")
	m["tool_input"] = map[string]any{"path": img}
	b, _ := json.Marshal(m)
	in := updatedInput(t, runHook(t, string(b), "pre-tool", "--host", "karya"))
	p, _ := in["path"].(string)
	if p == "" || p == img || !strings.HasPrefix(p, filepath.Join(root, "artifacts", "images")) {
		t.Fatalf("the read must be pointed at our smaller copy, got %q", p)
	}
	if w, h := dimsOf(t, p); w != 1024 || h != 576 {
		t.Fatalf("copy is %dx%d, want 1024x576", w, h)
	}
	if _, err := os.Stat(img); err != nil {
		t.Fatal("the user's file must not be touched")
	}
	rows, _ := os.ReadFile(filepath.Join(root, "compress.ndjson"))
	if !strings.Contains(string(rows), `"host":"karya"`) || !strings.Contains(string(rows), `"kind":"image"`) {
		t.Fatalf("want a karya image row:\n%s", rows)
	}
}

func TestKaryaPreToolLeavesNonImagesAndSwitchOffAlone(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	dir := t.TempDir()
	m := karyaFixture(t, "pretool-read-image")
	m["tool_input"] = map[string]any{"path": filepath.Join(dir, "notes.txt")}
	b, _ := json.Marshal(m)
	if out := runHook(t, string(b), "pre-tool", "--host", "karya"); strings.TrimSpace(out) != "" {
		t.Fatalf("a text read must pass through: %q", out)
	}
	img := bigPNG(t, dir, "big.png", 1920, 1080)
	m["tool_input"] = map[string]any{"path": img}
	b, _ = json.Marshal(m)
	if err := os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"all":"off"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := runHookRaw(t, string(b), "pre-tool", "--host", "karya"); strings.TrimSpace(out) != "" {
		t.Fatalf("image switch off: the read must go through as-is: %q", out)
	}
}

func TestKaryaWithoutTheReplaceCapabilityPassesThroughAndSaysSo(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	m := karyaFixture(t, "bash-success")
	m["tool_response"] = map[string]any{"output": manyLines(600), "isError": false}
	b, _ := json.Marshal(m) // as captured from an installed karya: no capabilities field
	if out := runHook(t, string(b), "post-tool", "--host", "karya"); strings.TrimSpace(out) != "" {
		t.Fatalf("a Karya that cannot replace must get no reply: %q", out)
	}
	if ents, _ := os.ReadDir(filepath.Join(root, "artifacts")); len(ents) != 0 {
		t.Fatalf("nothing may be saved when nothing can be replaced: %d files", len(ents))
	}
	rows, _ := os.ReadFile(filepath.Join(root, "compress.ndjson"))
	if !strings.Contains(string(rows), `"reason":"no-replace-support"`) || strings.Contains(string(rows), `"outcome":"compressed"`) {
		t.Fatalf("want a no-replace-support passthrough row, no saving claimed:\n%s", rows)
	}
}

func TestKaryaReplToolIsLeftAlone(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	m := karyaFixture(t, "bash-success")
	m["tool_name"] = "REPL"
	m["tool_response"] = map[string]any{"output": manyLines(600), "isError": false}
	m["capabilities"] = []string{"updatedToolOutput"}
	b, _ := json.Marshal(m)
	if out := runHook(t, string(b), karyaArgs...); strings.TrimSpace(out) != "" {
		t.Fatalf("Code Mode's own result object is not text we can shape: %q", out)
	}
}

func TestKaryaClippedResultCarriesTheNote(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	body := manyLines(300) + "…[output clipped: 59196 of 108894 bytes dropped. Narrow the call to see the rest.]\n" + manyLines(300)
	o := karyaReply(t, runHook(t, karyaPayload(t, "bash-success", body), karyaArgs...))
	if !strings.Contains(o, "Karya clipped this result itself") {
		t.Fatalf("the preview must say the saved copy is Karya's clipped copy:\n%s", o)
	}
}

func TestKaryaStatsRowsCarryHostKarya(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	runHook(t, karyaPayload(t, "bash-success", manyLines(600)), karyaArgs...)
	rows, _ := os.ReadFile(filepath.Join(root, "compress.ndjson"))
	if !strings.Contains(string(rows), `"host":"karya"`) || !strings.Contains(string(rows), `"tool":"bash"`) || !strings.Contains(string(rows), `"outcome":"compressed"`) {
		t.Fatalf("want a karya/bash/compressed row, got:\n%s", rows)
	}
}
