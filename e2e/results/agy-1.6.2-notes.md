# agy 1.6.2: notes behind the e2e result (2026-12-22)

Model: a scripted fake (`e2e/agy/fake_model.py`), so nothing here measures token cost or answer quality.
Delegation is proven for **routing only**. Image token saving is **not measured on a real model** (Gemini or Claude).

## Permission rules and the image redirect (why the lane fails closed)

With `permissions.deny: ["read_file(<ws>/big.png)"]`: without a hook the read is refused; with a PreToolUse hook replying
`{"overwrite":{"Path":<copy>}}` the model received the copy. A hook reply of `allow` did not override a deny or ask rule
on the original call.

## Image tokens: what the providers publish (not measured)

- Gemini, https://ai.google.dev/gemini-api/docs/media-resolution (read 2026-12-22): `media_resolution` sets the
  "maximum number of tokens" for a media input; for Gemini 4 and Gemini 3 models an image is 1120 tokens at default and
  `high`, 560 at `medium`, 280 at `low`. No pixel-size formula is given. agy reads images at `MediaResolution=high`, so a
  smaller copy is not expected to cost less. That is an inference, not a measurement.
- Claude, https://platform.claude.com/docs/en/build-with-claude/vision (read 2026-12-22): an image costs
  ⌈width/28⌉ × ⌈height/28⌉ visual tokens, with limits per model tier. `agy models` lists claude-opus-5-5 and
  claude-sonnet-5-5, so shrinking can pay there. By that formula 2000×1333 is 3456 and 1024×683 is 925; whether agy sends
  the same pixels to a Claude model was not checked.

## Procedure to measure real usage (needs the owner's approval; NOT run)

Uses the owner's login and real HOME, included quota only, installs nothing.

1. Check `agy usage` shows included quota. Hash `~/.gemini/config/**` and `~/.gemini/antigravity-cli/settings.json`.
2. In a new temp folder put `big.png` (2400×1600); make `small.png` with `ctx-optimize image shrink big.png`.
3. For one Gemini model and one Claude model from `agy models`, three times each:
   `agy -p "Read <file> and reply: done" --model <m> --output-format stream-json --new-project --add-dir <folder>`
   for `big.png`, for `small.png`, and once with no file ("reply: done").
4. Take `usage.input_tokens` (plus cache read) from the final `result` event; image cost = run minus no-file run.
5. Hash again. The owner's own hooks (klark, herdr) will run during step 3.

## Provenance, stated plainly

- agy updated itself from 1.6.1 to 1.6.2 (binary time 13:07 local, 07:37 UTC), the same minute as the first
  `agy agents`, `agy models` and `agy changelog` calls of this work, which ran on the owner's real HOME without
  `AGY_CLI_DISABLE_AUTO_UPDATE`. **1.6.1 was never tested.**
- The first hash of the real `~/.gemini` config files was taken at 07:39 UTC, after those calls, so there is no true
  "before". The hashes at the end of the work equal that 07:39 baseline.
- Some early probes (`agy plugin validate`, `agy agents`, temp HOME) ran from the worker's own shell, not inside
  ctx-optimize0test. Every model-loop run (`agy -p`) ran in ctx-optimize0test.

## For the merge with fix/script-internal (head ed6b54f when written)

- One textual conflict: `internal/app/hook.go`.
- Add `case "agy"` to `toolCallOrigin` (`internal/app/origin.go`): read `transcriptPath`; `originScript` when
  `agyScriptPossible(path)`, else `originDirect`; unreadable payload = `originUnknown`. Add an agy test in `origin_test.go`.
- In `hookPostToolAgy`, set `hookOrigin = toolCallOrigin("agy", raw)` (reset on return) before `newHookRec`; for
  `originScript` call `recordScriptInternal(args, "agy", session, tool, command, rawToolResponse)` and return. That
  replaces the `script-possible` branch.
- Until then agy rows are counted as "not known to have reached the model".

## Unknowns

- A workflow script that imports a library which itself calls `call_tool` is not caught: the check looks at the script
  text and at `ScriptPath`.

- `call_tool` inside `run_workflow`: not enabled here, so never observed. The guard is by transcript, not by payload.
- Cloud-pushed organisation rules and plugin rules are invisible to the permission check.
- Interactive TUI behaviour, Google-auth runs, older agy versions: not exercised.
