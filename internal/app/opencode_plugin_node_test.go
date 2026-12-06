package app

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Runs the REAL embedded OpenCode plugin under node against the REAL ctx-optimize
// binary, with a fake ctx that records ctx.tool.hook registrations and fake
// execute.after events shaped like OpenCode v2's (packages/core/src/tool.ts).
// It proves the wiring (what the plugin sends, what it applies, fail-open)
// without OpenCode; the real host is e2e/opencode/run.sh. Skips without node or go.

var (
	ocBinOnce sync.Once
	ocBin     string
	ocBinErr  error
)

func openCodeBinary(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not on PATH")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	ocBinOnce.Do(func() {
		dir, err := os.MkdirTemp("", "ctxo-ocbin-")
		if err != nil {
			ocBinErr = err
			return
		}
		ocBin = filepath.Join(dir, "ctx-optimize")
		cmd := exec.Command("go", "build", "-o", ocBin, "../../cmd/ctx-optimize")
		if out, err := cmd.CombinedOutput(); err != nil {
			ocBinErr = &buildErr{string(out)}
		}
	})
	if ocBinErr != nil {
		t.Fatalf("build: %v", ocBinErr)
	}
	return ocBin
}

type buildErr struct{ out string }

func (e *buildErr) Error() string { return e.out }

const ocScript = `
const cfg = JSON.parse(await (await import("node:fs/promises")).readFile(process.argv[2], "utf8"));
const plugin = (await import(cfg.plugin)).default;
const hooks = [];
await plugin.setup({ location: { directory: cfg.cwd }, tool: { hook: async (name, cb) => { hooks.push([name, cb]); return { dispose() {} }; } } });
const after = hooks.find((h) => h[0] === "execute.after")[1];
const out = { registered: hooks.map((h) => h[0]), id: plugin.id };
const text = (s) => ({ type: "text", text: s });
const shell = (body, exitCode, extra = {}) => ({
  tool: "shell", status: "completed", codemode: false, sessionID: "ses_1", agent: "build", id: "call_1",
  input: { command: "go test ./..." },
  result: { output: { exitCode, output: body }, content: [text(body)], metadata: { status: "completed", ...extra } },
});
const cases = {
  shellBig: shell(cfg.big, 0),
  shellFailed: shell(cfg.big, 1),
  shellSmall: shell("ok\\n", 0),
  shellRunning: { ...shell(cfg.big, null, { status: "running", shellID: "sh_1" }) },
  shellCodemode: { ...shell(cfg.big, 0), codemode: true },
  shellError: { tool: "shell", status: "error", codemode: false, sessionID: "ses_1", input: { command: "x" }, error: { message: "boom" } },
  readText: { tool: "read", status: "completed", codemode: false, sessionID: "ses_1", input: { path: "/x/a.log" }, result: { content: [text(cfg.big)] } },
  readImage: { tool: "read", status: "completed", codemode: false, sessionID: "ses_1", input: { path: cfg.imagePath },
    result: { content: [text("image read successfully"), { type: "file", uri: "data:image/png;base64," + cfg.imageB64, mime: "image/png", name: cfg.imagePath }] } },
  skillBig: { tool: "skill", status: "completed", codemode: false, sessionID: "ses_1", input: { name: "x" }, result: { content: [text(cfg.big)] } },
  subagentBig: { tool: "subagent", status: "completed", codemode: false, sessionID: "ses_1", input: { agent: "a" }, result: { content: [text(cfg.big)] } },
  unknownBig: { tool: "DocStore_getIssue", status: "completed", codemode: false, sessionID: "ses_1", input: {}, result: { content: [text(cfg.big)] } },
  mcpBig: { tool: "DocStore_getIssue", info: { options: { namespace: "DocStore" } }, status: "completed", codemode: false, sessionID: "ses_1", input: {}, result: { content: [text(cfg.big)] } },
  stringContent: { tool: "glob", status: "completed", codemode: false, sessionID: "ses_1", input: { pattern: "*" }, result: { content: cfg.big } },
};
for (const [k, e] of Object.entries(cases)) {
  const before = JSON.stringify(e.result ?? null);
  await after(e);
  out[k] = { changed: JSON.stringify(e.result ?? null) !== before, result: e.result ?? null };
}
console.log(JSON.stringify(out));
`

type ocPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
	URI  string `json:"uri"`
	Mime string `json:"mime"`
}

// ocResult: content is a string when the plugin left a string result alone, else a parts array.
type ocResult struct {
	Changed bool `json:"changed"`
	Result  struct {
		Content json.RawMessage `json:"content"`
	} `json:"result"`
}

func (r ocResult) parts(t *testing.T) []ocPart {
	t.Helper()
	var ps []ocPart
	if err := json.Unmarshal(r.Result.Content, &ps); err != nil {
		t.Fatalf("content is not a parts array: %s", r.Result.Content)
	}
	return ps
}

