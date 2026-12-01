# RESULTS: The Cost of Knowing (issue #52)

Branch demo/cost-of-knowing. Corpus: google/gson @ 828a97be0f8d58108b140b77df8dc76b657f4a87 (249 java files). Binary: ctx-optimize v0.18.2 (a3eea47) on PATH. Machine load during the runs: 3.5 load average (see fallback/environment.txt). Raw files for every number are under demo/cost-of-knowing/fallback/ (offline demo) or experiment/raw/ (A/B). A single-result byte reduction is not a whole-session token saving.

## VERIFIED (measured here, raw file named)
| claim | number | raw file |
|---|---|---|
| whole-file Read of Gson.java through the real post-tool hook | 79,204 to 5,592 bytes (-92.9%); est tokens 19,801 to 1,398 (bytes/4, an estimate) | fallback/results.json, fallback/compress/read_Gson.java.txt.preview.txt |
| rg -n toJson over the repo | 106,283 to 14,670 bytes (-86.2%) | fallback/compress/grep_toJson.txt.preview.txt |
| find/ls listing (303 lines) | 35,037 to 11,648 bytes (-66.8%) | fallback/compress/shell_find_ls.txt.preview.txt |
| small output left alone | javac -Xlint output 2,000 bytes: hook passed through | fallback/results.json |
| exact recovery | an original line from the middle (not shown in the preview) comes back identical via ctx-optimize read-lines of the saved copy, for all three; the saved copy is byte-identical to the original | fallback/results.json (recovery, artifact_identical_to_original) |
| image shrink | 1920x1080 to 1024x576; est tokens 2,691 to 777 (-71.1%); original sha256 unchanged; copy under the store | fallback/results.json (image) |
| image token estimator | ceil(w/28) x ceil(h/28), internal/imgshrink/imgshrink.go EstTokens (lines 36-44), read, not guessed | source |
| graph build | about 2 s for 249 files (6 modules) | fallback/graph/up.time.txt |
| graph query cost | card/change-plan/affected 14.7 to 17.6 ms best of 3 (load average 3.5); outputs 268 to 2,862 bytes against 10 to 26 KB of grep output and 15 to 42 KB to read the defining file whole | fallback/results.md, fallback/graph/ |
| graph correctness vs text ground truth | file-level callers over 296 uniquely named methods: recall 0.686, precision 0.993; 79 methods missed at least one caller file; calls on 223 repeated/overloaded names only partly attributed (122 have any edge) | fallback/results.json (graph.correctness); method and its heuristic caveat stated in fallback/results.md |
| hooks never touched the owner's config | guard reported real ~/ctxoptimize config, audit log, Claude and Devin settings UNCHANGED after every run | run output |
| A/B pilot, pair 1 (easy task) | both 21/21; A 0.2089 USD, B 0.2591 USD (+24%) on one sample; B never queried the graph; prefix about 28.9k tokens in both | experiment/raw/pair1, experiment/COMPARISON.md |
| A/B pairs 2 and 3 (hardened task 2) | all four runs 28/28. Cost computed from actual usage: pair 2 A 0.3521 / B 0.3039 (-14%), pair 3 A 0.3764 / B 0.3467 (-8%); mean -11%, spread 4 points, n=2. Arm B never queried the graph (0 ctx-optimize tool calls in any pair); hooks compressed 2 to 3 Bash outputs per run. Pair 2 A had a hung tool (wall 204 s vs API 78.6 s) and one ls of the experiment root; pair 3 had no leak | experiment/raw/pair2, raw/pair3, experiment/COMPARISON.md |
| usage-report tool | computed cost vs Claude Code's own cost line: 25.76 vs 25.79 USD on a 770-message transcript (0.1%), exact on the smoke and pair transcripts | experiment/usage-report, raw/pair*/arm*.usage.md |
| harness checks | reference solution 28/28 on task 2 (21/21 on task 1); untouched tree fails both | experiment/grader |

