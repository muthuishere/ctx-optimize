// Package e2e is a reusable cross-agent end-to-end engine: it runs a REAL coding-agent
// binary (Claude Code, Codex, Copilot CLI, OpenCode, ...) against a local, deterministic fake
// model reached through an explicit base-URL reverse proxy, and asserts on what the host did
// and on exactly what it sent back to the model.
//
// The engine is stdlib-only and knows nothing about ctx-optimize (a test enforces that no file
// under internal/e2e imports this module). Project-specific scenarios and setup hooks live
// outside it (internal/ctxe2e) and plug in through run.Registry. See
// openspec/changes/2026-12-06-e2e-adapter/proposal.md for the design and the extraction plan.
//
// Layout: tape (cassette schema), wire (protocol knowledge), sim (scripted model), proxy
// (record/replay/fault reverse proxy + deny-all CONNECT), host (adapters, isolation, process
// runner), run (scenario schema and orchestrator), cli (generic verbs).
package e2e

// DummyKey is the ONLY credential value the engine ever puts in a child process. The proxy
// treats any other credential in a request as a failure and never prints it.
const DummyKey = "fake-key-not-real"
