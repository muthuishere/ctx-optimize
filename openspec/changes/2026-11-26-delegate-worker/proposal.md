# ADR 43 — `delegate`: a bounded worker loop on the user's model (issue #31)

Status: owner-agreed 2026-11-26 (via CEO), including the doctrine change below. Spike: docs/spikes/31-worker-loop.md (independent review applied).

## Decision
1. New verb `ctx-optimize delegate status|run|cancel`, executed by the **companion** (`ctx-optimize-adapters`), which already links ToolNexus (ADR 41). The main binary links no ToolNexus and no model code; a test enforces it.
2. **Doctrine change (CLAUDE.md):** the companion dials only at the user's command. Besides `add`/`up`/`capture` this now includes `model test` (ADR 41) and `delegate run` (this ADR): worker runs are user-invoked, use the model the user configured, and **never run automatically**.
3. Config: a third optional section `worker` in `~/ctxoptimize/config.yaml`. No default model, endpoint or credential; remote endpoints must name a credential.
4. Hard bounds: turns, whole-run tokens, whole-run time; breach ends `incomplete` with the limit named.
5. Tools: `read, write, edit, grep, glob, apply_patch, todowrite` confined to the workspace; `webfetch`/`question` explicitly off (they are on by default in ToolNexus); no MCP, skills or sub-agents; no recursion.
6. Shell off by default; when on, an argv-prefix allowlist with no shell syntax, in `env -i`. Documented as a filter, **not a boundary**.
7. Secrets: the key is resolved first, the process environment is then cleared (ToolNexus does not set a child's environment); `.env`-class paths refused; errors pass the scrub choke; transcripts `0600`/dir `0700`, retention, wiped on cancel.

## Verified findings that shaped it (toolnexus v0.30.0)
`ConfineToBaseDir` does not cover `bash`; the library never sets `cmd.Env`; `webfetch` is a default builtin; a hook error aborts without a status (so the token cap cancels the context instead); `apply_patch` carries paths inside `patchText`.

## Tests
`internal/delegate/run_test.go` (mock OpenAI endpoint, no spend): multi-file coding with `go test`; malformed tool call; paths outside the workspace (`../`, absolute, symlink); `.env` never reaches the model; shell off by default and the allowlist matrix; turn, token and time caps; cancel wipes the transcript; resume carries the transcript and refuses a path-like id; echoed key scrubbed; no recursion; context overflow is a failure, not a hang; empty worker environment; only bounded tools offered; `apply_patch` paths checked; transcript permissions and retention. `internal/app/delegate_test.go`: unconfigured refuses and dials nothing, recursion refused, main binary links no ToolNexus, real-binary end-to-end (env-gated `CTX_OPTIMIZE_TEST_BRIDGE=1`). `internal/model`: worker validation.

## Not done (explicit)
OS sandbox; Windows shell allowlist; MCP servers for the worker; integration of the report with #24 compression and the #32 verifier (separate slices); a priced cost cap.
