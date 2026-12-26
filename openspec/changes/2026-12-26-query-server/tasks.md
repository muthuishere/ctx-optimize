# Tasks

Each step ships alone behind `task ci`. Nothing is published without the owner.

## 1. Pull and push fix
- [x] `remote pull` and the pull inside `up` build the index of every store in the tree
- [x] Sample push scripts and recipes leave `graph/index/` out
- [x] Correct the 0.25.0 changelog line
- [x] Test: a pulled multi-module tree answers from the index

## 2. Secret references
- [x] `internal/secretref`: `env`, `file`, `sec`; one interface; strict errors
- [x] Tests: unknown source, empty, plain value, value never in an error

## 3. Profiles, client side
- [x] `profiles.yaml` with `profiles` and `profile_for`; repo identity from the git `origin` address
- [x] `profile add|use|remove` and the list; `--profile`; `CTX_OPTIMIZE_PROFILE`
- [x] The four lookup verbs through one interface, local or HTTP

## 4. Server lookups
- [x] `server.yaml`, tokens, `/healthz`, `/v1/lookup`, limits, cache
- [x] Test: same output as local for every verb, one-store and multi-module, many at once under `-race`
- [x] Browser sign-in; only listed arguments accepted from a client
- [x] CLI size and start time before and after

## 5. Repos on the server
- [x] A sync builds in a new folder and switches checkout, graph and commit together; test with changing commits and no cache
- [x] Storage behind one interface: a folder, or a bucket (`s3://`); packs, `repos.json` by conditional write; check for conditional writes at start
- [x] Test against a real S3-compatible server: empty container, two containers racing, broken upload, bucket down
- [x] The old dashboard is not loaded on a team server
- [x] A one-file sync on Kubernetes stays incremental; skip when the commit is unchanged
- [x] Onboard, sync, remove, the timer, the queue; CLI and dashboard
- [x] Plugin interface with git as the first; Settings page with form, test and locked values; `plugins.yaml`
- [x] Test: the page cannot widen `server.yaml`, take a value, or name another secret
- [x] Hostile-repo test: adapters, declared sources, `.env`, grammar files, remote commands, hooks, submodules, symlinks out of the clone, odd names
- [x] Audit lines

## 6. Running it
- [x] Dockerfile, `compose.yaml`, `kubernetes.yaml`; each started for real
- [x] Capacity: memory and disk per repo, answers per second with one and two containers, a burst of names that do not exist in 4 GB
- [ ] Median `card` over a real network

## 7. Everyone, every branch (second round)
- [x] `profile login` in the browser and by pasted code; tokens signed, not stored on the server
- [x] Sync for everyone signed in; a branch is added when asked for, with limits; dropped when deleted or unused
- [x] Full pack plus deltas; hard links on disk; one clone per repo
- [x] Test: each branch answers like its own clean checkout; no answer from the wrong branch under load
- [x] Missing names without the whole graph
- [x] Start from `CTX_SERVER_DATA` alone; `PORT`; compose, Kubernetes and Kamal files on the public image
- [x] Release job for the image (runs for the first time with the owner's tag)
- [x] Second security review: findings fixed

## 8. Docs
- [x] Skill: a real-host run (`e2e/profile/run.sh`)
- [x] CLI page, a server page, compare page wording, CLAUDE.md layout and the "network only when asked" line
