# ADR 41 — optional ToolNexus decision and completion models (issue #25)

Status: IMPLEMENTED on branch feat/25-toolnexus-integration, awaiting owner review. Owner direction: "implement now".

## Problem
Future features may want a model to classify or complete. The binary is deterministic and dials the network only at the
user's command. We need ONE reusable, optional foundation, with no second model client, no JevX/ASKX dependency, no
repo-level model config, and no way for a model failure to disturb the graph.

## Verified against ToolNexus (module github.com/muthuishere/toolnexus/golang, pinned v0.30.0, the latest tag)
- Decision API = `CreateClassifier(ClassifierOptions)` + `Ask(ctx, c, state, []JudgeQuestion)` (System One wire, `Noul`/`Choice`
  questions, banded answers). Credential is an env-var NAME (`ClassifierOptions.APIKeyEnv`), read at call time.
- Completion API = `CreateClient(ClientOptions)` + `Client.Run(ctx, prompt, nil)` (nil toolkit = no tools, `MaxTurns: 1`).
  Credential is `APIKey` (a value) or `APIKeyEnv`; a keyless client is refused on every host.
- Neither reads a YAML config file. The only documented schema is the routing-registry contract in SPEC.md
  (`base_url`, `style`, `api_key_env`, `models`); `config.example.yaml` follows those key names.
- Neither can run an executable to obtain a secret. So the only adapter needed is ours: resolve the secret
  (env name, or exec argv), then hand it over (`APIKey`, or a process-private env var for the classifier) for the one call.

## Decision
1. **One global file**: `<store root>/config.yaml` (default `~/ctxoptimize/config.yaml`), beside `config.json`; `--store` /
   `CTX_OPTIMIZE_STORE` already redirect it. Sections `decision` and `completion`, each independently optional:
   `base_url`, `model` (both REQUIRED: no default endpoint or model), `style` (completion: openai|anthropic),
   `api_key_env` XOR `api_key_exec{command,args,name}`, `timeout_seconds`, `retries` (default none), `max_tokens`
   (completion). Unknown keys, URL-embedded credentials and a non-loopback endpoint without a credential reference are
   rejected, so ToolNexus' implicit provider env vars can never be picked.
2. **Credentials**: env NAME (process env, then the machine-global `~/.config/ctx-optimize/.env`; the repo `.env` is NOT
   consulted) or a trusted executable run as exec argv `[command, args..., name]`, no shell, 10 s timeout, 64 KB cap,
   stdout trimmed is the secret, stderr discarded. Errors name the variable/command, never a value; every library error
   passes through `sources.Scrub` with the resolved value.
3. **Surface**: `ctx-optimize model status` (local, free, names only) and `model test decision|completion` (one explicit
   call). Nothing else calls a model. No fallback models, no retries unless configured, redirects are never followed
   (a credential must not be replayed to another host).
4. **Where the code lives: the companion**, decided by measurement (below). `internal/model` (config, secrets, status,
   bridge) is stdlib + yaml and is in the main binary; `internal/model/call` (the only importer of ToolNexus) links only
   into `ctx-optimize-adapters`, which gains `model test|decide|complete`. Main execs it exactly like `capture`. The
   reusable API is `call.Decide(ctx, *Section, state, []Question)` and `call.Complete(ctx, *Section, prompt)`.

## Measurement (darwin/arm64, Go 1.26, load average 13-20 so wall times are noisy; sizes are exact)
| binary | before | ToolNexus linked into main | this change (companion) |
|---|---|---|---|
| ctx-optimize | 53,117,474 B | 54,048,930 B (+931 KB, +1.8%) | 53,135,442 B (+18 KB) |
| ctx-optimize-adapters | 28,760,690 B | n/a | 30,064,610 B (+1.3 MB) |

`GODEBUG=inittrace=1` with ToolNexus in main: `toolnexus/golang` init 0.30 ms and 206 KB / 2,524 allocs, plus
`jsonschema-go` 0.06 ms and 81 KB: about +0.4 ms of init on every invocation of a ~5 ms process. Best-of-7 `version`
wall time was 5 ms vs 5-7 ms under load, inside the noise. It is small, but every command would pay it for a feature that
is off by default, and the doctrine puts network-capable dependencies in the companion. Main therefore links no ToolNexus
(`go list -deps ./cmd/ctx-optimize | grep toolnexus` is empty) and its hot paths are unchanged.

## Out of scope (unchanged)
Model-based compression, output delegation / next-action routing, image/OCR, any automatic call, background service,
repo-level config, a profile layer, JevX/ASKX.

## Verification
`task ci` green; config, secret and mock-endpoint tests in `internal/model` and `internal/model/call`; app tests prove
unconfigured = no change and a malformed config leaves `card`/`query`/`status`/`config` untouched; the env-gated
`TestModelTestEndToEnd` (`CTX_OPTIMIZE_TEST_BRIDGE=1`) drives the two real binaries against an httptest mock.
