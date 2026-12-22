package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func agyPre(t *testing.T, tool string, args map[string]any, conv, cwd string) string {
	t.Helper()
	p, _ := json.Marshal(map[string]any{"cwd": cwd, "workspacePaths": []string{cwd}, "conversationId": conv,
		"rootConversationId": "root", "toolCall": map[string]any{"name": tool, "args": args}})
	return strings.TrimSpace(runHook(t, string(p), "pre-tool", "--host", "agy"))
}

func TestAgyShuntDeniesOnceAndNeverAWorker(t *testing.T) {
	home, st, ws := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CTX_OPTIMIZE_STORE", st)
	big := filepath.Join(ws, "big.txt")
	if err := os.WriteFile(big, []byte(manyLines(900)), 0o644); err != nil {
		t.Fatal(err)
	}
	read := func(conv string) string { return agyPre(t, "read_file", map[string]any{"Path": big}, conv, ws) }
	cfg := func(v string) {
		if err := os.WriteFile(filepath.Join(st, "config.json"), []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg(`{}`)
	if got := read("root"); got != "" {
		t.Fatalf("off by default: %q", got)
	}
	cfg(`{"shunt":"on","compress":{"shunt_mode":"route"}}`)
	if got := read("root"); got != "" {
		t.Fatalf("no worker means pass-through: %q", got)
	}
	scout := filepath.Join(home, ".gemini", "config", "agents", "ctx-scout.md")
	if err := os.MkdirAll(filepath.Dir(scout), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scout, []byte("---\nname: ctx-scout\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := read("worker"); got != "" {
		t.Fatalf("a worker's own read is never blocked: %q", got)
	}
	if got := agyPre(t, "read_file", map[string]any{"Path": big, "StartLine": 1, "EndLine": 5}, "root", ws); got != "" {
		t.Fatalf("a ranged read is never gated: %q", got)
	}
	first := read("root")
	var r struct{ Decision, Reason string }
	if err := json.Unmarshal([]byte(first), &r); err != nil || r.Decision != "deny" || !strings.Contains(r.Reason, "invoke_subagent") {
		t.Fatalf("first whole read must be denied with the route: %q", first)
	}
	if got := read("root"); got != "" {
		t.Fatalf("the repeat is allowed: %q", got)
	}
	cat := agyPre(t, "run_command", map[string]any{"CommandLine": "cat big.txt"}, "other-lead", ws)
	if cat != "" {
		t.Fatalf("already denied in this session: %q", cat)
	}
}

func TestAgyResultsAreLeftAloneOnceAScriptMayCallTools(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	tr := filepath.Join(t.TempDir(), "transcript_full.jsonl")
	payload := func() string {
		m := agyFixture(t)
		m["toolCall"].(map[string]any)["name"] = "run_command"
		m["result"] = agyShell(manyLines(600), "0")
		m["transcriptPath"] = tr
		b, _ := json.Marshal(m)
		return string(b)
	}
	step := func(script string) {
		b, _ := json.Marshal(map[string]any{"tool_calls": []any{map[string]any{"name": "run_workflow", "args": map[string]any{"Script": script}}}})
		if err := os.WriteFile(tr, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	step(`await agent("x")`)
	if got := runHook(t, payload(), agyPost...); !strings.Contains(got, "overwriteResult") {
		t.Fatalf("a workflow that only starts agents keeps compression: %q", got)
	}
	step(`r = await call_tool("run_command", CommandLine="x")`)
	if got := strings.TrimSpace(runHook(t, payload(), agyPost...)); got != "" {
		t.Fatalf("a script may be reading this result: %q", got)
	}
}
