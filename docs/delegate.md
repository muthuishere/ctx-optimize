# delegate: a bounded worker loop on your own model

`ctx-optimize delegate run` hands a specified job to a model **you** configure, in an agent loop with read/search/write/edit tools confined to one workspace. It exists so a parent agent (Claude Code, Devin) can offload large implementation work; the parent then verifies the result itself. Nothing runs automatically, and there is **no default model or endpoint**.

```
ctx-optimize delegate status
ctx-optimize delegate run --task-file task.md [--workspace DIR] [--resume SESSION]
                          [--max-turns N] [--run-seconds N] [--run-tokens N]
ctx-optimize delegate cancel SESSION
```
Output is one JSON object: `state` (`done` | `incomplete` | `failed` | `cancelled`), `session`, `turns`, `usage`, `limit` (`maxTurns` | `tokens` | `timeout`), `changed_paths`, `commands`, `denied`, `report_ref`, `text`. **`done` only means the worker stopped.** It is not proof the work is correct: re-run the acceptance commands yourself.

## Configure (`~/ctxoptimize/config.yaml`, section `worker`)
See `config.example.yaml`. The credential is an env-var NAME or an exec argv, never a value; a remote endpoint must name one. A self-hosted loopback endpoint needs none.

## What the worker can and cannot do
- Tools: `read`, `write`, `edit`, `grep`, `glob`, `apply_patch`, `todowrite`. `webfetch`, `websearch`, `question`, MCP servers, skills and sub-agents are **not** offered.
- Paths: confined to `--workspace` (symlinks resolved; any `..` segment is refused; the delegate state directory is off limits); `.env*`, `*.env`, `.git`, `.ssh`, `.aws`, `.docker`, `.npmrc`, `.git-credentials`, `credentials.json`, kubeconfig, key and certificate files (`*.pem`, `*.key`, `*.p12`, `*.pfx`, `*.jks`), Terraform state and vars are refused, and grep/glob results from such files are dropped.
- Shell: **off by default.** With `allow_shell: true` and a `shell_allow` list, only commands starting with an allowed prefix run, with no pipes, chaining, substitution, quotes, brackets or redirects, no absolute or parent paths, and none of the flags that write elsewhere or run another program (`-o`, `-exec`, `-toolexec`, `-vettool`, `-coverprofile`, `-cpuprofile`, `--script-shell`, ...), in a fresh empty environment (`env -i`, `GOPROXY=off`, `-mod=readonly`: no module downloads). **This is a filter, not a sandbox**: a worker that can write a file and run `go test` runs its own code with your privileges. Run the whole thing in a container or VM if you need isolation.
- Environment: the process environment is cleared after the credential is resolved; the shell sees only `PATH`, a private `HOME` and a recursion marker.
- Budgets: turns, whole-run tokens, whole-run seconds, all enforced; a breach ends the run `incomplete` with the limit named.
- No recursion: a delegated worker cannot call `delegate`.
- Transcripts: `~/ctxoptimize/delegate/<session>.json` (dir `0700`, file `0600`; they contain file contents), deleted after `retention_days` and by `delegate cancel`.

## Limits
Verification is the caller's job (#32). Tool-calling quality depends on your model. The token cap is checked after each model call, so a run can overshoot by one call (tool calls requested in that over-budget turn are refused). Windows shell allowlisting is not supported in this slice.
