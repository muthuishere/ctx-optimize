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
// An MCP tool's name is "<server>_<tool>" and its registry namespace is the server name with every character
// outside [A-Za-z0-9_-] replaced by "_". OpenCode registers OTHER namespaces too (browser, console, third-party
// plugin tools), so a namespace alone proves nothing: a tool is MCP only when its namespace is one of the
// CONFIGURED MCP servers, from ctx.mcp.list() ({data:[{name,status}]}), and its namespace comes from
// ctx.tool.list() ({id,options:{namespace}}). Both fill in after setup() (servers connect later), so they are
// read lazily at call time, one shared in-flight read at a time, at most once a second for names still unknown.
// Anything unproven is left alone. The two built-in MCP-resource tools are MCP data too.
const MCP_RESOURCE_TOOLS = new Set(["opencode_list_mcp_resources", "opencode_read_mcp_resource"]);
const normalizeServer = (s) => String(s).replace(/[^a-zA-Z0-9_-]/g, "_");
let now = () => Date.now();
// Each registry read is raced against this timeout: a list call that never settles must not hang every later
// tool call (fail open). On timeout the answer is "unknown" (the result is left alone) and a later refresh retries.
let listTimeoutMs = 2000;
const withTimeout = (p) =>
  new Promise((resolve) => {
    const timer = setTimeout(() => resolve(undefined), listTimeoutMs);
    Promise.resolve(p).then(
      (v) => {
        clearTimeout(timer);
        resolve(v);
      },
      () => {
        clearTimeout(timer);
        resolve(undefined);
      },
    );
  });
const registry = { names: new Map(), codemode: new Map(), servers: new Set(), at: -Infinity, inflight: undefined };
function refresh(ctx) {
  if (registry.inflight) return registry.inflight;
  registry.inflight = (async () => {
    const [tools, servers] = await Promise.all([
      withTimeout(Promise.resolve().then(() => ctx.tool.list())),
      withTimeout(Promise.resolve().then(() => ctx.mcp.list())),
    ]);
    if (Array.isArray(tools)) {
      for (const t of tools) {
        const id = isObject(t) ? (typeof t.id === "string" ? t.id : t.name) : undefined;
        if (typeof id !== "string") continue;
        registry.names.set(id, isObject(t.options) && typeof t.options.namespace === "string" ? t.options.namespace : "");
        if (isObject(t.options) && typeof t.options.codemode === "boolean") registry.codemode.set(id, t.options.codemode);
      }
    }
    const rows = Array.isArray(servers) ? servers : isObject(servers) && Array.isArray(servers.data) ? servers.data : [];
    for (const s of rows) if (isObject(s) && typeof s.name === "string") registry.servers.add(normalizeServer(s.name));
  })().finally(() => {
    registry.at = now();
    registry.inflight = undefined;
  });
  return registry.inflight;
}
// Wait for (or start) a registry read when something the call needs is still unknown: one shared read, at most once a second.
async function ensureRegistry(ctx) {
  if (registry.inflight) await registry.inflight;
  else if (now() - registry.at >= 1000) await refresh(ctx);
}
async function isMcp(ctx, e) {
  if (typeof e.tool !== "string" || BUILTIN.has(e.tool)) return false;
  if (MCP_RESOURCE_TOOLS.has(e.tool)) return true;
  const fromEvent = isObject(e.info) && isObject(e.info.options) && typeof e.info.options.namespace === "string" ? e.info.options.namespace : undefined;
  const namespace = () => (fromEvent !== undefined ? fromEvent : registry.names.get(e.tool));
  const proven = () => {
    const ns = namespace();
    return typeof ns === "string" && ns !== "" && registry.servers.has(ns);
  };
  if (proven()) return true;
  const ns = namespace();
  if (ns === "") return false; // a registered tool without a namespace is never MCP
  await ensureRegistry(ctx);
  return proven();
}
// Code Mode (the default route for MCP tools): the model writes a program inside the "execute" tool and
// the program's inner calls fire execute.after too, in the SAME shape as a direct call, with the program
// reading the result. 2.3.0 sets no codemode flag on the event, so a call is a candidate inner call while an
// "execute" call of the same message is in flight. A program can only reach tools registered with
// options.codemode true (OBSERVED on 2.3.0: it sees opencode, browser and the codemode:true servers; a
// codemode:false server and the built-ins are "Unknown tool" inside it), so a candidate whose registry entry says
// codemode false is a DIRECT call the model reads whole: compress it (a model may emit a direct call and a program
// in one message). Unknown (not in the registry, or the read timed out) stays conservative: left alone.
// execute.after does not fire on an abort (or when a later plugin's execute.before fails), so an entry can
// leak: it is dropped when the session moves on to another message, and after EXECUTE_TTL_MS in any case.
const EXECUTE_TTL_MS = 15 * 60 * 1000;
const executing = new Map(); // "session|message" -> { count, at }
const callKey = (e) =>
  isObject(e) && typeof e.sessionID === "string" && e.sessionID !== "" && typeof e.messageID === "string" && e.messageID !== ""
    ? e.sessionID + "|" + e.messageID
    : undefined;
