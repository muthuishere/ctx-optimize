# ADR 2026-12-26: ctx-optimize server and profiles 

- **Status:** accepted by the owner, 2026-12-26 ("make sense … create a adr and start working on spec"). One binary, not two.
- **Issue:** #56
- **Spec and tasks:** `openspec/changes/2026-12-26-query-server/`
- **Owner's direction (2026-12-26):** the CLI has profiles: `local`, always the default, and any number of remotes. A remote is nothing but a ctx-optimize server, `ctx-optimize serve` running somewhere with a `server.yaml`, where people onboard repos, sync them and look things up. Cached, for everyone; slower than local is fine. The skill stays the way in. Docker compose and Kubernetes files ship with it.
- **Changes:** ADR 24 (`2026-08-16-never-mcp-local-is-the-path`) said "no server". Local stays the default and there is still no MCP; a server becomes an option.

## What it is

Profiles, like `kubectl` contexts. The default is always `local`; there is no setting that changes that. A remote is chosen on purpose, for a repo or for one command.

    ctx-optimize profile add remote   https://ctx.example.com   --token '${env:CTX_TOKEN}'
    ctx-optimize profile add remote-2 https://ctx2.example.com  --token '${sec:CTX2_TOKEN}'
    ctx-optimize profile use remote            # this repo asks remote from now on
    ctx-optimize profile use local             # back to the default
    ctx-optimize profile                       # list, which one this repo uses, whether each one answers
    ctx-optimize query "..." --profile remote-2  # one command only

With a remote profile, `query`, `card`, `affected` and `change-plan` go to that server. Same commands, same skill, and the same answer below one line that says where it came from.

The commands write your own config; you can also edit it by hand:

```yaml
# ~/ctxoptimize/profiles.yaml
profiles:
  remote:
    url: https://ctx.example.com
    token: ${env:CTX_TOKEN}
    timeout: 3s
  remote-2:
    url: https://ctx2.example.com
    token: ${sec:CTX2_TOKEN}
profile_for:              # written by `profile use`
  github.com/acme/api: remote
```

Its own file, not `config.yaml`: that one is read strictly, so older versions and the companion program would refuse it and `model` would stop working.

`local` is built in and cannot be redefined. Secrets are written as `${where:NAME}`, the same in `profiles.yaml`, `server.yaml` and `plugins.yaml`:

- `${env:NAME}`: the environment variable, else `~/.config/ctx-optimize/.env`, as model keys work today. A repo's own `.env` is not read.
- `${sec:NAME}`: the `sec` vault. The program starts itself once more through `sec run NAME -- ...`, so the value exists only inside that one process and never on screen or in a file. It works in every shell and every agent with nothing exported. Measured with a throwaway vault: `sec` takes about 5 ms and starting the command again brings it to about 50 ms; exit codes and stop signals pass through. `sec` holds back the last 270 or so bytes of output until more arrives, so a server started this way logs its last line late.
- `${file:PATH}`: the contents of a file, for Docker and Kubernetes secret files.
- **More later:** each source is one small function behind one interface (`vault`, `op`, ...). Adding one changes no setting and no existing file.

Rules: an unknown source, a missing name or an empty value is a clear error that shows the reference, never the value. A plain value where a reference belongs is refused. References are read only in your own config and in `server.yaml`, never in a repo's config, so a cloned repo cannot ask for your secrets. The model keys (`api_key_env`, `api_key_exec`) keep working as they are.

The commands change only their own lines and keep your comments.

Which profile is used, first match wins: `--profile`, then `CTX_OPTIMIZE_PROFILE`, then what `profile use` set for this repo (kept in your own config, not in the repo), then `local`.

Every profile answers the same questions in the same way: the CLI talks to a local store or to a server through one interface, so a new kind of profile later needs no new commands.

## The server

The same `ctx-optimize serve` we have. It already has the dashboard, lookups, onboarding, re-sync and remove, for one person on one machine. It becomes a team server when `~/ctxoptimize/server.yaml` exists:

    ctx-optimize serve        # no server.yaml: as today, your own dashboard, this machine only
    ctx-optimize serve        # with server.yaml: a server for the team; the first line it prints says so

The file sits beside `profiles.yaml` in the store root, so `CTX_OPTIMIZE_STORE` moves both.

What is new: `/v1/` for the CLI, onboarding by repo address instead of a folder, tokens, the timer and the cache. No second program.

