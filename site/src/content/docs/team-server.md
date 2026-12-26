---
title: Team server
description: "One place that holds the graphs of your team's repos. Your CLI and agent ask it like the local graph. Runs in a container; everything it keeps is in one bucket."
---

Your own graph stays on your machine and is always the default. A team server is for the rest: repos you have not checked out, or a machine where you do not want to build one.

It is the same program, `ctx-optimize serve`, in a container. People add repos by address, the server keeps every branch they use in sync, and everyone's CLI and agent can ask.

## Use one

```text
ctx-optimize profile login team https://ctx.example.com   # once per machine, in the browser
ctx-optimize profile use team                # this repo asks the server from now on
ctx-optimize profile use local               # back to your own graph
ctx-optimize card CreateInvoice --profile team   # one command only
ctx-optimize profile                         # list, and whether each one answers
```

`profile login` opens the server's page. Sign in with the team's token, check that the page shows the same six characters as your terminal, press Allow, and this machine has its own sign-in for 90 days. Over ssh, add `--no-browser` and paste the code. In CI, use the token itself: `profile add team URL --token '${env:CTX_TOKEN}'`.

`query`, `card`, `affected` and `change-plan` then go to the server. The commands and answers are the same, below one line that says where the answer came from:

```text
[team: github.com/acme/api (fix-login) @ 1a2b3c4, built 2 h ago]
```

- **It answers for the branch you are on, as last pushed.** A branch nobody asked for yet is added in the background; until it is ready the answer comes from the default branch, and the first line says so.
- **It never sees commits you have not pushed, or uncommitted edits.** Before you edit code, use `--profile local`. The first line says when your checkout is on another commit.
- Just pushed? `ctx-optimize server sync` updates your branch now instead of within 5 minutes.
- The repo is found by its git `origin` address. For another repo: `--path github.com/acme/web`, or `--path web` if only one has that name.
- Server down: an error that names `--profile local`. It never switches by itself.
- `up`, `add` and `sync` always work on your machine.
- Profiles are in `~/ctxoptimize/profiles.yaml`. A repo cannot set one for you.

## Run one

The image is `ghcr.io/muthuishere/ctx-optimize`, for amd64 and arm64. The files below are also attached to each [release](https://github.com/muthuishere/ctx-optimize/releases).

**On one machine.** Take [`compose.yaml`](https://github.com/muthuishere/ctx-optimize/blob/main/deploy/compose.yaml), nothing else:

```text
docker compose up -d
docker compose exec ctx-optimize cat /data/team/server.token   # the read and the admin token
```

Open `http://localhost:4747`, sign in with the admin token, say under Settings which repos may be added (`github.com/YOUR-ORG/*`), and add one. Put your https proxy in front before others use it.

**Anywhere else.** It is one container on port 4747, or `$PORT` if that is set. Give it 4 GB of memory for a repo the size of Kubernetes. It needs one of these:

| Where it keeps things | Set |
|---|---|
| A volume: one server | `CTX_SERVER_DATA=/data/team`, with the volume on `/data` |
| A private bucket (S3, R2, MinIO): any number of servers | `CTX_SERVER_DATA=s3://YOUR-BUCKET/team`, the `AWS_*` variables, `CTX_READ_TOKEN` and `CTX_ADMIN_TOKEN` (16 characters or more) |

For private repos add `CTX_GIT_GITHUB`, a token that can only read them, and choose it under Settings.

- **Kubernetes:** [`kubernetes.yaml`](https://github.com/muthuishere/ctx-optimize/blob/main/deploy/kubernetes.yaml), with a bucket.
- **Kamal:** [`kamal.yml`](https://github.com/muthuishere/ctx-optimize/blob/main/deploy/kamal.yml).
- **AWS (ECS), Railway, Fly and the like:** the image and the variables above. Use a bucket there: the container runs as user 10001, and a volume that belongs to root is refused.
- Rather keep the settings in a file? Put a [`server.yaml`](https://github.com/muthuishere/ctx-optimize/blob/main/deploy/server.yaml) beside the data. What it sets, the page cannot change.

Repos can also be added from the CLI, with an admin sign-in: `ctx-optimize server onboard github.com/acme/api`.

## One copy, many branches

A repo is cloned once and its graph is kept once. Every other branch, and every new version, is only what differs from that. With Kubernetes, its full history and 14 branches, in one container limited to 4 GB:

| | Default branch | One more branch |
|---|---|---|
| Add it | 1.7 min from a clone on the same disk; about 4 min from GitHub | 4 to 5 s for a one-line change, 36 s for one that is 1,500 commits behind |
| In the bucket | 79 MB | 6 to 9 MB; 47 MB for the one far behind |
| On the server's disk | 0.8 GB, and 2.2 GB to sync all of them | 165 to 600 MB while it is being asked |

| Asked by 32 clients non-stop | One branch | Six branches at once |
|---|---|---|
| Different lookups | 1,120 a second, half within 26 ms | 810 a second, half within 32 ms |
| Names that do not exist (8 clients) | 62 a second | 54 a second |

An empty container was ready in 4.3 s. Questions that need the whole graph, such as `query --kind function`, are the weak spot: about 0.5 s for one person on one branch, 2 s across six, and with 16 people asking them at once across six branches most were refused as busy. Ordinary lookups were still answered.

The server keeps up to 50 branches per repo (`branches` in `server.yaml`). It drops one that was deleted or that nobody asked for in two weeks; when all 50 are taken, a new one replaces the one unused longest, if that is two days or more. The whole git history is fetched because `change-plan` names files that change together; `history: off` fetches only the newest commit and gives that up.

## Know this

- It has been tried in containers on one machine, with MinIO as the bucket and in a small Kubernetes cluster. AWS, Railway, Fly and a real Kamal deploy have not been tried. Your network adds its own time to every answer.
- **Everyone who can sign in sees every repo and pushed branch on the server.** Run two servers if that is not right.
- **Two tokens, not accounts.** The read token looks things up and syncs; the admin token also adds and removes repos. A machine's sign-in ends after 90 days, or when an admin changes the read token (readers) or the admin token (everyone); one machine alone cannot be cut off sooner. It is kept in `~/ctxoptimize/.tokens/`, readable only by you.
- **Whoever can read the bucket can read the code; whoever can write to it can change the answers.** Keep it private.
- **Nothing in a repo is run.** Adapters, database sources, remote commands and grammar packs are skipped, `.env` files are deleted from the server's copy, and a repo whose config names a folder outside itself is refused.
- A graph can be too big for the container's memory. Names still work; filters are refused.
- The browser page has lookups, repos and git settings. The graph viewer is only in the [local dashboard](/ctx-optimize/dashboard/).