function sweep(e) {
  const t = now();
  const prefix = isObject(e) && typeof e.sessionID === "string" ? e.sessionID + "|" : undefined;
  const mine = callKey(e);
  for (const [k, v] of executing) {
    if (t - v.at > EXECUTE_TTL_MS || (prefix && k.startsWith(prefix) && k !== mine)) executing.delete(k);
  }
}
function noteBefore(e) {
  sweep(e);
  const k = callKey(e);
  if (!k || e.tool !== "execute") return;
  const v = executing.get(k);
  executing.set(k, { count: (v ? v.count : 0) + 1, at: now() });
}
function noteAfter(e) {
  const k = callKey(e);
  if (!k || e.tool !== "execute") return;
  const v = executing.get(k);
  if (v && v.count > 1) executing.set(k, { count: v.count - 1, at: v.at });
  else executing.delete(k);
}
// A subagent runs in a child session (parentID). The gate must never block a worker's own read, so an
// unknown answer counts as "subagent": the call is let through. A session's parent never changes.
const children = new Map();
async function isSubagent(ctx, sessionID) {
  if (typeof sessionID !== "string" || !sessionID) return true;
  if (!children.has(sessionID)) {
    const r = await withTimeout(ctx.session?.get?.({ sessionID }));
    const info = isObject(r) && isObject(r.data) ? r.data : r;
    if (!isObject(info) || info.id !== sessionID) return true;
    children.set(sessionID, typeof info.parentID === "string" && info.parentID !== "");
  }
  return children.get(sessionID);
}

// The large-read gate: ask the binary before a whole read or dump. It answers with a deny reason only when
// the user switched the gate on, a worker agent is installed and the file is large; the reason is thrown, which
// is how an OpenCode plugin refuses a call. Everything else, including any failure here, lets the call run.
const GATED = new Set(["read", "shell"]);
async function gate(ctx, e, cwd) {
  if (!isObject(e) || !GATED.has(e.tool) || !isObject(e.input)) return undefined;
  // A program's own call is the program's to read, and a subagent is never gated.
  if (await insideCodeMode(ctx, e)) return undefined;
  if (await isSubagent(ctx, e.sessionID)) return undefined;
  const reply = await run("shunt", {
    session_id: e.sessionID,
    hook_event_name: "PreToolUse",
    tool_name: e.tool,
    tool_input: e.input,
    cwd,
  });
  const out = reply?.hookSpecificOutput;
  return out?.permissionDecision === "deny" && typeof out.permissionDecisionReason === "string" ? out.permissionDecisionReason : undefined;
}

async function insideCodeMode(ctx, e) {
  if (e.codemode === true) return true;
  sweep(e);
  const k = callKey(e);
  if (e.tool === "execute" || !k || !executing.has(k)) return false;
  if (!registry.codemode.has(e.tool)) await ensureRegistry(ctx);
  return registry.codemode.get(e.tool) !== false;
}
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
  if (!isObject(e) || e.status !== "completed" || !isObject(e.result)) return;
  if (await insideCodeMode(ctx, e)) return;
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
    // execute.before tracks Code Mode programs in flight and applies the large-read gate. It never rewrites a
    // call. The one thing it throws is the gate's deny reason.
    try {
      await ctx.tool.hook("execute.before", async (e) => {
        let reason;
        try {
          noteBefore(e);
          reason = await gate(ctx, e, cwd);
        } catch {}
        if (reason) throw new Error(reason);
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
plugin._internal = { onAfter, run, partsOf, setNow: (f) => { now = f; }, setListTimeout: (ms) => { listTimeoutMs = ms; } };
export default plugin;