func runOpenCodePlugin(t *testing.T, bin string) map[string]json.RawMessage {
	t.Helper()
	dir := t.TempDir()
	plugin := filepath.Join(dir, "plugin.mjs")
	src, err := os.ReadFile("../skills/opencode_plugin.js")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plugin, src, 0o644); err != nil {
		t.Fatal(err)
	}
	img := bigPNG(t, dir, "big.png", 1920, 1080)
	raw, _ := os.ReadFile(img)
	cfg, _ := json.Marshal(map[string]any{"plugin": "file://" + plugin, "cwd": dir, "big": manyLines(600),
		"imagePath": img, "imageB64": base64.StdEncoding.EncodeToString(raw)})
	cfgPath := filepath.Join(dir, "cfg.json")
	script := filepath.Join(dir, "drive.mjs")
	if err := os.WriteFile(cfgPath, cfg, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte(ocScript), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("node", script, cfgPath)
	cmd.Env = append(os.Environ(), "CTX_OPTIMIZE_BIN="+bin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, stdout.String(), stderr.String())
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &out); err != nil {
		t.Fatalf("driver output: %v\n%s", err, stdout.String())
	}
	return out
}

func ocCase(t *testing.T, all map[string]json.RawMessage, k string) ocResult {
	t.Helper()
	var r ocResult
	if err := json.Unmarshal(all[k], &r); err != nil {
		t.Fatalf("%s: %v", k, err)
	}
	return r
}

func TestOpenCodePluginAgainstTheRealBinary(t *testing.T) {
	bin := openCodeBinary(t)
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	seedAllOn(root)
	all := runOpenCodePlugin(t, bin)
	var id string
	var reg []string
	_ = json.Unmarshal(all["id"], &id)
	_ = json.Unmarshal(all["registered"], &reg)
	if id != "ctx-optimize" || len(reg) != 1 || reg[0] != "execute.after" {
		t.Fatalf("plugin must register exactly execute.after under id ctx-optimize: %q %v", id, reg)
	}
	one := func(r ocResult) string {
		ps := r.parts(t)
		if len(ps) != 1 || ps[0].Type != "text" {
			t.Fatalf("want one text part, got %+v", ps)
		}
		return ps[0].Text
	}
	if r := ocCase(t, all, "shellBig"); !r.Changed || !strings.Contains(one(r), "Original: ") || len(one(r)) >= len(manyLines(600)) {
		t.Fatalf("shell result must be compressed: %+v", r)
	}
	if r := ocCase(t, all, "shellFailed"); !r.Changed || !strings.Contains(one(r), "exit status: 1") {
		t.Fatalf("a failed command must be compressed with its exit status: %+v", r)
	}
	if r := ocCase(t, all, "stringContent"); !r.Changed || !strings.Contains(one(r), "Original: ") {
		t.Fatalf("string content must be handled: %+v", r)
	}
	if r := ocCase(t, all, "readText"); !r.Changed {
		t.Fatalf("a large text read must be compressed: %+v", r)
	}
	if r := ocCase(t, all, "mcpBig"); !r.Changed || !strings.Contains(one(r), "Original: ") {
		t.Fatalf("a namespaced (MCP) tool must be compressed: %+v", r)
	}
	for _, k := range []string{"shellSmall", "shellRunning", "shellCodemode", "shellError", "skillBig", "subagentBig", "unknownBig"} {
		if r := ocCase(t, all, k); r.Changed {
			t.Fatalf("%s must be left exactly as OpenCode made it: %+v", k, r)
		}
	}
	img := ocCase(t, all, "readImage")
	ips := img.parts(t)
	if !img.Changed || len(ips) != 2 || ips[1].Type != "file" || ips[1].Mime != "image/png" {
		t.Fatalf("image read must keep its shape with a swapped picture: %+v", ips)
	}
	uri := ips[1].URI
	b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(uri, "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	cp := filepath.Join(t.TempDir(), "swapped.png")
	if err := os.WriteFile(cp, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if w, h := dimsOf(t, cp); w != 1024 || h != 576 {
		t.Fatalf("swapped picture is %dx%d, want 1024x576", w, h)
	}
	rows := opencodeRows(t, root)
	if strings.Count(rows, `"host":"opencode"`) < 4 || !strings.Contains(rows, `"kind":"image"`) {
		t.Fatalf("want opencode decision and image rows:\n%s", rows)
	}
}

func TestOpenCodePluginFailsOpen(t *testing.T) {
	openCodeBinary(t)
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	seedAllOn(root)
	for name, bin := range map[string]string{"missing binary": filepath.Join(t.TempDir(), "nope"), "binary that fails": "/usr/bin/false"} {
		t.Run(name, func(t *testing.T) {
			all := runOpenCodePlugin(t, bin)
			for _, k := range []string{"shellBig", "shellFailed", "readText", "readImage", "stringContent"} {
				if r := ocCase(t, all, k); r.Changed {
					t.Fatalf("%s: with a broken binary OpenCode's own result must stand: %+v", k, r)
				}
			}
		})
	}
}