```yaml
# ~/ctxoptimize/server.yaml: how the server runs. Written by you; the server never changes it.
listen: 0.0.0.0:4747
tokens:
  read: ${env:CTX_READ_TOKEN}        # a reference, never the value
  admin: ${env:CTX_ADMIN_TOKEN}
repos:
  allow: [github.com/acme/*, git.acme.com/platform/*]   # what may be onboarded
sync_every: 5m
cache_mb: 256
```

In a container use `${env:...}`: compose and Kubernetes set those. On a plain machine with sec, use `${sec:...}`. `sec gen` makes the tokens and `sec sync` moves them to the server machine.

**Access to repos is the machine's own git.** The server runs the `git` that is installed, with the login that machine already has in its global git config: a credential helper, an SSH key, or `gh auth setup-git`. Any host works, and ctx-optimize handles no git keys. If `git ls-remote` works there, onboarding works. In a container, name a token per host in `server.yaml` (`git.hosts`, for example `github.com: {login: "${env:CTX_GIT_GITHUB}"}`, or `ssh`); use one that can only read the repos you need. Git never prompts; a failed login is shown on the repo's row.

`repos.allow` matters because that login can usually see more than the team should. Without it, anyone with the admin token could onboard any private repo it can read and show it to everyone. Set it in `server.yaml` or on the Settings page.

**Settings page.** An admin can also set this up in the browser: Settings has a form and a Test button per plugin; a repo's last error is on its row. Git is the first one, with the hosts, which login to use and which repos are allowed. A plugin is one Go interface built into ctx-optimize (its settings, test, list repos, fetch), so another source later adds one form and one implementation, and the rest stays the same.

- What the page saves goes to `~/ctxoptimize/plugins.yaml`; `server.yaml` stays yours and may be read only. What `server.yaml` sets wins and is shown as locked, so `repos.allow` there is a limit the page cannot widen. If neither file allows a repo, nothing can be onboarded.
- The login is the machine's own git, or a reference such as `${env:CTX_GIT_ACME}`. The page never takes a secret value. It accepts only `env` and `sec` names that start with `CTX_GIT_`; otherwise an admin could send any secret on the machine to a host they choose.
- Plugins cannot be uploaded or installed from the page: that would let the admin token run code on the server.
- Admin token only, and every change goes in the audit log.

**No tokens set up?** If `server.yaml` has no `tokens`, the first start makes a read token and an admin token and puts them in `~/ctxoptimize/server.token`, readable by that user only. It prints where the file is, not what is in it, because server output ends up in logs and in agents. Later starts reuse the file. Delete it and restart to get new ones.

    team server on 0.0.0.0:4747
    no tokens in server.yaml, made new ones: ~/ctxoptimize/server.token

A reference that is written but empty (`${env:CTX_READ_TOKEN}` with nothing set) is still an error: a typing mistake must not quietly replace the team's token. This file and the sign-ins of `profile login` (see the second round) are the only credentials ctx-optimize keeps on disk, an exception to our rule that it stores none; it is never pushed, never listed, and left out of backups.

Graphs, clones and the list of repos (`repos.json`) live in the same store root. Every line has a default; nothing can be onboarded until some repos are allowed. An unknown key or a token value written in the file stops the server with a clear message.

People use it in the browser (a small page of its own) or from the CLI:

    ctx-optimize server repos                              # list: commit, age, last sync, last error
    ctx-optimize server onboard github.com/acme/api [--branch main]
    ctx-optimize server sync api                           # now, instead of at the next timer
    ctx-optimize server remove api

These need a remote profile, from `--profile` or `profile use`. `up`, `add` and `sync` keep meaning this machine, whatever the profile, so nobody changes the shared graph by accident.

Onboarding clones the repo, finds its modules and builds the graph; sync pulls and updates only what changed. Both run in a queue, one build at a time, and the page shows progress. Every repo is also synced on a timer (5 minutes by default).

```yaml
# compose.yaml (sketch)
services:
  ctx:
    image: ghcr.io/muthuishere/ctx-optimize:0.26
    command: serve
    environment:                                     # names only; values come from your shell or secret store
      - CTX_SERVER_DATA                              # s3://bucket/folder; server.yaml is in there
      - AWS_ACCESS_KEY_ID
      - AWS_SECRET_ACCESS_KEY
      - AWS_REGION
      - AWS_ENDPOINT_URL                             # only for R2, MinIO and the like
      - CTX_READ_TOKEN
      - CTX_ADMIN_TOKEN
      - CTX_GIT_GITHUB                               # only for private repos; no volume
    ports: ["127.0.0.1:4747:4747"]                   # put your TLS proxy in front
    mem_limit: 4g
    restart: unless-stopped
```

