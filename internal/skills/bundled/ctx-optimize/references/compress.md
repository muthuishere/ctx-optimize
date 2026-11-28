# compress / read-lines — recoverable compression of large tool output

No model. When a tool result is large, ctx-optimize can replace it with a preview and save the exact original.
You will recognise one by its first lines (the pointer comes first, so a host that shows only the start of a
result still shows it):

```
Original: /home/me/ctxoptimize/artifacts/3f9a0c7e12b4d5a6.txt
Read specific lines: ctx-optimize read-lines /home/me/ctxoptimize/artifacts/3f9a0c7e12b4d5a6.txt --from 4 --to 24
exit status: 1
1 | Building...
...
1000 | Build failed
```

- The preview is verbatim lines with their ORIGINAL numbers: first three, middle three, last three and every
  error/warning/exception/pass/fail line. `...` marks omitted lines. A line was clipped if it ends with `…`.
- To see what was omitted: `ctx-optimize read-lines <path> --from N --to M` (exact lines, numbered, never
  compressed). Read the range the preview names, then widen it if needed. Do not re-run the command or read the
  whole file. `read-lines` reads only ctx-optimize artifacts.
- `ctx-optimize` commands (including `code run`) are never compressed. A small output is never compressed.
- By hand: `cmd 2>&1 | ctx-optimize compress --command "cmd" --exit-code $?`. Tune: `ctx-optimize config
  compress.lines 40` (also `compress.bytes`, `compress.line_bytes`, `compress.max_lines`, `compress.keep_days`,
  `compress.max_store_mb` = total size cap of saved outputs, default 1024, oldest removed first).
- Automatic, opt-in: `ctx-optimize install --claude --compress` / `--devin --compress` (and `--session-check`).
  One catch-all hook: any tool's result (Bash, Read, Grep, Glob, WebFetch, MCP on Claude; every tool on Devin) is
  replaced when it is large, by size, not by tool. A tool the hook has no verified shape for passes through.
  A failing Claude command (non-zero exit) is delivered by the host in full: its result cannot be replaced.
- A result that is one JSON document on one line shows an outline instead (keys and types to depth 3, array lengths,
  the first 3 items of each top-level array) and a **Pretty copy** path: one value per line, same key order. Use
  `read-lines <pretty copy> --from N --to M` to reach the middle of it; the `Original` is the exact one-line bytes.
- "Saved by Devin, may be partial": Devin's own copy of a very large result was cut short by Devin; the preview
  cannot tell. Re-run the command to a file if the missing part matters.

## Switching it off

`ctx-optimize config input_compression off` (tool-result hook), `config image_compression off` (image shrink hook), `config output_delegation off` (`delegate run`), `config all off` (master; wins over the three). Add `--project` for this repo only (project wins over global); absent = on; values on|off. Hooks stay installed and pass through, recording reason `disabled`. `compress`, `image shrink`, `read-lines` still work when typed.

## Screenshots and images (ADR 55)

- A large PNG/JPEG you read is shrunk for you when the hook is installed (`install --claude --compress`): the read is redirected to a
  copy at most `compress.image_max_edge` (default 1024) px on the long edge, in `<store>/artifacts/images/`. The user's file is unchanged.
- By hand: `ctx-optimize image shrink <file> [--edge N]` prints the path of the smaller copy (or the same path if it is already small).
  Read that path instead. For small text in a screenshot, raise the edge (`--edge 1568`) rather than reading the original.
- `@file.png` mentions and pasted images are attached before any hook runs and are NOT shrunk: read the file with your read tool instead.
