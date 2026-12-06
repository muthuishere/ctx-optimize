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
// execute.after events shaped like what the OpenCode 2.3.0 BINARY really sends (captured on a real
// host, 2026-12-06): tool, sessionID, agent, messageID, id, input, status, result. There is NO info and
// NO codemode field (the newer source adds both), so MCP is found through ctx.tool.list() and Code Mode
// inner calls through the in-flight "execute" call.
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
const registry = [
  { name: "mid_text", id: "e2ebig_mid_text", options: { namespace: "e2ebig", codemode: true } },
  { name: "getIssue", id: "DocStore_getIssue", options: { namespace: "DocStore", codemode: false } },
  { name: "read_mcp_resource", id: "opencode_read_mcp_resource", options: { namespace: "opencode", codemode: true } },
  { name: "session_rename", id: "opencode_session_rename", options: { namespace: "opencode", codemode: true } },
  { name: "shell", id: "shell", options: { codemode: false } },
  // a server whose name has characters OpenCode rewrites: "my.server" registers under the namespace "my_server"
  { name: "do", id: "my_server_do", options: { namespace: "my_server", codemode: true } },
  // namespaces that are NOT MCP servers: OpenCode's own browser and console tools, and a third-party plugin's
  { name: "open", id: "browser_open", options: { namespace: "browser", codemode: true } },
  { name: "page.snapshot", id: "browser_page_snapshot", options: { namespace: "browser.page", codemode: true } },
  { name: "watch", id: "console_watch", options: { namespace: "console", codemode: true } },
  { name: "lookup", id: "acme_lookup", options: { namespace: "acme", codemode: true } },
];
const servers = { location: { directory: cfg.cwd }, data: [{ name: "e2ebig", status: { status: "connected" } }, { name: "DocStore", status: { status: "connected" } }, { name: "my.server", status: { status: "connected" } }] };
let mcpCalls = 0;
let listCalls = 0;
let hang = cfg.listMode === "hangs"; // a list call that never settles, until a case says "recover"
const never = () => new Promise(() => {});
const list = async () => { listCalls++; if (hang) return never(); await new Promise((r) => setTimeout(r, 20)); if (cfg.listMode === "throws") throw new Error("no list"); return registry; };
const mcp = { list: async () => { mcpCalls++; if (hang) return never(); await new Promise((r) => setTimeout(r, 20)); return servers; } };
await plugin.setup({ location: { directory: cfg.cwd }, mcp, tool: { list, hook: async (name, cb) => { hooks.push([name, cb]); return { dispose() {} }; } } });
const after = hooks.find((h) => h[0] === "execute.after")[1];
const before = hooks.find((h) => h[0] === "execute.before")[1];
let clock = Date.now();
plugin._internal.setNow(() => clock);
plugin._internal.setListTimeout(cfg.listTimeout || 2000);
const out = { registered: hooks.map((h) => h[0]), id: plugin.id };
const text = (s) => ({ type: "text", text: s });
const shell = (body, exitCode, extra = {}) => ({
  tool: "shell", status: "completed", sessionID: "ses_1", messageID: "msg_1", agent: "build", id: "call_1",
  input: { command: "go test ./..." },
  result: { output: { exitCode, output: body }, content: [text(body)], metadata: { status: "completed", ...extra } },
});
const base = (tool, extra) => ({ tool, status: "completed", sessionID: "ses_1", messageID: "msg_1", agent: "build", id: "call_x", input: {}, ...extra });
const bigText = (tool, extra = {}) => base(tool, { result: { output: cfg.big, content: [text(cfg.big)] }, ...extra });
const exec = (sid, mid, extra = {}) => base("execute", { sessionID: sid, messageID: mid, input: { code: "await tools.e2ebig.mid_text({})" }, ...extra });
const cases = {
  shellBig: shell(cfg.big, 0),
  shellFailed: shell(cfg.big, 1),
  shellSmall: shell("ok\n", 0),
  shellRunning: { ...shell(cfg.big, null, { status: "running", shellID: "sh_1" }) },
  shellError: base("shell", { status: "error", input: { command: "x" }, error: { message: "boom" } }),
  readText: base("read", { input: { path: "/x/a.log" }, result: { content: [text(cfg.big)] } }),
  readImage: base("read", { input: { path: cfg.imagePath },
    result: { content: [text("image read successfully"), { type: "file", uri: "data:image/png;base64," + cfg.imageB64, mime: "image/png", name: cfg.imagePath }] } }),
  skillBig: bigText("skill"),
  subagentBig: bigText("subagent"),
  stringContent: base("glob", { input: { pattern: "*" }, result: { content: cfg.big } }),
  // MCP, with the REAL 2.3.0 event (no info, no codemode): found through ctx.tool.list()
  mcpBig: bigText("DocStore_getIssue"),
  mcpDirect: bigText("e2ebig_mid_text"),
  mcpResource: bigText("opencode_read_mcp_resource"),
  opencodeBuiltinBig: bigText("opencode_session_rename"),
  mcpRewrittenName: bigText("my_server_do"),
  browserBig: bigText("browser_open"),
  browserDotBig: bigText("browser_page_snapshot"),
  watchBig: bigText("console_watch"),
  pluginNamespaceBig: bigText("acme_lookup"),
  unregisteredBig: bigText("Mystery_getIssue"),
  // newer builds add info and codemode to the event: honoured when present
  newInfoMcp: bigText("DocStore_getIssue", { info: { options: { namespace: "DocStore" } }, codemode: false }),
  newInfoNotMcp: bigText("Mystery_getIssue", { info: { options: { namespace: "Mystery" } }, codemode: false }),
  newCodemodeFlag: bigText("DocStore_getIssue", { info: { options: { namespace: "DocStore" } }, codemode: true }),
  // Code Mode (the default route for MCP): a program's inner call fires the same hook while "execute" is in flight
  codeInner: { pre: exec("ses_2", "msg_9"), ...bigText("e2ebig_mid_text", { sessionID: "ses_2", messageID: "msg_9" }) },
  codeExecuteResult: exec("ses_2", "msg_9", { result: { output: { output: cfg.big, toolCalls: [], error: false }, content: [text(cfg.big)] } }),
  afterCodeMode: bigText("e2ebig_mid_text", { sessionID: "ses_2", messageID: "msg_9" }),
  codeErrorThenDirect: { pre: exec("ses_3", "msg_7"), ...exec("ses_3", "msg_7", { status: "error", error: { message: "boom" } }) },
  afterCodeError: bigText("e2ebig_mid_text", { sessionID: "ses_3", messageID: "msg_7" }),
  // an aborted program never fires execute.after: the entry must not outlive the message...
  abortedProgram: { pre: exec("ses_4", "msg_a") , ...bigText("e2ebig_mid_text", { sessionID: "ses_4", messageID: "msg_a" }) },
  nextMessageSameSession: bigText("e2ebig_mid_text", { sessionID: "ses_4", messageID: "msg_b" }),
  backToTheAbortedMessage: bigText("e2ebig_mid_text", { sessionID: "ses_4", messageID: "msg_a" }),
  // ...nor the TTL (the clock is the plugin's own, moved here)
  ttlProgram: { pre: exec("ses_5", "msg_c"), ...bigText("e2ebig_mid_text", { sessionID: "ses_5", messageID: "msg_c" }) },
  ttlLater: { clock: 16 * 60 * 1000, ...bigText("e2ebig_mid_text", { sessionID: "ses_5", messageID: "msg_c" }) },
  // events with no ids cannot be tracked and must not collide on an "undefined|undefined" key
  noIdsProgram: { pre: { tool: "execute", status: "completed", input: {} }, ...bigText("e2ebig_mid_text", { sessionID: undefined, messageID: undefined }) },
  noIdsOther: bigText("e2ebig_mid_text", { sessionID: undefined, messageID: undefined }),
  // PARALLEL calls in one message (observed on the real host, 2026-12-06, local model: a direct MCP call and an execute program emitted
  // together). Only tools registered with codemode true can be called from a program (a program sees opencode, browser, e2ecode...; a
  // codemode:false tool and the built-ins are "Unknown tool" inside it), so with an execute in flight a codemode:false call is a DIRECT
  // call the model reads and must be compressed; a codemode:true call is the program's inner call and is left alone.
  parallelDirectMcp: { pre: exec("ses_6", "msg_p"), ...bigText("DocStore_getIssue", { sessionID: "ses_6", messageID: "msg_p" }) },
  parallelShell: { pre: exec("ses_7", "msg_q"), ...Object.assign(shell(cfg.big, 0), { sessionID: "ses_7", messageID: "msg_q" }) },
  parallelInner: { pre: exec("ses_8", "msg_r"), ...bigText("e2ebig_mid_text", { sessionID: "ses_8", messageID: "msg_r" }) },
  // a tool the registry does not know (or whose codemode flag it cannot read) stays conservative: left alone while a program is in flight
  parallelUnknown: { pre: exec("ses_9", "msg_s"), ...bigText("Mystery_getIssue", { sessionID: "ses_9", messageID: "msg_s" }) },
  // registry reads that never settle: fail open, then retry once the lists answer again
  hungMcp: bigText("DocStore_getIssue"),
  hungShell: shell(cfg.big, 0),
  recoveredMcp: { recover: true, ...bigText("e2ebig_mid_text") },
};
// two first-time MCP calls at once share ONE registry read (no call is skipped while the first one is loading)
{
  const a = bigText("e2ebig_mid_text", { id: "call_a" }), b = bigText("DocStore_getIssue", { id: "call_b" });
  const sa = JSON.stringify(a.result), sb = JSON.stringify(b.result);
  await Promise.all([after(a), after(b)]);
  out.concurrent = { a: JSON.stringify(a.result) !== sa, b: JSON.stringify(b.result) !== sb, listCalls, mcpCalls };
}
for (const [k, e] of Object.entries(cases)) {
  if (e.pre) { await before(e.pre); delete e.pre; }
  if (e.clock) { clock += e.clock; delete e.clock; }
  if (e.recover) { hang = false; clock += 2000; delete e.recover; }
  const snapshot = JSON.stringify(e.result ?? null);
  await after(e);
  out[k] = { changed: JSON.stringify(e.result ?? null) !== snapshot, result: e.result ?? null };
}
out.listCalls = listCalls;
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

