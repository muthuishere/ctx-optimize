# ADR 2026-12-06: GitHub Copilot CLI as a native host (input compression, image optimisation, delegate routing, metrics)

Status: accepted by owner directive (build after the ADR; no sign-off wait). Branch `feat/ctx-copilot`, base db2e58b (origin/main).
Related: ADR 40 (lifecycle hooks), ADR 55 (image shrink), ADR 56 (OCR card), ADR 2026-11-30-karya-host,
ADR 2026-12-05 (host-native subagent routing), ADR 2026-12-06-opencode-host (the sibling branch `feat/ctx-opencode`, not on main yet).

## 1. What the Copilot CLI really offers (primary sources, 2026-12-06)

Sources: the GitHub docs sources `github/docs` `content/copilot/reference/{hooks-reference,custom-agents-configuration}.md` and
`copilot-cli-reference/cli-config-dir-reference.md`; `copilot help {config,permissions,environment,providers}` of the installed
**GitHub Copilot CLI 1.0.117** (`/opt/homebrew/bin/copilot`, npm `@github/copilot`, native binary); and the zero-cost runs in
`e2e/copilot/` (the real binary against a scripted fake Anthropic endpoint, `COPILOT_OFFLINE=true`, a dummy key, no GitHub account).
Everything marked OBSERVED was run on this Mac against 1.0.117; DOCUMENTED comes from the docs above.

