# script-internal real host 2026-12-22T08:31:28Z  head 7b26874  base bd1524e  model sonnet
2.1.355 (Claude Code)

## before
- answer: ERR-json JSON Parse error: Unexpected identifier "Original" ERR-read Permission denied for Read: ctx-optimize shunt: /private/var 
- rows: compressed=1 shunt_denied=1 script_internal=0 image_shrunk=1

## after
- answer: items=2000 read=whole 
- rows: compressed=0 shunt_denied=0 script_internal=6 image_shrunk=1

## checks
- PASS a script's Bash and Read carry a repl_ tool_use_id
- PASS REPL itself is a direct (toolu_) call
- PASS after: the script JSON.parsed the whole output
- PASS after: the script read the whole file over the shunt threshold
- PASS after: nothing replaced, nothing denied
- PASS after: script-internal rows (Bash, Read, shunt)
- PASS after: the image read inside the script was still shrunk
- PASS before: the old binary replaced or denied a script's call and the same script fails

## direct (code mode off)
- ids: Bash toolu_01WwuCANYbZFfymLJfjxYMNX Bash toolu_012iCfc9wYQjJbbvFVJm39GE 
- usage: {'decisions': 2, 'compressed': 1, 'recoveries': 1, 'bytes_gross': 29225, 'bytes_read_back': 28, 'bytes_saved': 29197, 'script_internal': None}
- PASS direct: toolu_ ids only
- PASS direct: an ordinary call is still compressed and marked direct
- PASS direct: the recovery row carries the same session as the compressed row
- PASS direct: usage counts gross, read back and net

work dir: /private/var/folders/cb/fw9_2_fd39n1jn_xm5r7q1dh0000gn/T/ctxo-script.MlAsOC
RESULT: PASS
