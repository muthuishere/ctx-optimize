# ADR 45 — delegate report through compression (#24 follow-up)

Status: owner-directed via CEO 2026-11-26 (overnight $0 queue, item 1).

## Decision
`delegate run` (main binary) buffers the companion's one-line JSON status and, if `text` is large enough to be eligible under the existing `compress.*` options, replaces only `text` with the compress preview and adds `text_artifact`. State, session, paths and commands are never touched. Non-JSON, no text, small text or any error: output unchanged. No new network, no model, no new config.
Review: GO (independent). Artifacts follow the existing compress retention (0600, `compress.keep_days`); numbers are kept exact (UseNumber).
## Not done
Compressing `commands`/`changed_paths` lists; the transcript files (already 0600 on disk).
