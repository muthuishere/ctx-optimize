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
- [ ] `profiles.yaml` with `profiles` and `profile_for`; repo identity from the git `origin` address
- [ ] `profile add|use|remove` and the list; `--profile`; `CTX_OPTIMIZE_PROFILE`
- [ ] The four lookup verbs through one interface, local or HTTP

## 4. Server lookups
- [ ] `server.yaml`, tokens, `/healthz`, `/v1/lookup`, limits, cache
- [ ] Test: same output as local for every verb, one-store and multi-module, many at once under `-race`
- [ ] Browser sign-in; only listed arguments accepted from a client
- [ ] CLI size and start time before and after

## 5. Repos on the server
- [ ] A sync builds in a new folder and switches checkout, graph and commit together; test with changing commits and no cache
- [ ] Onboard, sync, remove, the timer, the queue; CLI and dashboard
- [ ] Plugin interface with git as the first; Settings page with form, test and locked values; `plugins.yaml`
- [ ] Test: the page cannot widen `server.yaml`, take a value, or name another secret
- [ ] Hostile-repo test: adapters, remote commands, hooks, submodules, symlinks out of the clone, odd names
- [ ] Audit lines

## 6. Running it
- [ ] Dockerfile, `compose.yaml`, `kubernetes.yaml`; each started for real
- [ ] Median `card` over a real network

## 7. Docs
- [ ] Skill: use `--profile local` before editing code
- [ ] CLI page, a server page, compare page wording, CLAUDE.md layout and the "network only when asked" line
