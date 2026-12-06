Original: /Users/muthuishere/ctxoptimize/artifacts/4d79173d5808c4dc.txt
Read specific lines: ctx-optimize read-lines /Users/muthuishere/ctxoptimize/artifacts/4d79173d5808c4dc.txt --from 4 --to 26
1 | # Lifecycle hooks (opt-in, off until switched on)
2 | 
3 | Turn compression on with **one command**: `ctx-optimize config input-compress on` (`--project` for one repo). It sets the
...
27 | 
28 | | | Claude Code 2.1.332 | Devin 3000.15.14 |
29 | |---|---|---|
30 | | Replace a Bash/exec result | **Yes, successful commands**, via `hookSpecificOutput.updatedToolOutput` in the tool's own response shape | **Yes**, same field, in Devin's `{success, output, error}` shape (Devin 2026.8.18 ignored it) |
31 | | Failing command (non-zero exit) | Delivered in full: the host fires `PostToolUseFailure`, whose output cannot be replaced | **Compressed**: Devin still fires `PostToolUse` with `success: true` and `error: null`, and the only sign of failure is the trailing `Exit code: N` in `output`; that code is kept as `exit status: N`. A `success: false` or non-null `error` result (the tool call itself failed…
32 | | Large output | full text read from Claude's `persistedOutputPath` | full text read from Devin's `overflow_path` (only a regular, non-empty file under `$TMPDIR/devin-overflows-*`, owned by you, ≤ 64 MB, UTF-8) |
33 | | What `install --compress` does | installs the hook | installs the hook (`--devin`) |
34 | | Other tools | **Compressed by size** (ADR 54): `Read`, `Grep`, `Glob`, `WebFetch` replaced in the tool's own object shape (a plain string is ignored for Grep, so the shape is mirrored; Glob/Grep file lists are replaced as the whole array); MCP tools via `updatedMCPToolOutput` | **Compressed by size**: every tool's `{success, output, error}` via `updatedToolOutput` |
...
104 | - `postToolUse`, matcher `bash|powershell|view|grep|rg|glob|web_fetch` → `ctx-optimize hook post-tool --host copilot`. Large results are replaced through `modifiedResult` with the same preview, thresholds, artifacts and audit rows as every other host (rows carry `host: copilot`). Same switches: `input-compress`, `text`, `audit`; no new config keys.
105 | - `preToolUse`, matcher `view` → `ctx-optimize hook pre-tool --host copilot`: an image over `image-max-edge` (default 1024) is read from a shrunk copy through `modifiedArgs`. No `permissionDecision` is sent, so Copilot's own permission flow still applies.
106 | 
107 | Both entries carry a `bash` and a `powershell` command. The pre-tool command is wrapped (`|| true` in bash; in PowerShell `$ErrorActionPreference = 'SilentlyContinue'; try { … } catch { } finally { exit 0 }`, so the exit is reached whatever the command does) because **Copilot's command `preToolUse` is fail-closed**: a crash, a missing binary or any non-zero exit would deny the tool call. With th…
108 | 
109 | How it behaves:
110 | 
111 | - **Shell results:** Copilot reports a non-zero exit as a successful result; the real status is only in the trailer `<shellId: N completed with exit code C>`, which the hook reads and which the preview keeps (`exit status: C`). A result with no trailer is a background or still-running command and passes through (`not-final`).
112 | - **Huge shell output (`bash` / `powershell` only):** Copilot swaps a very large output (seen at 340 KB; 13.9 KB was not spilled) for a ~1 KB stub that names a spill file under the system temp dir. The hook follows it only when the WHOLE result is that stub (starts with the notice, stub-sized, one `Saved to:`, the preview, the shell trailer) and the file is one Copilot could have written: named `<…
113 | - **`view` of text:** Copilot refuses files above roughly 16-20 KB itself ("File too large to read at once", about 150 B), so only the window between our threshold and that cap can be compressed. Images are out of band: no `postToolUse` hook can see them, which is why the image lane is the `preToolUse` path rewrite.
114 | - **Saved originals and image copies live in the system temp dir** (`<tmp>/ctx-optimize-copilot-<uid>/artifacts`, images under `artifacts/images`), not in the store. For results: the e2e showed that Copilot's shell is denied a path outside the working dir and the temp dir in `-p` (the preview's default `read-lines <store path>` came back "Permission denied"), so on Copilot the preview names `ctx-o…
115 | - **OCR card mode degrades to shrink on Copilot** (its menu would point the model at copies outside the file scope); the stats row records `host-file-scope`.
116 | - Allow-list: `bash`, `powershell`, `view`, `grep`, `rg`, `glob`, `web_fetch`. Everything else (`edit`, `create`, `task`, `ask_user`, MCP tools) passes through; MCP results are not compressed until their shape is verified on a real server.
117 | - Not covered: Windows/PowerShell was not run on a real host; the interactive TUI was driven for the image scenario only (pty, `e2e/copilot/tui.py`: shrunk copy delivered, no permission prompt); repository-level hook files are not installed (they need folder trust and would write into your repo).
118 | 
...
123 | The hook returns the original result untouched when: the output is small; the command is a `ctx-optimize` command
124 | (including `code run`); the command names an artifact path (a deliberate recovery read); the result already names an
125 | artifact; the result is an image or interrupted; the preview would not be smaller; the payload is not what we expect; or
126 | saving the artifact fails. A hook error never fails the tool call. Artifacts are local (`<store>/artifacts`, owner-only,
127 | removed after 7 days).
128 | 
129 | ## Images the agent reads (ADR 55)
130 | 
...
139 | - **OCR card mode (ADR 56, opt-in):** `config input-compress image-mode ocr` makes the hook point a read of Claude `Read` / Devin `read` at a
140 |   text card in `<store>/artifacts/images/` instead: the OCR text of the image, then a menu of pixel copies (`image-variants`, default 25,50;
141 |   a recommended size; the full-resolution copy). A read of anything in that folder passes through, and the card never names the original's path.
142 |   Any failure falls back to the shrink above. The card is a template (`<store-root>/image-card.md` or `.ctxoptimize/image-card.md`, placeholders
143 |   `{{path}} {{dims}} {{bytes}} {{engine}} {{ocr_text}} {{variants}} {{recommended}}`; `{{path}}` is the file name only). Engines: the OS's own OCR
144 |   (macOS, Windows, WSL via the Windows side), or your command (`image-ocr-command`, machine config only). Check it: `config input-compress image ocr-check`.
145 | - Passes through untouched: an image at or under the edge, GIF/WebP, a file that is missing, corrupt, over 64 MB or over 40 megapixels, a
146 |   relative path with no `cwd`, `~/` paths, any other tool. A hook error never fails the read.
147 | - Devin keeps its own cap (1344 px for a 1920x1080 original), so on Devin the saving is 1344 → 1024 on the long edge.
148 | - Not possible from a hook, on either host: Claude `@file.png` (attached before any hook runs) and pasted images (no hook sees the
149 |   bytes). Ask the agent to read the file instead of @-mentioning it. Shrinking the clipboard before paste is a klark feature, which can
150 |   call `ctx-optimize image shrink <png>`.
151 | - By hand: `ctx-optimize image shrink shot.png [--edge 800]` prints the path to read.
152 | - Copies count against `input-compress max-store-mb` with the saved outputs (oldest first, never anything under a minute old), `status` lists them (count, bytes, folder), and each read adds one numbers-only `image` row to `compress.ndjson` (dimensions, estimated tokens ceil(w/28)*ceil(h/28), reason shrunk/small/unsupported/error), shown by `usage --compress` and the dashboard. There is no purge ve…
153 | - Copies older than `input-compress keep-days` (default 7) are removed when a new one is written.
154 | 
155 | ## The shunt gate: large reads go to the cheap worker (ADR 2026-12-06)
156 | 
157 | Opt-in, off by default, Claude Code only. A frontier lead model that reads a 2,000-line file whole pays for every line on every later turn. With the gate on, the first WHOLE read of a large file is denied with a one-paragraph reason that points at the cheap read-only `ctx-scout` subagent (the role `ctx-optimize delegate claude on` installs, haiku by default); the subagent reads the file and return…
158 | 
159 | ```
160 | ctx-optimize delegate claude on                      # installs the ctx-scout role (once)
161 | ctx-optimize config input-compress shunt-mode route  # sets the mode AND installs the Claude hook; restart Claude Code
...
165 | 
166 | | setting | stored key | default | values | per repo |
167 | |---|---|---|---|---|
168 | | `shunt-mode` | `compress.shunt_mode` | `off` | `off` or `route` (anything else is refused) | yes |
169 | | `shunt-lines` | `compress.shunt_lines` | 350 | whole number, 0 = default | yes |
170 | | `shunt-bytes` | `compress.shunt_bytes` | 65536 | whole number, 0 = default | yes |
171 | 
172 | `ctx-optimize config input-compress` lists all three with their effective value and source; `... shunt-mode` alone prints the value. Setting `route` prints the install result, warns when no `ctx-scout` exists yet, and reminds you to restart Claude Code.
...
180 | | call | gated when | passes untouched |
181 | |---|---|---|
182 | | `Read` | no `offset`, `limit` or `pages`, a regular file, over `shunt-lines` lines OR over `shunt-bytes` bytes | any ranged read, a file at or under the threshold (350 lines is allowed, 351 is not), a missing file, a directory, `~/` paths, PNG/JPEG/GIF/WebP (the image hook owns them), PDF, notebooks |
183 | | `Bash` | ONE simple command: `cat`/`less`/`more`/`bat`/`nl` of a large file, or `head`/`tail` with an explicit count over `shunt-lines` (`head -n 4000 f`, `tail -n +10 f`) | `head f`, `head -5 f`, `tail -20 f`, `tail -f f`, `head -c N f`, `sed -n 10,40p f`, `grep`, `awk`, `wc`; ANY command with a pipe, redirect, `&&`, `;`, glob or substitution is not parsed and passes; the one exception is a sin…
184 | 
185 | **Safe fallback: the original call runs** when the mode is not `route`, the config is unreadable or malformed, the host is not Claude Code (Devin and Karya are unchanged: the matcher is case-sensitive and the binary checks the host), the hook input carries `agent_id` (the call is a subagent's own, so the worker is never blocked from the file it was sent to read), no `ctx-scout` agent file exists (…
186 | 
187 | **Failure paths (checked on a real host, see the ADR's evidence):** no `ctx-scout` installed, an unreadable or malformed config, a hook binary that is missing from `PATH` (Claude reports a non-blocking hook error and runs the original call), and a `Read` that fails on its own (missing file) all end with the original call running; none blocks a session.
188 | 
189 | **Limitations.** Claude Code only (Devin, Karya, Codex and Copilot pass through; Devin's tool names and deny shape are unverified). It routes; it cannot make the lead delegate, so the saving exists only when the lead follows the reason, and the first denied read costs one extra turn. Claude Code loads a new hook entry at session start. Both worker and lead are haiku by default on the benchmark, so…
190 | 
191 | **No model is called by the gate.** It answers `permissionDecision: "deny"` and a reason; the lead decides whether to start the subagent. That is also the main limit: the saving exists only when the lead then delegates and the brief is smaller than the file. `usage --compress` prints one `shunt:` line (large reads seen, denied, passes by reason, and the lead tokens the denied reads would have cost…
192 | 
193 | How it differs from Spotify's plugin: `head -5 big` and `tail -20 big` are not blocked there and are here; a pipe anywhere disables their check, ours parses only a single simple command; their gate counts lines only (a minified one-liner passes); it cannot tell the lead from the worker; it still blocks when the worker is not set up; it uses the deprecated `{"decision":"block"}` shape. Their worker…
194 | 
195 | ## OpenCode (ADR 2026-12-06-opencode-host)
...
199 | `<config>/plugins/ctx-optimize.js` (`<config>` = `$OPENCODE_CONFIG_DIR`, else `$XDG_CONFIG_HOME/opencode`, else `~/.config/opencode`),
200 | under the same `hooks = ALL` gate as Karya. A file of that name that is not ours is never overwritten or removed; `uninstall`
201 | removes only ours. The plugin has no logic: it registers `ctx.tool.hook("execute.after")` (and `execute.before`, only to know when a Code Mode program is running), pipes each completed call to
202 | `ctx-optimize hook post-tool|pre-tool --host opencode`, and applies the reply. It fails open: a missing binary, a crash, a timeout (15 s)
203 | or a bad reply leaves OpenCode's own result untouched. Override the binary with `CTX_OPTIMIZE_BIN`.
204 | 
205 | | | OpenCode v2 |
206 | |---|---|
...
223 | - `audit` for `delegate opencode` reports nothing: OpenCode sessions are SQLite and the main binary has no database driver.
224 | - OpenCode itself keeps only the **last 2000 lines** of a shell result (the rest is in its own `shell/*.out`) before the hook runs, so the saved artifact holds that tail, and the preview says so. The OCR card uses the Claude wording.
225 | - Reading a saved artifact (`~/ctxoptimize/<repo>/artifacts/...`, outside the project): verified on a real OpenCode 2.3.0 `run` that both `ctx-optimize read-lines` (shell) and the read tool work with no `external_directory` rule set. In an interactive session with a stricter permission rule OpenCode may ask for that path; `read-lines` stays the first choice in the preview.
226 | - Verified on a real OpenCode v2.3.0 session (klark `ctx-optimize0test`, free local model, 19 of 19 checks: shell, failing command, image, artifact reads, MCP direct and Code Mode, binary missing, bad config, tool error). Evidence: ADR 2026-12-06-opencode-host section 5 and `e2e/results/opencode-2026-12-06-55895.md`. Re-run: `KLARK_SESSION=ctx-optimize0test MODEL=<provider/model> bash e2e/opencode…
227 | 
228 | **Install, defaults, examples (OpenCode).**
229 | ```sh
230 | ctx-optimize config input-compress on        # text + image; writes <config>/plugins/ctx-optimize.js when OpenCode is found
...
254 | marketplace with `version` and `sha` pins) and Devin has `plugins install`. Either would still need the `ctx-optimize`
255 | binary on `PATH`, and the private-repository credential flow is not described in the reference we read, so the npm /
256 | GitHub-release binary remains the one distribution. We will revisit when a team needs a one-command private install.

## AGY / Google Antigravity CLI (ADR 2026-12-07-agy-host) — EXPERIMENTAL

`config input-compress on` (or `install --agy --compress`) adds ONE owner entry, `"ctx-optimize"`, to `~/.gemini/config/hooks.json` when `agy` is on PATH or `~/.gemini` exists (hooks = ALL). Other owners (klark, herdr) are never touched; a second run is byte-identical; `uninstall` removes only our key (and the file when that leaves it empty).

- `PostToolUse` (grouped: `matcher` + `hooks`), matcher `run_command|view_file|grep_search|find_by_name|list_dir|read_url_content` → `ctx-optimize hook post-tool --host agy`. A large result is replaced through `overwriteResult` with the same preview, thresholds, artifacts and audit rows as every other host (rows carry `host: agy`). Same switches: `input-compress`, `text`, `audit`; no new keys.
- **AGY truncates a long result itself before the hook runs** and names the whole output in a file under its own brain directory. The hook follows that file only when it sits under the conversation's `artifactDirectoryPath`, is a regular file named `output.txt` and is within 64 MB; anything else is not read. The exit code is read from AGY's "Command exited with code N." line and kept in the preview.
- Instructions: AGY reads `AGENTS.md` / `GEMINI.md` natively, so `init`'s AGENTS.md block already reaches it; there is no session hook.
- **Not built, by evidence:** no `PreToolUse` hook (AGY treats a PreToolUse reply without a `decision` as a block, and no image lane is proven: the earlier e2e saw AGY return text for an image read), no routing/shunt, no delegation (no native "delegate to X" setting was found), no `UserPromptSubmit` pointer. A subagent call is distinguishable in a payload (`conversationId != rootConversationId`, documented, not run).
- Verified on agy 1.5.25 only, against a fake model (`e2e/agy/run.sh`, 5/5 in klark session ctx-optimize0test): the model received a 420-byte preview of a 16,894-byte result. Payloads: `internal/app/testdata/agy/1.5.25/`. The real-model, Google-auth path was not run.
