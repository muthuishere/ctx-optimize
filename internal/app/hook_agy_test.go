package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The payload shapes are the real ones captured from agy 1.6.2 (testdata/agy/1.6.2).
// ADR 2026-12-07-agy-host.

var agyPost = []string{"post-tool", "--host", "agy"}

func agyFixture(t *testing.T) map[string]any {
	t.Helper()
	return agyCapture(t, "posttool-run-command")
}

func agyCapture(t *testing.T, name string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "agy", "1.6.2", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func agyPayload2(t *testing.T, tool, result, artifactDir string) string {
	t.Helper()
	m := agyFixture(t)
	m["toolCall"].(map[string]any)["name"] = tool
	m["result"] = result
	m["artifactDirectoryPath"] = artifactDir
	b, _ := json.Marshal(m)
	return string(b)
}

func agyShell(body string, code string) string {
	return "Command exited with code " + code + ".\n\nCommand output:\n" + body
}

func agyReply(t *testing.T, out string) string {
	t.Helper()
	var r struct {
		OverwriteResult string `json:"overwriteResult"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.OverwriteResult == "" {
		t.Fatalf("not an overwriteResult reply: %q (%v)", out, err)
	}
	return r.OverwriteResult
}

func TestAgyCompressesAShellResultAndKeepsTheExitCode(t *testing.T) {
	t.Setenv("CTX_OPTIMIZE_STORE", t.TempDir())
	body := manyLines(600)
	for code, want := range map[string]string{"0": "exit status: 0", "3": "exit status: 3"} {
		text := agyShell(body, code)
		o := agyReply(t, runHook(t, agyPayload2(t, "run_command", text, t.TempDir()), agyPost...))
		if !strings.Contains(o, "40 | ERROR: Compilation failed") || !strings.Contains(o, "Original: ") || !strings.Contains(o, want) {
			t.Fatalf("code %s not compressed with its status:\n%s", code, o)
		}
		if len(o) >= len(text) {
			t.Fatalf("preview (%d) not smaller than the output (%d)", len(o), len(text))
		}
	}
}

func TestAgyFollowsItsOwnSpillFileAndOnlyThat(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	art := t.TempDir()
	steps := filepath.Join(art, ".system_generated", "steps", "2")
	if err := os.MkdirAll(steps, 0o755); err != nil {
		t.Fatal(err)
	}
	full := manyLines(900)
	spill := filepath.Join(steps, "output.txt")
	if err := os.WriteFile(spill, []byte(agyShell(full, "0")), 0o644); err != nil {
		t.Fatal(err)
	}
	cut := strings.Repeat("kept by agy\n", 850) // agy's own cut is about 10 KB
	notice := func(p string) string {
		return "The tool's output was truncated due to being too long. You can find the full output in a file at file://" + p +
			".\n\nHere is a preview with the middle of the output truncated:\n" + agyShell(cut, "0")
	}
	o := agyReply(t, runHook(t, agyPayload2(t, "run_command", notice(spill), art), agyPost...))
	if !strings.Contains(o, "40 | ERROR: Compilation failed") {
		t.Fatalf("the decision must be made on the whole output, not AGY's cut:\n%s", o)
	}
	if b, err := os.ReadFile(artifactOf(t, o)); err != nil || string(b) != full {
		t.Fatal("artifact must hold the whole output with AGY's header dropped")
	}
	// against a cut text smaller than our preview we would add context: pass through
	small := "The tool's output was truncated due to being too long. You can find the full output in a file at file://" + spill + ".\n"
	if got := runHook(t, agyPayload2(t, "run_command", agyShell(small, "0"), art), agyPost...); strings.TrimSpace(got) != "" {
		t.Fatalf("a preview larger than what agy already shows must not replace it: %q", got)
	}
	// a path outside the conversation's artifact dir is never read
	out := t.TempDir()
	other := filepath.Join(out, "output.txt")
	_ = os.WriteFile(other, []byte(full), 0o644)
	if got := runHook(t, agyPayload2(t, "run_command", notice(other), art), agyPost...); strings.TrimSpace(got) != "" {
		t.Fatalf("a file outside the artifact directory must not be followed: %q", got)
	}
}

func TestAgySmallBackgroundedErrorAndUnlistedResultsPassThrough(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	big := manyLines(600)
	cases := []struct{ name, tool, text string }{
		{"small", "run_command", agyShell("ok\n", "0")},
		{"backgrounded", "run_command", big},
		{"edit", "replace_file_content", big},
		{"subagent", "invoke_subagent", big},
	}
	for _, c := range cases {
		if got := runHook(t, agyPayload2(t, c.tool, c.text, t.TempDir()), agyPost...); strings.TrimSpace(got) != "" {
			t.Errorf("%s must pass through, got %q", c.name, got)
		}
	}
	m := agyFixture(t)
	m["error"] = "exit status 1"
	m["result"] = agyShell(big, "1")
	b, _ := json.Marshal(m)
	if got := runHook(t, string(b), agyPost...); strings.TrimSpace(got) != "" {
		t.Errorf("a failed tool must reach the model whole, got %q", got)
	}
}
