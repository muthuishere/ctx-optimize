# compress / read-lines — recoverable compression of large tool output

No model. When a tool result is large, ctx-optimize can replace it with a preview and save the exact original.
You will recognise one by its last lines:

```
998 | Tests passed: 98
1000 | Build failed
exit status: 1

Original: /home/me/ctxoptimize/artifacts/3f9a0c7e12b4d5a6.txt
Read specific lines: ctx-optimize read-lines /home/me/ctxoptimize/artifacts/3f9a0c7e12b4d5a6.txt --from 4 --to 24
```

- The preview is verbatim lines with their ORIGINAL numbers: first three, middle three, last three and every
  error/warning/exception/pass/fail line. `...` marks omitted lines. A line was clipped if it ends with `…`.
- To see what was omitted: `ctx-optimize read-lines <path> --from N --to M` (exact lines, numbered, never
  compressed). Read the range the preview names, then widen it if needed. Do not re-run the command or read the
  whole file. `read-lines` reads only ctx-optimize artifacts.
- `ctx-optimize` commands (including `code run`) are never compressed. A small output is never compressed.
- By hand: `cmd 2>&1 | ctx-optimize compress --command "cmd" --exit-code $?`. Tune: `ctx-optimize config
  compress.lines 40` (also `compress.bytes`, `compress.line_bytes`, `compress.max_lines`, `compress.keep_days`).
- Automatic, opt-in, Claude Code only: `ctx-optimize install --claude --compress` (and `--session-check`).
  A failing command (non-zero exit) is delivered by the host in full: its result cannot be replaced.
  Devin runs the hook but ignores replacement, so it is not installed there.

## Screenshots and images (ADR 55)

- A large PNG/JPEG you read is shrunk for you when the hook is installed (`install --claude --compress`): the read is redirected to a
  copy at most `compress.image_max_edge` (default 1024) px on the long edge, in `<store>/artifacts/images/`. The user's file is unchanged.
- By hand: `ctx-optimize image shrink <file> [--edge N]` prints the path of the smaller copy (or the same path if it is already small).
  Read that path instead. For small text in a screenshot, raise the edge (`--edge 1568`) rather than reading the original.
- `@file.png` mentions and pasted images are attached before any hook runs and are NOT shrunk: read the file with your read tool instead.
