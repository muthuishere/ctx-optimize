# opencode host e2e 2026-12-06T09:37:03Z  commit   model ollama/qwen3:30b-a3b-instruct-2507-q4_K_M  opencode opencode v2.3.0  work /private/var/folders/cb/fw9_2_fd39n1jn_xm5r7q1dh0000gn/T/ctxo-oc.vY0ZgM
- PASS installer wrote the managed plugin into the temp OPENCODE_CONFIG_DIR
- opencode run exit=0
- PASS opencode: a shell result was compressed live (2 rows, host=opencode)
- PASS opencode: both shell calls (seq 20000; sh -c 'seq 3000; exit 3') reached the hook
- PASS opencode: the image read was shrunk or carded (image row)
- PASS artifact holds the output OpenCode handed the hook (    2001 lines; OpenCode's own 2000-line tail cap applies first)
- PASS shell result shape as the model sees it: preview with Original:/read-lines hint and exit status 0
- PASS failing command (exit 3): compressed, and the preview keeps 'exit status: 3'
- PASS opencode's own session store holds the compressed preview (artifact name present)
- PASS the original full-size image is not what the session stored

| kind | tool | outcome | reason | rows | bytes in | bytes out |
|---|---|---|---|---|---|---|
| decision | shell | compressed | compressed | 2 | 22394 | 1205 |
| image |  |  | shrunk | 1 | 877779 | 463080 |
- PASS read-lines through the shell: the stored call completed and returned lines 1700-1701 of the artifact
- PASS read tool on the artifact path: completed with lines 1500-1501, no external-directory block (stored part status completed)
- FAIL MCP direct call: no compressed row (DIRECT_COMPRESSED=0 MCP_ROWS=0 ); tools seen:    1 "tool":"read"    3 "tool":"shell" 
- FAIL MCP: stored direct result is not the preview ({"name": "e2edirect_mid_text", "input": "{}", "status": "completed", "text": "MID-ROW-1 sample row of text from the mid_text tool padding padding\nMID-ROW-2 sample row of text from the mid_text tool padding padding\nMID-ROW-3 sample row of text from the mid_text tool padding padding\nMID-ROW-4 sampl)
- FAIL Code Mode: an inner call was compressed (DIRECT_COMPRESSED=0 MCP_ROWS=0 )
- PASS Code Mode: the program saw all 700 lines of the MCP result
- PASS binary missing: opencode finished (exit 0) and the model got its OWN full result, uncompressed
- PASS binary missing: no metrics row written (nothing ran)
- PASS bad config.json: opencode finished (exit 0); result left uncompressed (fail open)
- PASS tool error: the shell failure and the read error reached the model unmodified; the run finished (exit 0)

pass=16 fail=3  (results: /private/tmp/claude-501/s/245872700034/scratchpad/main-export/e2e/results/opencode-2026-12-06-63696.md)