| Question | Answer (evidence) |
|---|---|
| Hook config | JSON `{version:1, hooks:{<event>:[{type:"command", bash, powershell, command, matcher, timeoutSec, ...}]}}`. User level: `$COPILOT_HOME/hooks/*.json` (default `~/.copilot/hooks/`, `%USERPROFILE%\.copilot\hooks\` on Windows). Also `.github/hooks/*.json`, `settings.json` inline, plugins, policy dirs. All sources are combined and all entries run (DOCUMENTED). User-level files fire in `-p` runs (OBSERVED; repository-level files need folder trust, research G5). |
| Events | sessionStart, sessionEnd, userPromptSubmitted, userPromptTransformed, preToolUse, postToolUse, postToolUseFailure, agentStop, subagentStart, subagentStop, preCompact, permissionRequest, notification, errorOccurred. camelCase event name = camelCase payload; PascalCase name = VS Code/Claude-style snake_case payload (DOCUMENTED). 6 of them captured on 1.0.117 (OBSERVED). |
| Tool names | `bash` (`powershell` on Windows), `view`, `create`, `edit`, `glob`, `grep`, `web_fetch`, `task`, `ask_user`; MCP tools have their own names (DOCUMENTED). `matcher` is a regex anchored `^(?:PATTERN)$` against `toolName` for pre/postToolUse. |
| Replace a tool **result** | **Yes.** postToolUse stdout `{"modifiedResult":{"resultType":"success","textResultForLlm":"..."}}` is honoured for command hooks (DOCUMENTED; OBSERVED: the model received exactly the replacement text). |
| Rewrite tool **input** | **Yes.** preToolUse stdout `{"modifiedArgs":{...}}` (DOCUMENTED; OBSERVED on `view`: the model got the image from the rewritten path although the original path did not exist). |
| Failing calls | A tool that fails fires postToolUseFailure, whose output we never register: an error always reaches the model whole. **A bash command that exits non-zero is still `resultType:"success"`**; the exit code is only in a trailer line `<shellId: N completed with exit code C>` appended to `textResultForLlm` (OBSERVED). The shared decision needs the real exit code to keep error lines, so the adapter parses that trailer; a bash result with no such trailer (background / still running) is left alone. |
| Image results | `view` of an image returns `textResultForLlm:"Viewed image file successfully."` and the image rides out of band: **a postToolUse hook cannot see or replace it** (OBSERVED, with `COPILOT_PROVIDER_VISION=true` the fake model received a text block plus an `image/png` block). Copilot already downsizes it (a 165 KB 2400x1600 PNG reached the model as 50 KB). |
| File scope of a rewritten path | **File access is limited to the working directory and the system temp directory** (`copilot help permissions`, DOCUMENTED). A preToolUse path rewrite into a directory outside both raises a permission request: in `-p` it is **denied** ("Permission denied because no interactive user response was available"), interactively it prompts the user for a path they never named (OBSERVED, a copy under the worktree). A rewrite into the system temp dir passes silently (OBSERVED). |
| Hook failure semantics | Command **preToolUse is fail-closed**: a crash, a missing binary or any non-zero exit (including 127) DENIES the tool call (`"Denied by preToolUse hook ... (hook errored)"`, OBSERVED when my own probe hook crashed). Timeouts are always fail-open. postToolUse failures are logged and skipped. |
| Subagents / models | Custom agents are markdown files, `$COPILOT_HOME/agents/<name>.agent.md` (user level) or `.github/agents/`, frontmatter `name`, `description` (required), `model`, `tools` (aliases `execute|read|edit|search|agent|web`), `user-invocable`, `disable-model-invocation`; no effort field. `model` unset = inherits (DOCUMENTED). `copilot --agent <name>` selects one. |
| Models | The set is a server catalog plus BYOK (`COPILOT_PROVIDER_*`, `providers.json`); `copilot help config` prints the model ids it knows at that version, so discovery reads them and hard-codes none. |
| Session data | `$COPILOT_HOME/session-state/<id>/events.jsonl` is plain JSONL; `session.shutdown` carries `modelMetrics` (requests, input/output tokens per model) and `agentMetrics` per agent (`main` and sub-agents) (OBSERVED). This allows a real `delegate copilot audit`, unlike OpenCode's SQLite. |
| Skills / AGENTS.md | Copilot reads `AGENTS.md` and `~/.claude/skills` / `~/.agents/skills` natively (existing install behaviour, ADR 42), so there is no session-check hook beyond the existing sessionStart pointer. |

**What Copilot lacks (limitations to document, none worked around by pretending):**

1. No hook can alter an image the host already attached (postToolUse sees only the text line). The image lane is therefore a **preToolUse rewrite of `view`'s path**, and it is only safe into the system temp directory (permission scope above).
2. The OCR card (ADR 56) is **not offered on Copilot**: its menu points the model at variant copies the model must later `view`, and those would sit outside Copilot's file scope. `compress.image_mode ocr` degrades to the shrink lane on Copilot with the stats reason `host-file-scope`.
3. A bash result carries no machine-readable exit code except the trailer; with no trailer the result is not final and is left alone.
4. preToolUse is fail-closed, so the installed entry must never fail: the command is wrapped so a missing binary or any error exits 0 with empty stdout (the call then runs unchanged). postToolUse is fail-open natively.
5. Repository-level hook files and the `.claude/settings.json` cross-read need folder trust (research G5); we install only at user level, which fires in `-p` too.
6. No tool-result access for `task` (subagent) calls and MCP results are not allow-listed until their `toolName` shape is verified on a real MCP server: those pass through.

## 2. Decision

Copilot CLI becomes the fifth host (after Claude, Devin, Karya; OpenCode pending on its branch). **One thin hook file, the same shared decision.**

1. **Hook file** `$COPILOT_HOME/hooks/ctx-optimize-compress.json` (default `~/.copilot/hooks/`), written by `install --copilot --compress` / `config input-compress on` under the same `hooks` gate as Claude/Karya. It holds a `postToolUse` entry (matcher `bash|powershell|view|grep|glob|rg|web_fetch`) that runs `ctx-optimize hook post-tool --host copilot`, and a `preToolUse` entry (matcher `view`) that runs `ctx-optimize hook pre-tool --host copilot`, each with a `bash` AND a `powershell` command (Windows and WSL), `timeoutSec` 30 / 15. The pre-tool command is wrapped to always exit 0 (see limitation 4). The existing `ctx-optimize.json` (sessionStart pointer) stays a separate file, so switching compression on or off never touches it; it now honours `COPILOT_HOME` too. `uninstall` removes both.
2. **Input compression**: `hook post-tool --host copilot`. A camelCase payload parser (`toolName`, `toolArgs`, `toolResult.textResultForLlm`) feeds the same `compress.Decide` and the same switches (`input-compress`, `audit`), artifacts and rows as every other host (rows carry `host:"copilot"`). The reply is `{"modifiedResult":{"resultType":"success","textResultForLlm":<preview>}}`. The exit code comes from the `<shellId: ...>` trailer.
3. **Image shrink (ADR 55)**: `hook pre-tool --host copilot` on `view`: same decision and settings (`compress.image_max_edge`, `keep_days`), but the copy is written under the **system temp directory** (`<tmp>/ctx-optimize-copilot-<uid>/artifacts/images`, same content-addressed names and keep-days pruning) so the path rewrite stays inside Copilot's file scope. Reply `{"modifiedArgs":{...path...}}`; no `permissionDecision`, so Copilot's own permission flow still applies. A read of one of our copies passes through (as on every host).
4. **Delegate / subagent routing**: `delegatehost.CopilotAdapter` (`ctx-optimize delegate copilot on|off|status|models|audit`) writes managed `ctx-*.agent.md` files (marker, `model:` when the user chooses one, a `tools:` list that keeps read-only roles read-only) into `$COPILOT_HOME/agents/`; same ledger, idempotence and user-file refusal as the other adapters. Models are discovered (`copilot help config` list, `settings.json` model, agent files, saved custom models), never hard-coded; a role with no model inherits. `audit` sums `modelMetrics` from `session-state/*/events.jsonl` (main versus sub-agent via `agentMetrics`).
5. **Metrics**: nothing new; `host:"copilot"` rows land in the same `compress.ndjson`; `usage`, `status` and the dashboard group by host string.
6. **Wiring**: `install --copilot [--compress]` (the flag already exists), detection (`copilot` on PATH), `config input-compress on` writes the hook file when `copilot` is on PATH, `uninstall` removes it, `testpin` pins `COPILOT_HOME`.

Rejected: a Copilot extension/plugin or MCP tool (adds tool-definition tokens every turn; plugins add a marketplace/trust surface that user-level hook files do not need); rewriting `view`'s path into the store (permission denial, above); hooks under `.github/hooks/` or `.claude/settings.json` (folder trust, research G5, and they would write into the user's repo); porting the logic to a script (forks the decision).

## 3. Shared files touched (small, additive; coordinate with ctx-opencode, which edits the same lines)

`internal/app/hook.go` (a `--host copilot` branch at the top of `hookPostTool`), `internal/app/hook_pretool.go` (same in `hookPreTool`, `hookHost`), `internal/app/app.go` (install loop already lists copilot; lifecycle and uninstall notes), `internal/app/config_switches.go` (`ensureCompressionHooks` loop gains copilot), `internal/skills/hooks.go` (`COPILOT_HOME`, `RemoveHooks`), `internal/delegatehost/adapter.go` (registry), `internal/testpin/testpin.go`, `docs/hooks.md`, `docs/delegate.md`, `docs/cli.md`, `CHANGELOG.md`. Claude, Devin and Karya code paths are not edited, only branched around. The edits sit on the same lines the OpenCode branch changes (`replaceHost`, `agentTargets`, the registry, `testpin`); the merge resolution is "keep both".

## 4. Success checks

- Unit: payload/reply tables from the real 1.0.117 shapes (bash ok / non-zero / no trailer, view text, view image, grep, failure); installer idempotence, `COPILOT_HOME`, user-file refusal, uninstall; adapter Apply/Remove/Status/Audit with a temp config dir.
- Regression: the existing Claude/Devin/Karya hook tests untouched and green; `task ci` green.
- Real host, zero cost (`e2e/copilot/run.sh`, in klark session `ctx-optimize-test`, isolated temp HOME and `COPILOT_HOME`, fake model, dummy key): compress reaches the model; image copy reaches the model smaller; the failure paths (binary missing, bad config, tool error) leave the tool call and its result intact. Evidence table in section 5.

## 5. Evidence

Real host: GitHub Copilot CLI 1.0.117 (the unmodified binary), klark session `ctx-optimize-test`, isolated temp HOME / `COPILOT_HOME` / TMPDIR / store, scripted fake Anthropic endpoint (cost 0, dummy key, `COPILOT_OFFLINE=true`), no `--allow-all-paths`. Run: `bash e2e/copilot/run.sh`. Full log: `e2e/results/copilot-2026-12-06.md`. **57 passed, 0 failed**; the guard reports the owner's real ctx-optimize config, audit log and Claude/Devin settings UNCHANGED (an earlier run, 49/1, was discarded: the 1 was a wrong assertion, and the guard had caught another session's dashboard toggling the real global config, which is why a clean re-run is the evidence).

| Claim | Evidence (what the model received on the wire) |
|---|---|
| Compression reaches the model | `seq 1 3000` (13.9 KB) arrives as 440 B with an `Original:` pointer; artifact holds all 3000 lines; `read-lines` returns line 1500 exactly; row `host:copilot` bytes_out equals the bytes the model saw |
| Huge output (Copilot spills it) | `seq 1 60000`: Copilot hands the model a ~960 B stub naming its spill file; the hook reads the spill file and the artifact holds all 60000 lines (348,894 B in); the model sees under 1 KB |
| Exit status survives | `exit 3` run: the preview carries `exit status: 3` |
| Small and unfinished results | `echo` reaches the model untouched, no artifact, a `below-threshold` passthrough row |
| `view` text | a 13 KB file arrives as 818 B; larger files never reach the hook (Copilot answers "File too large to read at once", 148 B, above roughly 16-20 KB) |
| Image shrink | control (switch off) 2000x1333; hook on 1024x683; the original stays 2400x1600; the copy lives under the system temp dir; no permission denial in `-p` without `--allow-all-paths`; nothing in the store images dir |
| OCR mode degrades | `image-mode ocr` on Copilot gives a shrunk image (long edge 1024) with fallback reason `host-file-scope` |
| Failure paths | binary missing, bad config, crashing worker: the raw output reaches the model whole and the image view is NOT denied (the pre-tool wrapper exits 0); a failed `view` and a not-found `bash` reach the model as the host's error with no saving claimed |
| Delegate | managed `ctx-*.agent.md` written and removed; `--agent ctx-scout` loaded (its `tools:` list cut the offered toolset 19 to 9); lead `task` dispatch to `ctx-scout`: the sub-agent request carried the agent's model with a 7-tool set while the lead kept the session model; `delegate copilot audit` reads the real `session-state` and attributes the sub-agent turns |
| Interactive TUI | pty-driven real TUI: image view shrunk to 1024x683 from the temp-dir copy, hook row recorded, no permission prompt |
| Metrics / uninstall | `usage --compress` groups the run under `copilot`; `uninstall` removes both hook files |

Unit tests (hermetic, host config pinned): `internal/app` (payload and reply tables from the real 1.0.117 shapes, spill-file vetting, pre-tool image paths, never-fail-the-host), `internal/skills` (installer idempotence, `COPILOT_HOME`, foreign-file refusal, uninstall), `internal/delegatehost` (Apply/Remove/Status/Audit against a temp config dir).

### Limitations found while building (all documented, none worked around by pretending)

- **Model routing works on BYOK through the `task` tool, not through `--agent`.** Proven at zero cost: the lead (`COPILOT_MODEL`) dispatches `task` with `agent_type: ctx-scout` and the sub-agent's request carries the agent file's `model:` (lead on `claude-sonnet-mock`, sub-agent on `mock-sub-model` with the scoped 7-tool set; `delegate copilot audit` attributes the turns to it). Only `copilot --agent X` (the agent becomes the MAIN session) keeps the session model on BYOK. Hosted-model (subscription) sessions were not exercised; the `model:` line is Copilot's own documented field, so no cost saving is claimed beyond what the wire shows.
- **Huge shell output is handled through Copilot's spill file.** The path comes from the tool result, so it is vetted as untrusted input (regular, non-empty, owned by you, inside the system temp dir after symlink resolution, at most 64 MB, UTF-8, longer than the stub); anything else passes the stub through (`spill-unreadable`).
- **`view` text is only compressible below Copilot's own cap** (see the table): the hook covers the window between our threshold and the host cap.
- **Windows/PowerShell is untested** on a real host: the hook file carries a `powershell` command and the paths use `os.TempDir()`, but no Windows machine was available. Claude's Windows lane is covered elsewhere; this one is code-reviewed only.
- **The interactive TUI** was driven through a pty (`e2e/copilot/tui.py`, same fake endpoint, "Confirm folder trust" accepted for the session): the `preToolUse` shrink fired, the model received 1024x683 from the copy under the system temp dir, and the screen showed no permission prompt for the rewritten path. Only one TUI scenario (image) was driven; compression of text results is the same hook as in `-p`.
- **Version pin:** payload shapes are verified on 1.0.117; re-verify on a new major version.
