# Optional models: `decision` and `completion`

ctx-optimize is deterministic: no model runs unless you configure one **and** invoke it. This page is the foundation
only (ADR 41, issue #25): one config file, two optional APIs, and a `model` verb to prove they work. Nothing in
`query`, `card`, `add`, `up`, `code` or compression calls a model, and none will without its own decision.

## The config: one global file

`<store root>/config.yaml`, default `~/ctxoptimize/config.yaml` (next to `config.json`; `--store` or
`CTX_OPTIMIZE_STORE` moves it). There is no per-repo model config and no profile layer. Copy
[`config.example.yaml`](../config.example.yaml) and edit.

```yaml
decision:                  # either section may be absent
  base_url: https://api.typesafe.ai/v1
  model: jev-latest
  api_key_exec: {command: node, args: [/path/to/print-secret.mjs], name: TYPESAFE_API_KEY}
  timeout_seconds: 10
completion:
  base_url: https://openrouter.ai/api/v1
  style: openai            # openai | anthropic
  model: openai/gpt-4o-mini
  api_key_env: OPENROUTER_API_KEY
  max_tokens: 512
```

| key | meaning |
|---|---|
| `base_url`, `model` | required; there is no default endpoint or model and no fallback provider |
| `style` | completion only: `openai` or `anthropic` (decision always speaks the System One wire) |
| `api_key_env` | the NAME of an env var: process env, then `~/.config/ctx-optimize/.env`. The repo `.env` is not read |
| `api_key_exec` | `{command, args, name}`: run `command args... name` directly (no shell); trimmed stdout is the secret; stderr discarded; 10 s timeout |
| `timeout_seconds` | per request (default 30) |
| `retries` | default 0: a failed paid call is not re-sent |
| `max_tokens` | completion only |

Rules enforced when the file is read: unknown keys, a credential embedded in `base_url`, both credential forms, a
secret VALUE where an env NAME belongs, and a non-loopback endpoint with no credential reference are all errors
(loopback `localhost`/`127.0.0.1`/`::1` may omit the credential for local servers).

## The verbs

```
ctx-optimize model status                      # what is configured; names only, no secret read, no network
ctx-optimize model test decision|completion    # ONE explicit call to the configured endpoint
```

With no `config.yaml`, `status` says nothing is configured and `test` refuses before calling anything. A malformed
file makes only `model` fail; every other verb is untouched. The secret never appears on argv, stdout, stderr, errors,
or the audit log: errors name the env var or command only, and library errors are scrubbed with the resolved value.

## How it is built

- **ToolNexus, not a new client.** Decision = `toolnexus.CreateClassifier` + `Ask`; completion = `toolnexus.CreateClient`
  + `Run` with no toolkit. Pinned to `github.com/muthuishere/toolnexus/golang v0.30.0`. No JevX or ASKX code or binary.
- **Companion binary.** ToolNexus links only into `ctx-optimize-adapters` (like the DB drivers), so the main binary
  stays free of it (+18 KB, no init cost; the companion grew 1.3 MB). `model test` execs the companion with the store
  path on argv and nothing else; it is installed beside the main binary by npm and release archives.
- **Reuse API** (Go, `internal/model/call`): `Decide(ctx, *Section, state, []Question) ([]Answer, error)` and
  `Complete(ctx, *Section, prompt) (CompletionResult, error)`. The companion also offers `model decide` (JSON on
  stdin: `{state, questions}`) and `model complete` (prompt on stdin) for callers that cannot link it.

## Limitations

- ToolNexus' classifier accepts a credential only as an env-var name, so for the decision API the resolved secret is
  staged in a process-private env var (`CTX_OPTIMIZE_MODEL_DECISION_KEY`) of the short-lived companion process for the
  duration of that one call, then removed. That is a short staging window in which the value sits in that process's
  environment (readable by the same user through the OS process tools, like any env-var credential). Completion passes
  the key by value and has no such window. The companion process exits right after the call.
- Config parse errors name the line and the kind of problem, never the value, so a secret pasted into the wrong field
  is not echoed.
- `status` does not verify the credential exists; `test` does.
- No streaming, tools, conversation history, caching, or image input is exposed. Redirects are not followed.
- The `exec` helper is trusted: it runs with your environment and is only as safe as the program you name.
- ToolNexus has no config-file loader, so the YAML keys follow its registry contract by convention rather than being
  parsed by it.
