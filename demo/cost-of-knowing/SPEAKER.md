# The Cost of Knowing: 15-minute segment (TNJUG, 5 Dec 2026)

Not a product pitch. One claim: before an agent writes a line, it pays to find out what is in the repo, and most of that bill is output nobody needed. Everything below runs offline from this folder; if the laptop misbehaves, show `fallback/results.md` and the saved files in `fallback/`. Command time for all beats together is under 3 seconds (see rehearsal/ and RESULTS.md); the rest is talking.

Setup before the talk (not on stage):
```
cd demo/cost-of-knowing && bash rehearse.sh 1        # proves the machine works, uses a temp store and temp HOME
export HERE=$PWD OUT=$PWD/fallback C=<a temp copy of ~/ctx-bench-arena/multilang/corpora/java-gson>   # the pinned gson 828a97b
export HOME=$(mktemp -d) XDG_CONFIG_HOME=$(mktemp -d) CTX_OPTIMIZE_STORE=$(mktemp -d)               # never your real config
(cd $C && ctx-optimize config input-compress on && ctx-optimize up)
. lib/demo.sh
```
If you skip the exports and just want the numbers: `cat fallback/results.md`.

## 0:00 to 2:00 The bill nobody itemises
Say: an agent that "just looks around" is a context-acquisition machine. Every Read, grep and shell command pastes its whole output into the model's input, and the model re-reads it on every later turn. Target repo: google/gson, 249 java files, pinned commit.
Show: `d_sizes fallback/baseline/read_Gson.java.txt fallback/baseline/grep_toJson.txt fallback/baseline/shell_find_ls.txt`
Land: 79 KB, 106 KB, 35 KB. Bytes/4 is an estimate (about 20k, 27k, 9k tokens), not a tokenizer count.

## 2:00 to 5:00 Read and search
Say: one whole-file Read of Gson.java and one grep for a common word.
Run: `d_read` then `d_grep` (79,204 bytes; 810 lines, 106,283 bytes).
Run: `d_hook read_Gson.java.txt Read` and `d_hook grep_toJson.txt Grep`. This is the real hook (`ctx-optimize hook post-tool`) fed a Claude-shaped payload. Point at: the pointer line first, the numbered head, the "..." gaps, the preserved tail.
Land: Read 79,204 to 5,592 bytes (-93%), grep 106,283 to 14,670 (-86%), measured in fallback/results.md.
Recovery, not loss: the original is saved. `d_recover <Original path from the preview> 406` returns an exact original line (the check in run.sh does this automatically and records yes).

## 5:00 to 7:00 Shell output
Run: `d_hook shell_find_ls.txt Bash`, then `d_recover <that Original path> 153`.
Land: 35,037 to 11,648 bytes (-67%). Say what it does not do: a small output (javac lint, 2,000 bytes) is left alone, and a command that fails is delivered in full by the host, the hook cannot replace it.

## 7:00 to 9:00 Images
Run: `d_image`.
Say: a 1920x1080 screenshot is read at 1024 px on the long edge from a copy under the store; the original file is untouched (sha shown). Token estimate is ceil(w/28) x ceil(h/28), read from internal/imgshrink/imgshrink.go: 2,691 to 777, an estimate, not the provider's bill.
Say the awkward part: the shrunk copy is a larger FILE (145,680 vs 81,294 bytes, grayscale source re-encoded as RGB). Bytes are not what a model is billed for on images; pixels are. I have not measured provider-billed image tokens.

## 9:00 to 12:00 The graph
Say: reading is the expensive way to ask "who calls this". A deterministic parse (no model, no embeddings) of the repo into a graph answers it with file:line.
Run: `d_graph` (change-plan for TypeToken.getType, about 15 ms, about 2 KB, against a grep of 26 KB), then `d_card`.
Say the build cost: `ctx-optimize up` took about 2 s for 249 files.
Then immediately, the limits (next section) so nobody leaves with the wrong number.

## 12:00 to 14:00 What does not work (say all of it)
- Recall. Against a text ground truth over 296 uniquely named methods, the graph found 68.6% of caller files (precision 99.3%). Run `d_miss`: it reports 2 nodes for TypeToken.isAssignableFrom where the text has 18 files. Calls are attributed only when a name is unique; overloaded and repeated names are not (223 such methods, 122 with any caller edge). The ground truth is a textual heuristic, not a compiler.
- Card bodies pass through a secret scrubber that can mangle lines containing a word like "token" (seen on JsonTreeReader.nextString). Raw output is in fallback/graph.
- Savings per result are not savings per session. A single-result byte reduction is not a whole-session token saving. I ran a small A/B, three pairs of the same Sonnet agent on gson tasks with ctx-optimize off or on, graded by a hidden test script (everything passed in both arms). Easy pilot: ON cost 24% more on one sample. Harder task, two pairs: ON cost 14% and 8% less, and returned 24 to 31% fewer tool-result bytes to the model. Two pairs cannot show a saving or a loss, and the agent in the ON arm never once queried the graph: the only thing that acted was the hook compressing two or three large shell outputs. The fixed prefix (system prompt, tools, global instructions) was 18k to 29k tokens and 24 to 64% of each run's cost. Full numbers: experiment/COMPARISON.md.

## 14:00 to 15:00 Next
Planned, not shipped: Copilot CLI and opencode support. Parked: output delegation (a model answering large outputs), because it is not deterministic; the input side comes first.
Close with the one sentence: "Single-result byte reductions are not whole-session token savings; here is exactly how I measured both, and what I could not verify."

## If something breaks
Skip to `cat fallback/results.md`; every number in this script comes from files in fallback/ (raw outputs, hook JSON, previews, graph outputs).
