# ADR 54 (DRAFT): compress every big tool result, on every tool except ctx-optimize

Status: ACCEPTED 2026-11-27 (owner: "yes please work on it"; the open questions take the proposed defaults: 1 GB cap, JSON depth 3 / first 3 items). Owner direction 2026-11-27: "all tools except ctx-optimize", "whatever is big", "let it be delayed but we need to lower context and cost", "make sure it's very fast". Evidence: spike.md in this folder (Claude Code and Devin 3000.15.14, every row VERIFIED). Builds on ADR 39, 49, 50 S1, 51, 53.

## Decision (proposed)
1. **One catch-all hook per host.**
   - PostToolUse with matcher `*` on Claude Code and Devin (verified on both). It replaces today's Bash/exec-only entries.
   - Install, uninstall and status handle the new entry, and the old entry is migrated.
2. **The trigger is size, not the tool.**
   - The same thresholds apply (`compress.lines` 25, `compress.bytes` 8 KB) and the same 100-line budget (ADR 53).
   - Size is measured on the FULL result: the host's saved file when there is one (Claude `persistedOutputPath`; Devin `overflow_path`), otherwise the payload.
   - A Claude MCP result over about 25k tokens arrives as a 1.6 KB pointer string, so it must be sized from its saved file.
3. **Skipped:**
   - ctx-optimize's own commands (BypassCommand, as today)
   - reads of our own artifacts
   - output that is already compressed
   - binary output
4. **Replacement shape per host and tool:**
   - Claude built-ins (Bash, Read, Grep, Glob, WebFetch): `updatedToolOutput` in the tool's OWN object shape. A plain string is ignored for Grep (verified).
   - Claude MCP: `updatedMCPToolOutput`.
   - Devin, every tool: `updatedToolOutput {success, output, error}`.
   - A tool whose shape we don't know passes through unchanged and is logged as `unknown-shape`. It never breaks a result.
5. **JSON-aware preview.** When a result is a single line, or mostly JSON, the preview shows:
   - the key outline to depth 3, with types
   - array lengths
   - the first 3 items of each top-level array
   - the read-lines hint

   It is deterministic and uses the stdlib only. The artifact keeps the original bytes and adds a pretty-printed sidecar (`<sha>.pretty.json`, 2-space indent, keys in original order), so read-lines can reach the middle of a 10 MB one-line JSON. The spike showed that neither host can read one today.
6. **Devin's overflow file can be partial** (spike: 8.36 of 10.0 MB, cause unknown).
   - The preview says "saved by Devin, may be partial". We can't detect it.
   - It is filed as a Devin bug report.
7. **Saved files** (owner, 2026-11-27):
   - They live in `<store-root>/artifacts/` (default `~/ctxoptimize/artifacts`), never in a repo, content-addressed and written once.
   - They are kept for `compress.keep_days` (7), pruned on write.
   - New: a total size cap, `compress.max_store_mb` (default 1024), with the oldest removed first.
   - `ctxo status` shows the count, the bytes and the folder.
   - `uninstall --purge` (draft ADR 52) deletes them.
   - Artifacts stay readable only through read-lines, which refuses paths outside the folder.
8. **Speed.**
   - A small result must pass through with about 10 ms of hook work. Measured today: 67 ms wall, of which 57 ms is process start on this machine.
   - Pinned by a perf test using CPU time, not wall time.
   - Big results are allowed to take longer: a 12.7 MB log takes about 250 ms today.

## Not covered (verified limits)
- Claude Read over about 25k tokens fails before the hook runs. Nothing to compress.
- WebFetch already returns a small summary.
- WebSearch, Task and Devin edit/write were not tested. They pass through until tested.
- Devin's re-send on resume or compaction was not verified. Claude stores the replaced text, so resume and compaction keep the saving (verified).

## Tests
- A hook test per host and tool, using the spike's payload samples.
- `*` install, uninstall and migration.
- A 10 MB log and a 10 MB one-line JSON, from start to read-lines in the middle.
- An unknown tool passes through.
- The artifact cap and prune.
- The perf pin.
- An e2e scenario in ctx-optimize0test for MCP and Grep on both hosts.

## Open questions for the owner
1. Is a 1 GB default cap on saved files right?
2. JSON preview depth 3 and first 3 items: good defaults?
