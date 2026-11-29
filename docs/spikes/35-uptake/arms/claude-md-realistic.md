# CLAUDE.md

Project conventions for coding agents working in this repository.

## Project overview

- This repository is a Go 1.22 monorepo of small services and libraries.
- Each service lives under cmd/<name> with its packages under internal/.
- Public libraries live under pkg/ and must keep a stable API.
- Docs live in docs/; architecture decisions live in docs/adr/.

## Build and test

- Use go build ./... and go vet ./... before every commit.
- Run go test ./... -count=1; tests must be hermetic (no network, no wall clock).
- Use t.TempDir for files; never write outside it.
- Table-driven tests are preferred; name cases clearly.
- Integration tests are skipped unless the matching env var is set.
- Keep the race detector clean: go test -race ./... on CI.

## Code style

- Follow gofmt and the standard Effective Go naming rules.
- Exported identifiers need doc comments that start with the name.
- Return errors, do not panic; wrap with %w and add context.
- Keep functions short; extract helpers instead of nesting deeply.
- No global mutable state; pass dependencies explicitly.
- Prefer the standard library; add a dependency only with a reason in the PR.
- Use context.Context as the first parameter for anything that blocks.

## Errors and logging

- Sentinel errors are package-level vars named ErrXxx.
- Never log and return the same error.
- Use structured logging with log/slog; no fmt.Println in library code.
- Do not log secrets, tokens or personal data.

## HTTP services

- Handlers are thin: decode, call a service function, encode.
- Use net/http ServeMux patterns; no framework.
- Every handler returns JSON with a stable error shape.
- Timeouts are mandatory on servers and clients.
- Health endpoint is GET /healthz and returns 200 ok.

## Database

- Migrations are forward-only SQL files in db/migrations.
- Never edit a released migration; add a new one.
- Queries live next to the code that uses them and are parameterised.
- Use transactions for multi-statement changes.

## Git and review

- Conventional commit messages (feat, fix, docs, chore, test).
- One logical change per commit; keep diffs reviewable.
- Do not commit generated files, binaries or secrets.
- Rebase on main before opening a pull request.
- Every pull request needs a description and a test plan.

## Agent working rules

- __RULE__
- Touch only what the task needs; do not refactor unrelated code.
- Match the local style of the file you are editing.
- State assumptions when the task is ambiguous.
- Prefer small, verifiable steps and run the checks after each.
- Never add Co-authored-by trailers to commits.
- Do not read or commit .env files or credentials.

## Security

- Validate all external input at the boundary.
- Use crypto/rand for anything secret; never math/rand.
- Pin dependency versions and review upgrades.
- Report suspected vulnerabilities privately, not in public issues.

## Release

- Tags follow semver; releases are cut from main.
- CHANGELOG.md is updated in the same pull request as the change.
- Breaking changes need an ADR and a migration note.

## Observability

- Metrics use the prometheus client with the service name prefix.
- Every request path gets a trace span; propagate context.
- Alerts are defined next to the service in deploy/alerts.

## Docs

- README explains what, why and how to run in under a page.
- Keep examples compiling; use Example tests where possible.
- Update docs in the same change as behaviour.

## Directory map

- cmd/ : service entry points
- internal/ : private packages
- pkg/ : public libraries
- docs/ : documentation and ADRs
- db/ : migrations and queries
- deploy/ : manifests and alerts
- scripts/ : dev scripts, POSIX sh only
- testdata/ : fixtures for tests
- tools/ : build tooling
- examples/ : runnable examples
- api/ : API definitions
- web/ : static assets

## Common commands

- go build ./...
- go vet ./...
- go test ./... -count=1
- go test -race ./...
- gofmt -l .
- go mod tidy

## Testing patterns

- Name tests TestThing_Condition.
- Use testing/quick or fuzzing for parsers.
- Golden files go in testdata and are regenerated with -update.
- Fakes beat mocks; keep them in the same package as the test.
- Parallel tests must not share state.
- Benchmarks live in *_bench_test.go and report allocations.
- Flaky tests are bugs; fix or delete, never retry.
- Check the error text only when it is part of the contract.

## Review checklist

- Does the change have a test that fails without it?
- Are errors wrapped with context?
- Is any new dependency justified?
- Are docs and changelog updated?
- Is the public API change backwards compatible?
- Are timeouts and cancellation handled?
- Is logging free of secrets?
- Is the diff the smallest that does the job?

## Glossary

- ADR: architecture decision record.
- SLO: service level objective.
- RLS: row-level security.
- DTO: data transfer object.
- CI: continuous integration, runs on every push.
- Fixture: seeded test data under testdata.
