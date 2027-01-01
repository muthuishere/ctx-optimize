# Smaller files: gzip old saved outputs and old log parts

Status: built on feat/smaller-files, waiting for the owner.

## Context

One Mac: artifacts/ 886 MB (text 458 MB, images 427 MB, almost all older than a day), compress.ndjson 216 MB,
graph files 646 MB, lookup indexes 140 MB. compress.keep_days is 60 there.

## Decision

1. Saved outputs (*.txt, *.pretty.json) older than 24 hours become <name>.gz (gzip, Go standard library).
   The mtime is kept, so age and size limits behave as before. Files of one disk block or less stay plain.
2. `read-lines` takes the printed path as before and reads the .gz when the plain file is gone. For a day the
   path also works with cat, rg and Read. After that only read-lines (or gzcat, rg -z on the .gz) does.
3. compress.ndjson: past 8 MB the hourly prune renames it to a part, compress-<time>.ndjson. Parts are later
   gzipped in chunks of at most 8 MB, each with the mtime of its newest row. usage and the dashboard read parts
   and the live file. Rows and the live file are unchanged.
4. The gzip work runs in a detached `__compact` process that a hook or `run` starts at most once an hour
   (same mechanism as autosync, no daemon). A hook only stats one marker file.

## Not done

- Gzip at write time: breaks the printed path at once.
- macOS file-system compression (ditto --hfsCompression) keeps every path readable, but is macOS only, needs an
  external tool, saved less (64% of disk blocks in a test, against about 80% for gzip) and does not reduce the
  file sizes that the storage limit counts.
- Restoring a .gz when something reads the old path (a PreToolUse hook): only some hosts have that hook.
- Images: content-addressed, already stored once. PNG at best compression is about 19% smaller but 7x slower.
- Graph files stay plain, sorted, git-diffable. Leaving out default values on edges (producer "code",
  confidence EXTRACTED, weight 1) would save about 15% of edges.ndjson, but changes the format that older
  binaries read. Proposed only.
- extract.cache gzips to 24% at about 5 ms/MB to write and 1 ms/MB to read, on the fast update path. Not built.
- keep-days default stays 7.

## Costs

- A v0.25.0 binary on the same store cannot read the .gz files or log parts (usage would show less there).
- A resumed session that cats a path older than a day gets "no such file".
