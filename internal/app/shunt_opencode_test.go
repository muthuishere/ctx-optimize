package app

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// openCodeShunt is one gate call as the plugin makes it.
func openCodeShunt(t *testing.T, cwd, session, tool string, input map[string]any, extra map[string]any) string {
	t.Helper()
	p := map[string]any{"session_id": session, "hook_event_name": "PreToolUse", "tool_name": tool, "tool_input": input, "cwd": cwd}
	for k, v := range extra {
		p[k] = v
	}
	raw, _ := json.Marshal(p)
	var out bytes.Buffer
	hookShunt([]string{"--host", "opencode"}, &out, bytes.NewReader(raw))
	return out.String()
}

func openCodeWorker(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("OPENCODE_CONFIG_DIR", dir)
	if err := os.MkdirAll(filepath.Join(dir, "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agents", "ctx-scout.md"), []byte("---\nmode: subagent\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestOpenCodeShuntGate(t *testing.T) {
	e := newShuntEnv(t)
	openCodeWorker(t)
	big := e.file(t, "big.txt", 900)
	e.file(t, "small.txt", 3)

	out := openCodeShunt(t, e.repo, "s1", "read", map[string]any{"path": "big.txt"}, nil)
	if !strings.Contains(out, `"deny"`) || !strings.Contains(out, "subagent tool") || !strings.Contains(out, "ctx-scout") {
		t.Fatalf("a whole read of a big file must be denied with the OpenCode route: %q", out)
	}
	if again := openCodeShunt(t, e.repo, "s1", "read", map[string]any{"path": "big.txt"}, nil); again != "" {
		t.Fatalf("the repeat must be allowed: %q", again)
	}
	for name, tc := range map[string]struct {
		tool  string
		in    map[string]any
		extra map[string]any
	}{
		"ranged read":  {"read", map[string]any{"path": big, "offset": 1, "limit": 50}, nil},
		"small file":   {"read", map[string]any{"path": "small.txt"}, nil},
		"subagent":     {"read", map[string]any{"path": big}, map[string]any{"agent_id": "child"}},
		"piped shell":  {"shell", map[string]any{"command": "cat big.txt | head -3"}, nil},
		"other tool":   {"grep", map[string]any{"path": big}, nil},
		"head default": {"shell", map[string]any{"command": "head big.txt"}, nil},
	} {
		if got := openCodeShunt(t, e.repo, "fresh-"+name, tc.tool, tc.in, tc.extra); got != "" {
			t.Fatalf("%s: must pass, got %q", name, got)
		}
	}
	sub := filepath.Join(e.repo, "sub")
	os.MkdirAll(sub, 0o755)
	if got := openCodeShunt(t, e.repo, "s2", "shell", map[string]any{"command": "cat ../big.txt", "workdir": "sub"}, nil); !strings.Contains(got, `"deny"`) {
		t.Fatalf("cat of a big file, resolved from the call's workdir, must be denied: %q", got)
	}
}

func TestOpenCodeShuntNeverDeniesWithoutAWorkerOrTheSwitch(t *testing.T) {
	e := newShuntEnv(t)
	e.file(t, "big.txt", 900)
	t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir()) // no ctx-scout
	if got := openCodeShunt(t, e.repo, "s1", "read", map[string]any{"path": "big.txt"}, nil); got != "" {
		t.Fatalf("no worker: must pass, got %q", got)
	}
	openCodeWorker(t)
	e.config(t, `{}`)
	if got := openCodeShunt(t, e.repo, "s2", "read", map[string]any{"path": "big.txt"}, nil); got != "" {
		t.Fatalf("gate off: must pass, got %q", got)
	}
}

// The plugin half, under node with a fake ctx and the real binary: the lead's whole read is refused
// with the reason; a child session's is not; a session lookup that fails lets the call run.
func TestOpenCodePluginGate(t *testing.T) {
	bin := openCodeBinary(t)
	e := newShuntEnv(t)
	openCodeWorker(t)
	e.file(t, "big.txt", 900)
	dir := t.TempDir()
	src, err := os.ReadFile("../skills/opencode_plugin.js")
	if err != nil {
		t.Fatal(err)
	}
	plugin := filepath.Join(dir, "plugin.mjs")
	script := filepath.Join(dir, "drive.mjs")
	if err := os.WriteFile(plugin, src, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte(`
const plugin = (await import(process.argv[2])).default;
const hooks = {};
const sessions = { lead: { id: "lead" }, child: { id: "child", parentID: "lead" } };
await plugin.setup({
  location: { directory: process.argv[3] },
  tool: { hook: async (n, f) => { hooks[n] = f; } },
  session: { get: async ({ sessionID }) => { if (!sessions[sessionID]) throw new Error("no such session"); return sessions[sessionID]; } },
});
const out = {};
await hooks["execute.before"]({ tool: "execute", sessionID: "lead", messageID: "p", input: {} });
for (const id of ["child", "unknown", "program", "lead"]) {
  try {
    const [sid, mid] = id === "program" ? ["lead", "p"] : [id, "m" + id];
    await hooks["execute.before"]({ tool: "read", sessionID: sid, messageID: mid, input: { path: "big.txt" } });
    out[id] = "";
  } catch (e) { out[id] = String(e.message); }
}
console.log(JSON.stringify(out));
`), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("node", script, "file://"+plugin, e.repo)
	cmd.Env = append(os.Environ(), "CTX_OPTIMIZE_BIN="+bin)
	b, err := cmd.Output()
	if err != nil {
		t.Fatalf("node: %v %s", err, b)
	}
	var got map[string]string
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	if got["child"] != "" || got["unknown"] != "" || got["program"] != "" {
		t.Fatalf("a subagent, a program's call, or a session we cannot identify, is never gated: %+v", got)
	}
	if !strings.Contains(got["lead"], "ctx-optimize shunt") {
		t.Fatalf("the lead's whole read must be refused: %+v", got)
	}
}
