# Profiles and a team server

**Status:** accepted, 2026-12-26. Reasons, measurements and limits: `docs/adr/2026-12-26-query-server.md`.

## Why

A graph lives on one machine. A team wants one place that holds the graphs of its repos, kept in sync, that everyone's CLI and agent can ask, including about repos they have not checked out.

## What changes

- The CLI has profiles. `local` is always the default; a remote is chosen per repo or per command.
- `ctx-optimize serve` becomes a team server when `~/ctxoptimize/server.yaml` exists.
- Secrets are written `${env:NAME}`, `${sec:NAME}`, `${file:PATH}`, with room for more.
- A container needs only a bucket address: config, repo list, code and graphs live in S3, and more containers can share them.
- `remote pull` leaves a store that answers fast; the sample push scripts no longer copy the index.

## Requirements

**Profiles**
- With no profile configured, no verb behaves differently and none opens a network connection.
- Order: `--profile`, `CTX_OPTIMIZE_PROFILE`, `profile use` for this repo, `local`.
- Profiles are read only from the person's own config. A repo's config can never set a server or a secret reference.
- `query`, `card`, `affected` and `change-plan` print through a remote exactly what they print locally for the same graph, below one source line.
- Remote not reachable, refused or too old: an error that names `--profile local`, non-zero exit. Never an empty answer, never a silent switch.
- `up`, `add` and `sync` always act on this machine.

**Secret references**
- Unknown source, missing name or empty value: an error with the reference, never the value.
- A plain value where a reference belongs is refused. Values never appear in output, errors, logs or the audit log.

**Server**
- No `server.yaml`: `serve` is byte for byte what it is today, writes still from this machine only.
- Every `/v1/` request needs a token. The empty page, its style and script, `/healthz` and `/readyz` do not. Read token: lookups. Admin token: also onboard, sync, remove.
- No `tokens` configured: made once, kept in `server.token` (mode 0600), the path printed and never the value. A configured but empty token stops the server.
- Onboarding accepts only `host/owner/repo` matching `repos.allow`, uses the machine's git, never prompts, never runs hooks or submodules.
- Settings page, admin only: built-in plugins, git first, each with a form and a test. Saved in `plugins.yaml`; `server.yaml` wins and cannot be widened from the page. No secret values, only `env`/`sec` names starting `CTX_GIT_`. No plugin upload.
- Nothing from an onboarded repo is executed: no adapters, no live sources, no remote commands.
- One build at a time; lookups go on during a build and give the answer from before or after it.
- A cached answer is never given for a graph or a binary other than the one that made it. The cache has a size limit.
- Onboard, sync and remove are written to the audit log.

**Bucket**
- With `CTX_SERVER_DATA=s3://...` nothing that matters is kept on the container: a new one on an empty disk gives the same answers.
- Code, graph and commit of a repo switch together. A failed or half-finished upload is never live.
- Several containers on one bucket: a lost race never loses another repo from the list, and an answer always matches the commit it names.
- Tokens must be configured. No key, token or git login is ever written to the bucket.

**Existing dashboard on a team server**
- It is not loaded. No request is trusted for coming from this machine.
- A repo cannot supply grammars, sources, `.env` values, adapters or remote commands to the server.
