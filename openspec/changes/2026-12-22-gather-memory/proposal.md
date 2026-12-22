# Gather memory: parser memory outside the Go heap

Status: approved to start by the owner 2026-12-22. Decision and measurements:
`docs/adr/2026-12-22-guest-memory-outside-go-heap.md`.

## Requirements

- `add` peak RSS: at most 600 MB on go-gin, ts-hono and Newtonsoft; at most 3 GB on kubernetes.
- Cold CPU time no more than 5% worse, wall no more than 10% worse.
- The store is byte-identical to the previous build (timestamped files aside).

## Changes

- `internal/extract/code/linmem_unix.go`: mmap-backed wazero `MemoryAllocator`, heap fallback.
- `internal/extract/code/linmem_other.go`: other platforms keep wazero's default.
- `workerbudget.go`: process-wide pool capped at 10.

## Out of scope

Query-time memory, Windows allocator, wasm rebuild.
