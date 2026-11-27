# Spike: compress ANY big tool result (2026-11-27)

Hosts: Claude Code 2.1.332 (haiku, `claude -p --settings <temp> --setting-sources ""`), Devin 3000.15.14 (`devin --config <temp> -p`). Synthetic data only; temp configs; real user configs untouched (Devin local MCP in a scratch `.devin/`). Total spend ~ $0.03 Claude (haiku) + Devin free plan. Scratch: sp/ (hook.js logs payloads, replaces with marker ZEBRA-<tag>-<mode>).

Owner rule under test: trigger is SIZE, not tool; catch-all matcher; latency acceptable.

## Matrix (VERIFIED = model quoted the marker; none of the original)

| host | tool (tool_name) | PostToolUse fires | payload: where the result is | saved-output path | replace | working form |
|---|---|---|---|---|---|---|
| Claude | Bash | yes | tool_response.stdout (30,000-char clip) | persistedOutputPath + persistedOutputSize (>30k) | VERIFIED | updatedToolOutput, object in own shape |
| Claude | mcp__<server>__<tool> | yes (+ mcp_server field) | tool_response = STRING. <=25k tokens: full text. >25k tokens: Claude has already swapped it for "Error: result (N chars) exceeds maximum... saved to <path>" (1.6 KB) | in that string: ~/.claude*/projects/<proj>/<session>/tool-results/mcp-<server>-<tool>-<ts>.txt | VERIFIED | updatedMCPToolOutput (array [{type:text,text}] ) AND updatedToolOutput string both work; decision:block+reason IGNORED |
| Claude | Read | yes | tool_response {type:text,file:{filePath,content,numLines,startLine,totalLines}} | none (Read hard-fails >25k tokens, 3,000 x 40 chars errors; hook sees the pre-limit result only when it succeeds) | VERIFIED | updatedToolOutput object mirroring the shape |
| Claude | Grep | yes | tool_response {mode,numFiles,filenames,content,numLines,totalLines,appliedLimit} | none | VERIFIED with object shape; plain STRING updatedToolOutput IGNORED (model saw original) | mirror shape |
| Claude | Glob | yes | {filenames[],numFiles,truncated,durationMs} | none | VERIFIED (replaced one array element only; a real impl must replace the whole filenames array) | mirror shape |
| Claude | WebFetch | yes | {bytes,code,codeText,result,durationMs,url}; result is ALREADY a small-model summary (372 chars for example.com) | none | VERIFIED | mirror shape. Note: http:// is upgraded to https:// so a local http server cannot be fetched; tested on example.com |
| Devin | exec | yes | tool_response {success,output,error}; output = ~20-26 KB view | overflow_path (large only) | VERIFIED | updatedToolOutput {success,output,error} (string also, per earlier spike) |
| Devin | read | yes | output = <file-view ...> wrapper, 25,513 chars for a 3,000-line file | none | VERIFIED | same |
| Devin | grep | yes | output ~10 KB (limited to 100 matches) | overflow_path | VERIFIED | same |
| Devin | glob | yes | output ~10 KB | overflow_path | VERIFIED | same |
| Devin | mcp__<server>__<tool> | yes | output ~10 KB view of the 63 KB text | overflow_path | VERIFIED | same |
| Devin | webfetch | yes | output "# Web Content from <url> ..." | none | VERIFIED | same |
| Devin | mcp_list_servers / mcp_list_tools | yes (also fires for meta tools) | small | none | n/a | |

Not tested: Claude WebSearch, Task/Agent, NotebookRead; Devin edit/write/subagent tools. Both hosts fire PostToolUse for every tool seen, so a catch-all is feasible.

## Catch-all matcher
- Claude: matcher "*" VERIFIED (fired for Bash, Read, Grep, Glob, WebFetch, mcp__*). Matcher omitted VERIFIED (Glob replaced). Matcher "" fires (payload logged) but the replacement was not distinguishable in that run (haiku quoted only the first 100 chars). Matcher "mcp__.*" fired for the MCP tool and not for Glob (VERIFIED regex).
- Devin: matcher "*" VERIFIED (read, grep, glob, webfetch, mcp, exec). Matcher omitted VERIFIED (exec).

## Hook overhead on small results (real `ctx-optimize hook post-tool`, 5 runs each, Mac not idle)
- small Bash/exec/grep/MCP payload that passes through: 41-58 ms (process start). Of that, ~all is binary start; the host adds its own dispatch.
- Current binary only compresses Bash/exec: a Claude Grep and MCP payload returned empty (pass-through) today.
- 10 MB cases below: 98-228 ms.

## 10 MB curl through the shell (python http.server, synthetic)
(a) log-like, 9.46 MB, 110,001 lines. (b) minified single-line JSON, 10.0 MB, 89,981 items.

| | Claude Bash (a) | Claude Bash (b) | Devin exec (a) | Devin exec (b) |
|---|---|---|---|---|
| full text reaches hook? | NO inline: stdout = 30,000-char clip; persistedOutputPath = full 9,458,890 / 10,000,136 bytes (exact size in persistedOutputSize) | same | NO inline: output ~22 KB / ~20.7 KB; overflow_path = full copy | same |
| unmodified: what the model saw | ~1.9-2.3 KB: "Output too large" notice + 2 KB preview + path | same | ~22 KB / ~20.7 KB view (+ path text) | same |
| hook latency (real binary) | 168-228 ms | 124-136 ms | 145-168 ms | 98-113 ms |
| can read-lines reach the middle? | YES: Read offset 50000 limit 2 returned the real lines 49999-50000 (totalLines 110001) | NO: totalLines 1; Read at offset 50000 returned EMPTY content | in the earlier spike path only; Read follows path | NO: "Offset 50000 is beyond end of file (3 lines)"; model must use byte tools |
- WARNING Devin overflow copy is NOT the full output: for (b) the file held 75,221 of 89,981 items, 8.36 MB vs 10.0 MB served (head and tail intact, valid-looking end) - cause unexplained. A compressor that treats overflow_path as the whole must state it as "Devin's copy".
- Devin model on its own redirected a (a) run to a /tmp file with tee/wc/head (earlier spike observation repeated): the tool result was already ~150 chars, nothing to compress; the hook cannot see that.
- Single-line JSON today: the model gets the clipped first line only (Claude 2 KB preview; Devin ~20 KB) and Read cannot reach the middle. Option: a JSON-aware preview when the saved text is one JSON line: key outline, array lengths ("items: array[89981]"), first N items, plus a hint to use `jq`/`head -c`. Not built; proposal only.

## Re-send / resume / compaction (owner question)
- Claude: the transcript JSONL stores the REPLACED text (marker present, 0 lines of the original in the 78 KB transcript). So resume and compaction re-send the small version. The original stays in tool-results/<id>.txt on disk. Not tested: the model re-reading the persisted file itself later.
- Devin: not verified (session store not inspected).
- Caveat both: if the model later Reads the saved file, that new Read result is itself a tool result and is compressed again by the same rule.

## Limitations / gotchas
- Claude built-in tools need updatedToolOutput in the tool's OWN object shape (string ignored for Grep); MCP accepts string, array, or updatedMCPToolOutput. decision:block is ignored for PostToolUse on MCP.
- Claude Read errors above 25k tokens before the hook sees it; nothing to compress, and Read has no persisted path.
- Claude MCP >25k tokens: hook sees only the pointer string (1.6 KB); the full text is the saved file. Size trigger must use the file size, not the payload length.
- Claude WebFetch/Devin webfetch results are small summaries already.
- Devin rewrote the temp --config file on first run (added org and login fields): use a copy per run.