The Kubernetes file is the same thing: one Deployment, one Service, the tokens, bucket keys and git login from a Secret, and health checks on `/healthz`. No volume claim. One replica is enough for a team at the speed measured below; raise the number when it is not.

## Everything in one bucket (owner, 26 Dec 2026)

"it should be served from a container itself with data repo and all put in some s3 including a config file and all so a container can serve for all guys."

The container keeps nothing of its own. One address and the bucket's keys are all it needs:

    CTX_SERVER_DATA=s3://acme-ctx/team  ctx-optimize serve

```text
s3://acme-ctx/team/
  server.yaml                                    written by you; the server only reads it
  plugins.yaml                                   what the Settings page saved
  repos.json                                     each repo: commit, build time, which pack is live
  packs/github.com/acme/api/<commit>-<id>.tar.gz  the code and its graph, together, never changed once written
  audit/<day>/<container>-<n>.ndjson
```

- **Start:** read `server.yaml` and `repos.json`, fetch the packs, build the lookup index on the local disk, answer. The disk is only a cache; lose the container and nothing is lost.
- **Sync:** build in a new folder, upload the pack, then replace `repos.json` only if nobody else changed it meanwhile (a conditional write). Code, graph and commit switch together, which is also the fix for the problem the spike found. A half-finished upload is never live.
- **More people:** start more containers on the same bucket. Each checks `repos.json` every few seconds, fetches a new pack and switches. If two build the same repo, one wins and the other's work is thrown away: wasted time, never a wrong answer. `sync: off` makes a container answer only.
- **Old packs** are deleted once they are an hour old and no longer live, so a container still fetching one is not cut off.
- **Any S3-compatible store** (AWS, R2, MinIO) that supports conditional writes; the server checks this at start and says so if not. Keys come from the usual `AWS_*` variables or the container's own role, never from `server.yaml`.
- **Tokens must be configured** when a bucket is used. Making them on first start would give each container its own, or put a credential in the bucket.
- **The bucket is trusted.** Whoever can write to it can change `server.yaml` and the answers; whoever can read it can read the code. It must be private.
- Without `CTX_SERVER_DATA` the same layout lives in the store root on a disk, as described above.

This puts an S3 client in the main program, for the server only. ADR 2026-07-16 took transports out of `remote push|pull`, and that stays: those still run your own script. The client is the standard library, like the S3 source connector, with no SDK.

## The old dashboard on a team server

Today "the request comes from this machine" means "it is the owner". Behind a proxy in the same pod every request comes from this machine, so on a team server that rule is gone:

- **The old dashboard is not loaded at all.** A team server has a small page of its own: sign in, look up, repos, git settings. The empty page and its style need no token; everything it shows does. The graph viewer stays local in this version.
- The gather on the server also skips a repo's own grammar files (they are code), its declared sources and its `.env`, besides adapters and remote commands.

## Second round (owner, 26 Dec 2026)

"remote available for everyone with a simple token or login like … profile login browser from that serve so you will get a token and also sync and whatever update the branch"; "container images public should be part of release so people can host just like that"; "worktree size is used better from only one just some incremental for every branch that way you can answer all."

**Sign in from the browser.** `profile login NAME URL` opens the server's page. The person signs in with a team token, sees which machine asks, and presses Allow. The CLI gets a token of its own for 90 days.

- The server stores nothing: a sign-in is a signed value, so every container accepts it. The key is the admin token, plus the read token for readers, so someone with only the read token cannot sign for themselves; changing the admin token ends all sign-ins, changing the read token the readers'. A CLI token cannot open a browser session, so it cannot renew itself. One machine cannot be cut off alone; that would need a list on the server.
- The code goes only to `127.0.0.1` on the CLI's machine, lasts 2 minutes and is useless without the secret the CLI kept. Over ssh the person pastes it. The terminal and the page show the same six characters, so a link sent by someone else is noticed.
- It is kept in `<store root>/.tokens/NAME` (0600). A lookup never opens a browser; it says a person has to run `profile login`.
- The audit log names the machine.

**Everyone may sync, every branch is answered.** The CLI sends its branch. One the server does not have is added in the background, and until then the answer comes from the default branch and says so. Limits: 50 branches a repo, 32 waiting (the timer is not held back by them); a branch goes when it is deleted or unasked for 14 days, or, when all places are taken, for 2 days. An advisor preferred that a lookup never starts a build; we kept it, capped, because the owner wants every branch answered.