## NOT VERIFIED (and why)
- Whole-session token or cost savings from ctx-optimize: no evidence yet. Three pairs are inconclusive (+24% on the pilot, then -14% and -8% on the hardened task, one sample per arm each, and the graph was never used by arm B). No claim is made.
- Provider-billed image tokens: only the estimator was applied; no real image-read run compared billed input tokens.
- Output delegation: parked, not measured.
- Any saving or loss from ctx-optimize in a session: n=2 on task 2 is inconclusive (see COMPARISON.md verdict). The graph was never used by the agent in arm B, so nothing here measures graph value in a session.
- The project's own test suite: no Maven on the machine; grading used a javac harness (24 behaviour checks) and text checks, so existing JUnit tests were not run on either arm's result.
- Copilot CLI and opencode support: planned, not built, nothing to verify.
- Devin / Codex paths: not exercised in this demo.

## Known problems found while measuring (shown, not hidden)
- The graph misses caller files (recall 0.686); `affected TypeAdapter` reported 1 impacted node (the file) although subclasses exist (interactive probe, raw output not saved); `card` body text can be mangled by the secret scrubber on identifiers like token (seen on JsonTreeReader.nextString: "JsonToken token: <redacted ...>").
- The shrunk image copy is a larger file than the original (145,680 vs 81,294 bytes) because the grayscale source is re-encoded; pixel count (the estimate's basis) is what shrinks.
- Hook cannot replace the output of a failing command (host delivers it in full) and a small output is never compressed.
- In -p mode claude 2.1.333 offers no Grep/Glob unless `--tools` is passed; `--tools Bash,Read,Edit,Write,Grep,Glob --strict-mcp-config` fixes it identically for both arms (verified in the init event). Even then the agents used Bash for almost everything.

## Settings and models
Model for every A/B run: `--model sonnet`, resolved id claude-sonnet-5-5 in each transcript; `--setting-sources project`, `--dangerously-skip-permissions`, headless `-p`. Prices: experiment/usage-report/prices.json (source and fetch date inside). No model was used in run.sh (steps 1 to 4): it is deterministic and offline.

## Rehearsal (stopwatch, command time only)
The 15 minutes are talking time; these are the seconds the beats' commands take. `bash rehearse.sh 2`, temp store and HOME, guard on; raw: rehearsal/run1.tsv, run2.tsv and each beat's output. Beat 0 (compression on + graph build) happens before the talk; in run 2 the build was incremental and cheaper.

Run 1:

| beat | what | seconds |
|---|---|---:|
| 0 | setup: compression on + graph build (before the talk) | 2.33 |
| 1 | cost of acquisition: baseline sizes | 0.03 |
| 2 | read: whole file size | 0.02 |
| 3 | search: grep size | 0.02 |
| 4 | read/search: hook preview (Read) | 0.05 |
| 5 | search: hook preview (Grep) | 0.05 |
| 6 | shell: hook preview (Bash find) | 0.04 |
| 7 | recover an exact line with read-lines | 0.02 |
| 8 | image: shrink and dimensions | 0.10 |
| 9 | graph: change-plan vs grep chain | 0.04 |
| 10 | graph: card | 0.03 |
| 11 | limits: a miss the graph has | 0.04 |

Run 2:

| beat | what | seconds |
|---|---|---:|
| 0 | setup: compression on + graph build (before the talk) | 0.06 |
| 1 | cost of acquisition: baseline sizes | 0.04 |
| 2 | read: whole file size | 0.02 |
| 3 | search: grep size | 0.02 |
| 4 | read/search: hook preview (Read) | 0.05 |
| 5 | search: hook preview (Grep) | 0.05 |
| 6 | shell: hook preview (Bash find) | 0.04 |
| 7 | recover an exact line with read-lines | 0.02 |
| 8 | image: shrink and dimensions | 0.06 |
| 9 | graph: change-plan vs grep chain | 0.04 |
| 10 | graph: card | 0.03 |
| 11 | limits: a miss the graph has | 0.04 |

Run 1 total command time 2.77 s, run 2 0.47 s. Not rehearsed: a human delivering the 15 minutes. The SPEAKER.md timings are a script, not a stopwatch result.
