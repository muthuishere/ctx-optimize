// ctx-optimize:managed:opencode-plugin v1
// Managed by ctx-optimize (install --opencode / config input-compress on); reinstalling overwrites this file.
// Add your own plugins beside it instead of editing it. Remove with: ctx-optimize uninstall
//
// A thin adapter and nothing else: it hands each completed tool call to
// `ctx-optimize hook post-tool|pre-tool --host opencode` (the same deterministic
// decision every host uses), applies the reply, and FAILS OPEN: any error, a
// missing binary or a bad reply leaves OpenCode's own result untouched.
// OpenCode v2 plugin API: ctx.tool.hook("execute.after", cb). No credentials, no network.
import { spawn } from "node:child_process";
import { readFileSync, statSync } from "node:fs";
import { extname } from "node:path";

const BIN = process.env.CTX_OPTIMIZE_BIN || "ctx-optimize";
const TIMEOUT_MS = 15000;
const IMAGE_MIME = { ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg" };

// run executes one hook event and resolves the parsed JSON reply, or undefined.
function run(event, payload) {
  return new Promise((resolve) => {
    let done = false;
    const finish = (v) => {
      if (!done) {
        done = true;
        resolve(v);
      }
    };
    try {
      const child = spawn(BIN, ["hook", event, "--host", "opencode"], { stdio: ["pipe", "pipe", "ignore"] });
      const chunks = [];
      const timer = setTimeout(() => {
        try {
          child.kill("SIGKILL");
        } catch {}
        finish(undefined);
      }, TIMEOUT_MS);
      child.on("error", () => {
        clearTimeout(timer);
        finish(undefined);
      });
      child.stdout.on("data", (c) => chunks.push(c));
      child.on("close", (code) => {
        clearTimeout(timer);
        if (code !== 0) return finish(undefined);
        const text = Buffer.concat(chunks).toString("utf8").trim();
        if (!text) return finish(undefined);
        try {
          finish(JSON.parse(text));
        } catch {
          finish(undefined);
        }
      });
      child.stdin.on("error", () => {});
      child.stdin.end(JSON.stringify(payload));
    } catch {
      finish(undefined);
    }
  });
}

const isObject = (v) => v !== null && typeof v === "object" && !Array.isArray(v);
const partsOf = (content) =>
  typeof content === "string" ? [{ type: "text", text: content }] : Array.isArray(content) ? content : undefined;
// Only these results are data worth replacing: the built-ins below and MCP tools (namespaced).
// skill, subagent, question, todo, edit, write... carry instructions or a report the model must read whole.
const BUILTIN = new Set(["shell", "read", "glob", "grep", "webfetch"]);
// MCP detection uses what the OpenCode 2.3.0 binary actually sends. Its execute.after event carries ONLY
// tool, sessionID, agent, messageID, id, input, status, result (no info, no codemode; newer builds add both).
// An MCP tool's name is "<server>_<tool>" and ctx.tool.list() returns every registered tool with its
// options.namespace, but MCP tools register AFTER setup(), so the list is read lazily at call time.
// The "opencode" namespace is OpenCode's own built-ins (session, worktree...), except its two MCP-resource tools.
const MCP_RESOURCE_TOOLS = new Set(["opencode_list_mcp_resources", "opencode_read_mcp_resource"]);
const dataNamespace = (ns, id) => typeof ns === "string" && ns !== "" && (ns !== "opencode" || MCP_RESOURCE_TOOLS.has(id));
const registry = { names: new Map(), at: 0 };
async function namespaceOf(ctx, name) {
  if (registry.names.has(name)) return registry.names.get(name);
  if (Date.now() - registry.at < 1000) return undefined; // an unknown name re-reads the list at most once a second
  registry.at = Date.now();
  try {
    const list = await ctx.tool.list();
    if (Array.isArray(list)) {
      for (const t of list) {
        const id = isObject(t) ? (typeof t.id === "string" ? t.id : t.name) : undefined;
        if (typeof id === "string") registry.names.set(id, isObject(t.options) && typeof t.options.namespace === "string" ? t.options.namespace : "");
      }
    }
  } catch {}
  return registry.names.get(name);
}
async function isMcp(ctx, e) {
  if (isObject(e.info) && isObject(e.info.options) && typeof e.info.options.namespace === "string") {
    return dataNamespace(e.info.options.namespace, e.tool);
  }
  if (typeof e.tool !== "string" || BUILTIN.has(e.tool)) return false;
  return dataNamespace(await namespaceOf(ctx, e.tool), e.tool);
}
// Code Mode (the default route for MCP tools): the model writes a program inside the "execute" tool and
// the program's inner calls fire execute.after too, in the SAME shape as a direct call, with the program
// reading the result. 2.3.0 sets no codemode flag, so a call is treated as inner while an "execute" call
// of the same message is in flight (conservative: a parallel direct call in that message is left alone too).
const executing = new Map();
const callKey = (e) => String(e.sessionID) + "|" + String(e.messageID);
function noteBefore(e) {
  if (e && e.tool === "execute") executing.set(callKey(e), (executing.get(callKey(e)) || 0) + 1);
}
function noteAfter(e) {
  if (!e || e.tool !== "execute") return;
  const n = (executing.get(callKey(e)) || 0) - 1;
  if (n > 0) executing.set(callKey(e), n);
  else executing.delete(callKey(e));
}
const insideCodeMode = (e) => e.codemode === true || (e.tool !== "execute" && (executing.get(callKey(e)) || 0) > 0);
const isImageItem = (p) => isObject(p) && p.type === "file" && typeof p.mime === "string" && p.mime.startsWith("image/");

// imageSwap handles a completed `read` of an image: ask the binary (ADR 55 shrink,
// ADR 56 OCR card) what it would hand the model instead, then substitute it here.
// Done after the read, from the plugin, so no path outside the project is ever
// opened by OpenCode itself (its external-directory permission flow stays out of it).
async function imageSwap(e, parts, cwd) {
  const input = isObject(e.input) ? e.input : undefined;
  const path = input && typeof input.path === "string" ? input.path : "";
  if (!path || !parts.some(isImageItem)) return undefined;
  const reply = await run("pre-tool", { session_id: e.sessionID, tool_name: "read", tool_input: input, cwd });
  const next = reply?.hookSpecificOutput?.updatedInput?.path;
  if (typeof next !== "string" || !next || next === path) return undefined;
  try {
    const st = statSync(next);
    if (!st.isFile() || st.size > 64 * 1024 * 1024) return undefined;
    const mime = IMAGE_MIME[extname(next).toLowerCase()];
    if (mime) {
      const uri = "data:" + mime + ";base64," + readFileSync(next).toString("base64");
      return parts.map((p) => (isImageItem(p) ? { ...p, uri, mime } : p));
    }
    // An OCR card is a text file: it replaces the picture.
    const card = readFileSync(next, "utf8");
    return [...parts.filter((p) => !isImageItem(p)), { type: "text", text: card }];
  } catch {
    return undefined;
  }
}

// onAfter applies the binary's decision to one completed call. Errors never arrive
// here as a result (status "error"), and a Code Mode inner call is left alone (see insideCodeMode).
async function onAfter(ctx, e, cwd) {
  if (!isObject(e) || e.status !== "completed" || !isObject(e.result) || insideCodeMode(e)) return;
  const parts = partsOf(e.result.content);
  if (!parts || parts.length === 0) return;
  if (e.tool === "read" && parts.some(isImageItem)) {
    const swapped = await imageSwap(e, parts, cwd);
    if (swapped) e.result = { ...e.result, content: swapped };
    return;
  }
  const mcp = await isMcp(ctx, e);
  if (!BUILTIN.has(e.tool) && !mcp) return;
  if (!parts.every((p) => isObject(p) && p.type === "text" && typeof p.text === "string")) return;
  const text = parts.map((p) => p.text).join("\n");
  const out = isObject(e.result.output) ? e.result.output : {};
  const meta = isObject(e.result.metadata) ? e.result.metadata : {};
  const response = { output: text, isError: false };
  if (typeof out.exitCode === "number") response.exit_code = out.exitCode;
  if (mcp) response.mcp = true;
  if (meta.status === "running" || typeof out.shellID === "string" || typeof meta.shellID === "string") {
    response.status = "running";
  }
  const reply = await run("post-tool", {
    session_id: e.sessionID,
    tool_name: e.tool,
    tool_input: isObject(e.input) ? e.input : {},
    tool_response: response,
    capabilities: ["updatedToolOutput"],
    cwd,
  });
  const replaced = reply?.hookSpecificOutput?.updatedToolOutput;
  if (typeof replaced === "string" && replaced !== "") {
    e.result = { ...e.result, content: [{ type: "text", text: replaced }] };
  }
}

const plugin = {
  id: "ctx-optimize",
  async setup(ctx) {
    if (!ctx || !ctx.tool || typeof ctx.tool.hook !== "function") return; // not the v2 plugin API: do nothing
    const cwd = (ctx && ctx.location && ctx.location.directory) || process.cwd();
    // execute.before only tracks Code Mode programs in flight; it never changes a call.
    try {
      await ctx.tool.hook("execute.before", (e) => {
        try {
          noteBefore(e);
        } catch {}
      });
    } catch {}
    await ctx.tool.hook("execute.after", async (e) => {
      try {
        await onAfter(ctx, e, cwd);
      } catch {}
      try {
        noteAfter(e);
      } catch {}
    });
  },
};
// Exposed for the adapter's own tests (node, a fake ctx); OpenCode reads id and setup only.
plugin._internal = { onAfter, run, partsOf };
export default plugin;
