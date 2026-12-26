---
title: Team server
description: "One place that holds the graphs of your team's repos. Your CLI and agent ask it like the local graph. Runs in a container; everything it keeps is in one bucket."
---

Your own graph stays on your machine and is always the default. A team server is for the rest: repos you have not checked out, or a machine where you do not want to build one.

It is the same program: `ctx-optimize serve` with a `server.yaml`. People add repos by address, the server keeps them in sync, and everyone's CLI and agent can ask.

## Use one

```text
ctx-optimize profile add team https://ctx.example.com --token '${env:CTX_TOKEN}'
ctx-optimize profile use team                # this repo asks the server from now on
ctx-optimize profile use local               # back to your own graph
ctx-optimize card CreateInvoice --profile team   # one command only
ctx-optimize profile                         # list, and whether each one answers
```

`query`, `card`, `affected` and `change-plan` then go to the server. The commands and answers are the same, below one line that says where the answer came from:

```text
[team: github.com/acme/api @ 1a2b3c4, built 2 h ago]
```

- **The server knows its branch, not yours.** Before you edit code, use `--profile local`. The first line says so when your checkout is on another commit; it does not see uncommitted edits.
- The repo is found by its git `origin` address. For another repo: `--path github.com/acme/web`, or `--path web` if only one has that name.
- Server down: an error that names `--profile local`. It never switches by itself.
- `up`, `add` and `sync` always work on your machine.
- Profiles are in `~/ctxoptimize/profiles.yaml`. A repo cannot set one for you.

## Run one

You need a private bucket (S3, R2, MinIO or another that supports conditional writes) and two tokens of at least 16 characters.

1. Put a `server.yaml` in the bucket. It holds names of secrets, never values:

```yaml
# s3://YOUR-BUCKET/team/server.yaml
tokens:
  read: ${env:CTX_READ_TOKEN}      # look things up
  admin: ${env:CTX_ADMIN_TOKEN}    # also add, sync and remove repos
repos:
  allow: [github.com/YOUR-ORG/*]   # nothing else can be added
git:
  hosts:
    github.com: {login: "${env:CTX_GIT_GITHUB}"}   # only for private repos; a read-only token
```

2. Start it from a checkout of ctx-optimize, with `CTX_SERVER_DATA=s3://YOUR-BUCKET/team`, the `AWS_*` variables and the tokens set:

```text
docker compose -f deploy/compose.yaml up -d --build
```

For Kubernetes, use [`deploy/kubernetes.yaml`](https://github.com/muthuishere/ctx-optimize/blob/main/deploy/kubernetes.yaml) with an image in your registry. Put your https proxy in front of either.

3. Add repos, in the browser or from the CLI with an admin profile:

```text
ctx-optimize server onboard github.com/acme/api --profile admin
ctx-optimize server repos | sync api | remove api
```

Each repo is synced every 5 minutes (`sync_every`), and only when it has a new commit.

**No bucket?** Put `server.yaml` in `~/ctxoptimize/` and run `ctx-optimize serve`. Everything stays in that folder. Without `tokens` it makes its own, in `~/ctxoptimize/server.token`.

## More people

The container keeps only a cache. Config, repo list, code and graphs are in the bucket, so start more containers on the same bucket when one is not enough. If one is lost, a new one fetches what it needs and answers.

What Kubernetes (the repo, 40 modules) takes, in one container limited to 4 GB:

| | |
|---|---|
| Add it | 3.6 min of git, 19 s to build |
| Sync one changed file | 7 to 8 s; a second container has it 2 s later |
| An empty container joins, 3 repos | about 5 s |
| In the bucket | 78 MB per version; old ones go after an hour or two |
| On the container's disk | 0.9 GB to answer, 2.2 GB more to sync |
| Memory, busiest test | 3.3 GB |
| Different lookups, 32 clients asking non-stop | about 430 a second, half within 45 ms |
| Questions that need the whole graph (a filter such as `--kind`) | 7 to 10 a second; beyond that the server says it is busy |

Git takes that long because the whole history is fetched: `change-plan` names files that change together. `history: off` fetches only the newest commit and gives that up.

## Know this

- It has been tried in containers on one machine, with MinIO as the bucket. Your network adds its own time to every answer.
- **Everyone with the read token sees every repo on the server.** Run two servers if that is not right.
- **Whoever can read the bucket can read the code; whoever can write to it can change the answers.** Keep it private.
- **Nothing in a repo is run.** Adapters, database sources, remote commands and grammar packs are skipped, `.env` files are deleted from the server's copy, and a repo whose config names a folder outside itself is refused.
- A graph can be too big for the container's memory. Exact names still work; filters and unknown names are refused.
- One branch per repo.
- The browser page has lookups, repos and git settings. The graph viewer is only in the [local dashboard](/ctx-optimize/dashboard/).