**One copy, small additions.** One clone and one build folder per repo. The first pack is full; a branch or a new version is a pack of changed files plus a list of removed ones. When half has changed, the default branch gets a new full pack. On disk a version is a folder of hard links to the shared copy.

**Names that do not exist** need only the symbol names, not the whole graph. The names are kept per file content, so branches share them: six branches went from 3 to 54 a second.

**Hosting.** `CTX_SERVER_DATA` alone starts it (a folder makes its own tokens; a bucket needs them set), `PORT` is honoured, and `server.yaml` is optional. The tag builds and pushes the image for amd64 and arm64 and attaches the deploy files.

Measured: Kubernetes, full history (cloned from the same disk), 14 branches, one container of 4 GB on a Mac in use (load 8 to 24).

| | |
|---|---|
| Add the repo | 101 s: 72 s git, 25 s build; 79 MB in storage |
| Add a branch: one line / 60 commits / 1,500 commits apart | 4 to 5 s, 6 to 9 MB / 8 s, 21 MB / 36 s, 47 MB |
| Disk per branch | 165 / 445 / 600 MB, beside 836 MB for the shared copy |
| Empty container ready; first answer on a branch | 4.3 s; 0.6 to 1.9 s |
| 32 clients, different lookups | 1 branch 1,123 a second (p95 54 ms); 6 branches 809 (p95 72 ms) |
| Names that do not exist, 8 clients | 1 branch 62 a second; 6 branches 54 (before: 43 and 3) |
| Filtered `query`, one person | 0.5 s on one branch, about 1.8 s across six |
| Filtered `query`, 16 clients on 6 branches | nearly all refused as busy: the weak spot, stated in the docs |

**Security review by a second agent, one serious hole found and closed.** All branches are built in one folder. A branch whose config called its own folder `services/api` left its code in that module's graph, and main then skipped the module as unchanged and served that code as its own. Closed twice: a store remembers only the tree it was last gathered from (this also corrects the local CLI when a config points a module at another folder and then back), and the build folder is emptied when the repo's configs differ from the last build. Also fixed: a CLI token could renew itself; readers could hold back the timer; each lookup on a branch still loading started its own download; code in folders called `graph/index` was left out; a branch in use could be dropped by a server with an old list. Each has a test, and the tests for the hole, the token, the downloads, the folders and the full list were seen to fail without the fix. The timer and old-list fixes have no test of their own.

1,120 answers across 7 branches equal those of a clean checkout of each. Tried for real: the CLI and page in a browser, `compose.yaml` alone in an empty folder with a restart, two servers on one MinIO bucket with `PORT` set, the image built for both processors and run on arm64. Not tried: AWS, Railway, a real Kamal deploy, a real network.

## Measured on the real thing, first round (26 Dec 2026)

One container limited to 4 GB, data in MinIO, client on the same Mac (so no network time), Kubernetes with its full history (40 modules). The Mac was in use.

| | |
|---|---|
| Onboard Kubernetes | 3 min 35 s git, 19 s build; gin 11 s and 0.4 s |
| Sync one changed file | 7 to 8 s: git 0.2 to 0.9 s, build 3.1 to 3.6 s, the rest is storing and switching; a second container has it 2.1 s later (its disk peak 1.7 GB) |
| First sync on a new container | the whole clone again; the old answers go on meanwhile |
| Lookups during a sync | 139 uncached, median 21 ms, slowest 248 ms, every one named the commit it came from |
| Pack / live copy / build copy | 78 MB / 0.9 GB / 2.2 GB |
| Empty container to ready, 3 repos | 4 to 5 s |
| One lookup, uncached | `query` 15 ms, filtered `query` 227 ms, a name that does not exist 67 ms (median of 16 names) |
| 32 clients, different lookups by index | 416 to 434 a second, half under 44 ms, 95% under 251 ms; 100 clients on two containers 484 to 620 (same Mac, so this says little about a second machine) |
| 32 clients asking for names that do not exist | 48 a second, 2.8 GB; before graphs were shared 15 a second, 3.1 GB, and most were refused as busy |
| Filtered `query` (needs the whole graph) | 7 a second for 8 clients (half under 1.2 s); 32 clients: about 9 answered a second and a third refused as busy after 2.5 s. This is the first thing to run out |
| Two repos of this size, 32 clients | 12 missing names a second, 3.2 GB, not killed (measured before the wait was shortened) |
| 32 clients, cached | 25,000 a second |
| CLI | +0.5 MB (48.9 to 49.4), start and lookups unchanged |

