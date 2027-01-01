# Smaller files: gzip old saved outputs and old log parts

Status: built on feat/smaller-files, waiting for the owner.

## Context

One Mac: artifacts/ 886 MB (text 458 MB, images 427 MB, almost all older than a day), compress.ndjson 216 MB,
graph files 646 MB, lookup indexes 140 MB. compress.keep_days is 60 there.

## Decision

1. Saved outputs (*.txt, *.pretty.json) older than 72 hours become <name>.gz (gzip, Go standard library).
   The mtime is kept, so age and size limits behave as before. Files of one disk block or less stay plain.
2. `read-lines` takes the printed path as before and reads the .gz when the plain file is gone. For three days the
   path also works with cat, rg and Read. After that only read-lines (or gzip -dc, rg -z on the .gz) does.
3. compress.ndjson: past 8 MB the hourly prune renames it to a part, compress-<time>.ndjson. Parts are later
   gzipped in chunks of at most 8 MB, each with the mtime of its newest row. usage and the dashboard read parts
   and the live file. Rows and the live file are unchanged.
4. The gzip work runs in a detached `__compact` process that a hook or `run` starts at most once an hour
   (same mechanism as autosync, no daemon). A hook only stats one marker file.

### Why 72 hours

Real session history on the Mac in the task: of 738 direct opens (cat or Read) of a saved output whose age is
known, 8 came after 24 hours, 2 after 72 hours, none after 7 days.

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

## Measured

Saved outputs, generated from real files and commands (macOS, Apple silicon, load average 20 to 50):

- gzip level 6: 18.6% of the bytes, 0.4 ms to write and 0.2 ms to read a 33 KB file. Level 9 gains 0.6 points, 5x slower.
- 8000 files in artifacts/: 278 MB of disk to 64 MB. One background pass: 15 s CPU.
- Compression log, 210 MB: 29 MB in 26 parts, usage totals identical once the old rows are pruned.
  usage took 0.9 s over the parts, 0.6 s over one plain file.
- Hourly hook with that log: 4.1 s wall (1.5 s CPU) before, 15 ms now (a rename replaces the rewrite).
- Hook that saves an output, 8000 saved files, 150 runs each, interleaved, CPU min / median:
  v0.25.0 31 / 47 ms; new 31 / 46 ms; new on a gzipped folder 31 / 46 ms. Small result: 6 / 9 ms in all three.
  The 25 ms gap between them is the existing walk of artifacts/ on every save, unchanged here.
- The one hook an hour that starts the pass: about 2 ms more.

## What it saves on the Mac in the task

From its aggregates (2027-01-01): text 458 MB, images 427 MB, 626 MB aged 7 to 30 days, 251 MB 1 to 7 days,
9 MB under a day, oldest file 17 days, keep_days 60, size cap at the default 1024 MB.

Estimates: the snapshot has no split at 3 days, so the 1 to 7 day bytes are taken as even per day, text as the
same share at every age, and gzipped text as the measured 23% of disk blocks.

- keep 60 (that machine): text 458 MB to about 140 MB, about 315 MB less at once.
- That is not the lasting saving there: 886 MB in 17 days reaches the 1024 MB cap within days, with or without
  gzip. With it the cap holds about 1.5x as much history. The disk saving lasts only below the cap.
- keep 7 (the default): that machine would hold 260 MB, about 195 MB with gzip, about 65 MB less.
- Log: about 216 MB to 30 MB (the log does not depend on the 72 hours).

## keep-days default

With the same snapshot: 7 days keeps 260 MB, 3 days about 110 MB (7-day rate, no finer data), 1 day 9 MB (a quiet
day; the 17-day average is 52 MB a day). A lower default changes nothing on a machine that sets its own, like this
one. Left at 7.

## Also checked

- Stored once: text by content hash, images by source hash and size. An image copy "-full" repeats the user's own
  file on purpose (a link would tie our mtime to theirs). Outputs over 32 MB from `run` keep their spool name, so two
  identical ones are stored twice.
- Where the saved path is shown: the preview and its read-lines line, the pretty-copy line, `run`'s "full output
  kept in", status, the skill's compress reference, docs/cli.md, docs/hooks.md, docs/troubleshooting.md, the site's
  compression, guide and cli pages (site left as is). Code mode does not read saved outputs. The dashboard and usage
  read the log through one function.
- Copilot keeps its originals in the system temp folder; that folder is not gzipped.

## Costs

- A v0.25.0 binary on the same store cannot read the .gz files or log parts (usage would show less there).
- A resumed session that cats a path older than three days gets "no such file".
- Until a rotated log part is gzipped and aged out (an hour or two), usage can count rows older than keep-days.
  No row is removed early.
