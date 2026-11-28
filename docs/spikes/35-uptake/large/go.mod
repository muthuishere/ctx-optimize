// Fence: keeps the task fixtures below out of the ctx-optimize module, so
// go vet / go test ./... at the repo root never compile them. Each fixture is
// copied to a temp dir by run.mjs before it is used.
module spike35.fixtures

go 1.22