- **Shared graphs.** Most lookups read the index. A missing name, an ambiguous one and a filter need the whole graph, and loading Kubernetes for each request took all of the server's time. Requests now share one loaded copy, forgotten after 2 minutes. No lookup may change it: `TestLookupsDoNotChangeTheGraph`.
- **A client waits 3 s, so the server gives up after 2.5** and says it is busy. A graph too big for the memory is refused with that reason; exact names still work.
- **Security review, two holes found and closed.** A repo's own config could name a module outside the repo (`../../..`), and the server would have gathered and served its own files; the build now refuses. A git host that redirects elsewhere would have received the login token; the token now goes to its own host only. Both have a test that fails without the fix. (2027-01-02: running that test on Linux showed that git before 2.50, which the image has, still passed the token on. With a token git now follows no redirect itself: one on the same host, as GitLab does for `x` to `x.git`, is looked up and used; one to another host is an error that names it.)
- **History.** The full git history is fetched because `change-plan` names files that change together. The spike used shallow copies on both sides, so its "0 different" could not show this. `history: off` fetches only the newest commit.
- **Tried for real:** the image, compose, and the Kubernetes file in a throwaway cluster with two replicas and a rolling restart (36,481 lookups, 0 failed, once `preStop` was added; 174 failed without it), a private repo behind a login, and the page in a browser.
- **Not tried:** a real network, a real S3 or R2 account, ssh logins.

## Measured (throwaway prototype, 26 Dec 2026, Kubernetes, 334k nodes, client and server on one Mac)

| | CLI, local graph | server | server, cached |
|---|---|---|---|
| `query` (3 questions) | 13 to 18 ms | 6 to 10 ms | 0.2 ms |
| `card`, `affected`, `change-plan` | 7 to 8 ms | 0.5 to 1.1 ms | 0.2 ms |
| a name that does not exist | 318 ms | 269 ms | 0.2 ms |

Answers were identical for all 8. Uncached, 32 clients at once: about 1,470 answers a second, 95% under 52 ms.
The server times leave out the network and the start of the client command, which a real user pays on top. So a remote answer will usually be slower than local, by about one network round trip. That still has to be measured over a real network.

What it buys: no build and no 424 MB store on each machine, and questions about repos you have not checked out.

## Spike result, 26 Dec 2026 (branch `spike/team-server`, never merged)

Server in a Linux container (4 GB), client on the Mac, same commits on both sides. Repos: gin, ctx-optimize, Kubernetes (40 modules).

- **Same answers:** 268 questions asked both ways, 0 different (`query`, `card`, `affected`, `change-plan`, text and JSON, whole repo and one module folder).
- **Time for a whole command:** 45 to 60 ms either way for lookups on Kubernetes (median; `query` 81 local, 85 remote, 54 cached). Server and client were on one Mac, so a real network adds its round trip. `${sec:...}` adds about 50 ms, because the command starts twice (the 5 ms above was `sec` alone).
- **Onboarding Kubernetes:** 7 s git, 11 s graph.
- **At once:** 960 lookups from 33 clients during syncs, 0 different, no data race reported.
- **Refused as it should be:** wrong token, read token onboarding, a repo not allowed, odd addresses, `--store` from a client. Server down: an error, not an empty answer. A hostile repo ran nothing (adapters, remote commands) and its links out of the clone were not read.
- **Size and start:** +0.07 MB, no slower.

**Found, must be fixed in the real build:** while a sync finishes, 337 of 14,198 uncached answers had the new code but named the old commit. So a sync builds in a new folder and switches checkout, graph and commit together; a lookup keeps the folder it started with.

Not covered: a real network, a private repo login, the dashboard, a big repo syncing under load.

## Decisions proposed