func runOpenCodePlugin(t *testing.T, bin string, listMode ...string) map[string]json.RawMessage {
	t.Helper()
	return runOpenCodePluginT(t, bin, 0, listMode...)
}

func runOpenCodePluginT(t *testing.T, bin string, listTimeout int, listMode ...string) map[string]json.RawMessage {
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
	lm := ""
	if len(listMode) > 0 {
		lm = listMode[0]
	}
	cfg, _ := json.Marshal(map[string]any{"plugin": "file://" + plugin, "cwd": dir, "big": manyLines(600), "listMode": lm, "listTimeout": listTimeout,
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
	if id != "ctx-optimize" || len(reg) != 2 || reg[0] != "execute.before" || reg[1] != "execute.after" {
		t.Fatalf("plugin must register execute.before (Code Mode tracking only) and execute.after under id ctx-optimize: %q %v", id, reg)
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
	// MCP, on the REAL 2.3.0 event shape (no info, no codemode): found through ctx.tool.list()
	for _, k := range []string{"mcpBig", "mcpDirect", "mcpResource", "newInfoMcp", "mcpRewrittenName", "afterCodeMode", "afterCodeError",
		"nextMessageSameSession", "backToTheAbortedMessage", "ttlLater", "noIdsProgram", "noIdsOther", "hungMcp", "recoveredMcp"} {
		if r := ocCase(t, all, k); !r.Changed || !strings.Contains(one(r), "Original: ") {
			t.Fatalf("%s: an MCP result must be compressed: %+v", k, r)
		}
	}
	// not data tools, not registered, or a Code Mode program's own call: left exactly as OpenCode made them
	// (namespaces that are not configured MCP servers - browser, console, a third-party plugin - are never MCP)
	for _, k := range []string{"shellSmall", "shellRunning", "shellError", "skillBig", "subagentBig", "opencodeBuiltinBig", "unregisteredBig",
		"newInfoNotMcp", "browserBig", "browserDotBig", "watchBig", "pluginNamespaceBig",
		"newCodemodeFlag", "codeInner", "codeExecuteResult", "codeErrorThenDirect", "abortedProgram", "ttlProgram"} {
		if r := ocCase(t, all, k); r.Changed {
			t.Fatalf("%s must be left exactly as OpenCode made it: %+v", k, r)
		}
	}
	var conc struct {
		A, B                bool
		ListCalls, McpCalls int
	}
	if err := json.Unmarshal(all["concurrent"], &conc); err != nil || !conc.A || !conc.B || conc.ListCalls != 1 || conc.McpCalls != 1 {
		t.Fatalf("two first-time MCP calls at once must both be compressed from ONE registry read: %s (%v)", all["concurrent"], err)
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

// A direct call that shares a message with an in-flight Code Mode program is NOT the program's inner call when the tool is
// registered codemode:false: the model reads it, so it is compressed. Before this the plugin treated every call of the message as
// inner and an MCP result went to the model whole whenever the model emitted the two together (e2e/opencode MCP checks flaked).
func TestOpenCodePluginParallelDirectCallIsNotAnInnerCall(t *testing.T) {
	bin := openCodeBinary(t)
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	seedAllOn(root)
	all := runOpenCodePlugin(t, bin)
	for _, k := range []string{"parallelDirectMcp", "parallelShell"} {
		if r := ocCase(t, all, k); !r.Changed {
			t.Fatalf("%s: a codemode:false tool called next to a program is a direct call and must be compressed (changed=%v)", k, r.Changed)
		}
	}
	for _, k := range []string{"parallelInner", "parallelUnknown", "codeInner"} {
		if r := ocCase(t, all, k); r.Changed {
			t.Fatalf("%s: a program's inner call (or one the registry cannot place) must be left alone (changed=%v)", k, r.Changed)
		}
	}
}

// Without a working ctx.tool.list the plugin cannot tell MCP tools: they pass through, built-ins still compress.
func TestOpenCodePluginWithoutAToolListLeavesMcpAlone(t *testing.T) {
	bin := openCodeBinary(t)
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	seedAllOn(root)
	all := runOpenCodePlugin(t, bin, "throws")
	for _, k := range []string{"mcpBig", "mcpDirect", "mcpRewrittenName", "browserBig"} {
		if r := ocCase(t, all, k); r.Changed {
			t.Fatalf("%s: with no tool list an MCP result must be left alone: %+v", k, r)
		}
	}
	// the two built-in MCP-resource tools are identified by name, so they do not need the list
	if r := ocCase(t, all, "mcpResource"); !r.Changed {
		t.Fatal("opencode_read_mcp_resource is MCP data by name")
	}
	if r := ocCase(t, all, "shellBig"); !r.Changed {
		t.Fatal("built-ins do not need the list")
	}
}

// A registry read (ctx.tool.list / ctx.mcp.list) that never settles must not hang tool calls: it is raced against a timeout,
// the MCP result is left alone meanwhile, and a later refresh retries.
func TestOpenCodePluginSurvivesRegistryReadsThatNeverSettle(t *testing.T) {
	bin := openCodeBinary(t)
	root := t.TempDir()
	t.Setenv("CTX_OPTIMIZE_STORE", root)
	seedAllOn(root)
	all := runOpenCodePluginT(t, bin, 50, "hangs") // a node process that hangs would fail the test by timeout: the run must finish
	for _, k := range []string{"mcpBig", "mcpDirect", "hungMcp", "browserBig"} {
		if r := ocCase(t, all, k); r.Changed {
			t.Fatalf("%s: with a hanging registry the result is left alone: %+v", k, r)
		}
	}
	for _, k := range []string{"shellBig", "hungShell", "readText", "mcpResource"} {
		if r := ocCase(t, all, k); !r.Changed {
			t.Fatalf("%s: built-ins and the by-name MCP-resource tools do not need the registry", k)
		}
	}
	if r := ocCase(t, all, "recoveredMcp"); !r.Changed {
		t.Fatalf("once the lists answer again the next refresh must retry and find the server: %+v", r)
	}
}
