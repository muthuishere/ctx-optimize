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
  whole file. `read-lines` reads only ctx-optimize artifacts. A saved output older than three days is kept gzipped as `<name>.gz`: pass `read-lines` the printed path as it is (`cat` on that path finds nothing then; `gzip -dc` or `rg -z` read the `.gz`).
- `ctx-optimize` commands (including `code run`) are never compressed. A small output is never compressed.
- By hand: `cmd 2>&1 | ctx-optimize compress --command "cmd" --exit-code $?`. Tune: `ctx-optimize config
  compress.lines 40` (also `input-compress bytes`, `input-compress line-bytes`, `input-compress max-lines`, `input-compress keep-days`,
  `input-compress max-store-mb` = total size cap of saved outputs, default 1024, oldest removed first).
- Automatic, opt-in, OFF until switched on: `ctx-optimize config input-compress on` installs the hooks (Claude Code, Devin) and turns it on (manual path: `install --claude --compress` / `--devin --compress`, then the same command).
  One catch-all hook: any tool's result (Bash, Read, Grep, Glob, WebFetch, MCP on Claude; every tool on Devin) is
  replaced when it is large, by size, not by tool. A tool the hook has no verified shape for passes through.
  A failing Claude command (non-zero exit) is delivered by the host in full: its result cannot be replaced.
- **At the source** (issue #54): `ctx-optimize run [--out FILE] [--append] -- <cmd> [args...]` runs a build/test command, keeps the full output (saved artifact; `--out FILE` also gets it, live), prints the preview above (failures, verdict lines, `exit status: N`, the `read-lines` pointer) and exits with the command's own status. One argument is a shell line (`run -- 'go test ./... 2>&1'`); several are an argv. Use it instead of `cmd > log 2>&1; tail log`, and for a command that may fail: a failing Claude Code command is delivered by the host in full, but through `run` the result is already small. Output appears when the command ends (not live). Off (the default) = a plain pass-through: it streams, `--out` still works, the exit code is unchanged. Rows (audit on) carry host `run`; a command that redirects its own output to a file is labelled `redirected`, not `below-threshold`.
- A result that is one JSON document on one line shows an outline instead (keys and types to depth 3, array lengths,
  the first 3 items of each top-level array) and a **Pretty copy** path: one value per line, same key order. Use
  `read-lines <pretty copy> --from N --to M` to reach the middle of it; the `Original` is the exact one-line bytes.
- "Saved by Devin, may be partial": Devin's own copy of a very large result was cut short by Devin; the preview
  cannot tell. Re-run the command to a file if the missing part matters.

## Switching it on and off

Everything is OFF until switched on. When the user says "turn on compression" / "is compression on?" / "compress for this repo only":

- On, text + image, installs the hooks if missing: `ctx-optimize config input-compress on` (add `--project` for this repo only; `--global`, the default, for the machine).
- One half: `config input-compress text on|off` (tool results), `config input-compress image on|off` (image shrink).
- Look: `ctx-optimize config input-compress` prints both values with their source (default / global / project), every setting with its default and range, and the usage lines; `ctx-optimize status` has a `switches:` line while any is off.
- Settings: `config input-compress max-lines 100`, also lines, bytes, line-bytes, keep-days, max-store-mb, image-max-edge; 0 = default. Global by default; `--project` for this repo (not keep-days / max-store-mb).
- Off leaves the hooks installed; they pass through and record reason `disabled`. `ctx-optimize uninstall` removes them. `compress`, `image shrink`, `read-lines`, `usage` still work when typed.
- Project beats global; `all off` beats everything. Numbers: `ctx-optimize usage --compress`.
- Audit (v0.18.1): `config input-compress audit on|off [--project]` turns the measurement rows on or off (default OFF; `all` never touches it). With it off, `usage --compress`, `status` and the dashboard say "audit is OFF" and give this command; compression itself is unchanged. Not the mutation log (`ctx-optimize log`).
- Store cap (v0.18.1): the whole store root is capped at `config store-max-mb` (default 5120). Over it, `up`/`add`/`sync` delete saved outputs, then orphaned worktree stores, then least recently used stores, never this repo's store, config, logs, grammars or toolchain. `ctx-optimize store prune [--yes]` shows or applies it; `config store-auto-prune off` stops the automatic part. `input-compress max-store-mb` caps only the saved outputs.

## Screenshots and images (ADR 55)

- A large PNG/JPEG you read is shrunk for you when image compression is on (`config input-compress image on`): the read is redirected to a
  copy at most `input-compress image-max-edge` (default 1024) px on the long edge, in `<store>/artifacts/images/`. The user's file is unchanged.
- By hand: `ctx-optimize image shrink <file> [--edge N]` prints the path of the smaller copy (or the same path if it is already small).
  Read that path instead. For small text in a screenshot, raise the edge (`--edge 1568`) rather than reading the original.
- OCR card (opt-in, `config input-compress image-mode ocr`): the read of a PNG/JPEG becomes a text card with the image's OCR text and a menu of pixel copies in `<store>/artifacts/images/`. Answer text questions from the card; read ONE listed copy only for colours, layout or exact characters. `ctx-optimize image card <file>` shows it; `config input-compress image ocr-check` tests the engine.
- `@file.png` mentions and pasted images are attached before any hook runs and are NOT shrunk: read the file with your read tool instead.