1. **The profile decides, nothing switches by itself.** The server knows `main`, not your branch or your uncommitted edits. With a remote profile the answer still comes from the server, and the first line warns when your checkout is on another commit and names `--profile local`. The skill tells the agent to use `--profile local` before it edits code. No silent fallback from one profile to another.
2. **Every server answer says what it is.** First line (with `--json` on stderr, so the JSON stays valid; the age is worked out per answer, never cached): `[server: main @ 1a2b3c4, built 2 h ago]`. If your checkout is on another commit it adds `your checkout differs, use --profile local`. This compares commits only; uncommitted edits are not checked, to keep it fast. An agent must not edit from a stale line number without knowing.
3. **The server builds from git.** People onboard and sync; nobody uploads a graph from their machine. Every pushed branch, see the second round. A sync builds in a new folder and switches at once, so an answer always matches the commit it names (see the spike).
4. **Which repo:** `host/owner/repo`, everywhere: onboarding, `profile_for`, `repos.allow`, the CLI. A checkout is matched by its git `origin` address (https and ssh forms are the same repo), and the folder inside it picks the module. The short name (`api`) works while only one repo has it; otherwise the error lists the choices. `--path <name>` asks about another repo. No `origin`: a remote profile says so.
5. **Server down:** say so, name `--profile local`, exit with an error. Never an empty answer that looks like "no callers". Time limit 3 s.

## Good practice it must follow

- **Cache:** key = verb, arguments, scope, graph identity and binary version, so a new graph or a new binary never serves an old answer. Bounded by size, oldest out first. No expiry time needed.
- **Nothing from an onboarded repo is ever run.** Today `add` runs the repo's adapter scripts through a shell, and `remote push|pull` run commands from its config. On a shared server that would let anyone who can onboard a repo run code on it. The server skips adapters, live database sources and remote commands, and says so on the repo's page. Tested with a hostile repo.
- **Repo names are checked.** Only `host/owner/repo` that matches `repos.allow`, over `https` or `ssh`; no local paths, no login inside an address, no submodules, no git hooks, and a size and time limit on the clone.
- **Sign-in:** two tokens. The read token can look things up and sync. The admin token can also onboard, remove and change settings. Configured ones are `${where:NAME}` references, never stored or printed. There is always a token: configured, or made on the first start. In the browser: a sign-in page takes the token once and sets a session cookie (HttpOnly, SameSite=Strict); the CLI sends it as a header, never in an address. TLS comes from the reverse proxy in front.
- **Every onboard, sync and remove is written to the audit log,** which exists already.
- **A repo cannot choose the server.** Profiles live in the person's own config. A cloned repo may suggest one in its config, and we only print the suggestion. Otherwise any repo could send your questions, and your token, to a stranger and feed your agent false answers.
- **Everyone with the token sees every repo on the server.** Teams that need separation run two servers. Per-repo access is not in the first version.
- **Clients send a fixed set of arguments.** The server refuses anything else, `--path` and `--store` above all. The lookup code was written for one command per process, so the same-output test also runs many requests at once under the race detector.
- **Limits:** request size, answer size, time per request, and how many whole-graph loads run at once. The prototype reached 1.8 GB of memory on Kubernetes because missing names load the whole graph.
- **Version:** the path starts with `/v1/`. A server older than the client says so.
- **Backup:** the graphs can always be rebuilt from git, so only the list of repos matters. It is one small file, `repos.json`; with a bucket it is already there. A new server given that file rebuilds the rest (about 5 s for Kubernetes, 51 s for the Linux kernel, plus the clones).

## Fix first, useful without a server

A graph that arrives without a usable index answers a lookup in 200 to 520 ms instead of 7 to 18 ms. That is what `remote pull` gives today: the index is tied to the graph file's time on the machine that wrote it.

- `remote pull` builds the index when it finishes.
- The sample push scripts leave `graph/index/` out. They copy it now, although the 0.25.0 changelog says it is never pushed; correct that line. Kubernetes without it packs to 12 MB instead of 424 MB on disk.

## Steps

1. The pull and push fix.
2. Profiles in the CLI, and `serve` with a `server.yaml` answering lookups with the cache and limits. Test: every verb prints the same through the server as locally, in one-store and multi-module repos.
3. Onboard, sync and remove, in the CLI and the dashboard, with the hostile-repo test.
4. The image, `compose.yaml` and `kubernetes.yaml`, each started once for real before release.
5. Measure over a real network, then the docs. Compare page wording: "Your graph follows your branch. A shared server is there for repos you have not checked out."

## Not in this version

MCP, uploading a graph, accounts per person, cutting off one machine, per-repo permissions, questions across all repos at once, webhooks.
MCP stays possible later: it would be a thin layer over the same `/v1/`.

## Kill it if

- A server answer over a normal office or VPN link takes more than 150 ms at the median for a `card`.
- Any verb prints something different through the server than locally for the same graph.
- Anything in an onboarded repo can run code on the server.
- The CLI gets noticeably bigger or slower to start: then the server becomes its own binary, as the adapters are.

## Still the owner's call

The release. The image is published by the release tag; the first time, the owner makes the package public once.
