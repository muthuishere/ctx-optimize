# Spike: littlemodel

Experiment branch, never merged. The library is in `littlemodel/` (its own
module, liftable with `git subtree split --prefix=littlemodel`).

- The three ctx-optimize models (`internal/storecap`, `internal/teamserver`,
  `internal/flowmodel`) now use it through the root `go.work`. The product
  `go.mod` is unchanged, so with `GOWORK=off` those three test packages do not
  compile, and `go mod tidy` would complain. `internal/modelcheck` is gone.
- `clicodemode/` is a model of the compiled-plan cache of the public
  `github.com/muthuishere/clicodemode`. Run it with `GOWORK=off go test`.
  Finding: a program that imports a registered module is never served from the
  cache (`cachedPlan` in `codemode/cache.go` reads every import as a file). No
  wrong answer, only repeated work.
