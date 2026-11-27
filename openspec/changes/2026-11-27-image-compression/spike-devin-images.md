# Spike: can a hook shrink or remove an image the agent reads? (Devin 3000.15.14, Claude Code 2.1.332)

Date 2026-11-27 · branch spike/devin-image-hooks · no product code, synthetic PNGs only · Devin Free plan (swe-2-flash, cannot see images, so every number is measured from the host's own record) · Claude haiku.
Supersedes the Devin 2026.8.18 rows of `~/muthu/deemwarworkspace/scratch/ctx-image-research/docs/FINDINGS.md`.

## Method (repeatable)
`bash e2e/images/run.sh` (`CASES='<regex over host-arrival-tech>'` filters). It runs inside the klark session `ctx-optimize0test` (override with `KLARK_SESSION`), one throwaway workspace per case, and drives REAL interactive sessions: `klark agent prompt` for tool-read and `@path`; clipboard set with osascript, `klark pane send-keys ctrl+v`, then the prompt, for paste. Files: `e2e/images/{run.sh,hook.py,dims.py,matrix.py}`.
- Hook (`hook.py`) logs every event (UserPromptSubmit, PreToolUse, PostToolUse, PostToolUseFailure on Claude only, Stop, SessionStart): order, timestamp, the target file's sha256, mtime and PNG IHDR dims at that moment. No base64 is ever written.
- Final dims = what the host stored: Claude transcript image blocks and `attachment.base64` (IHDR decoded from the first bytes, never kept); Devin `sessions.db` `images[].width/height`.
- Restored = sha256 AND mtime of the original file identical before and after the case.
- Every host runs a control (`base`) and a small control (`base_small`, 800x400) so the host's own resize does not hide a swap.
- Clipboard: aos `clipboard copy|paste|history` are text-only (checked with `--help`; no image subcommand), so PNG goes through osascript `«class PNGf»`. The script saves the clipboard first and restores it from an EXIT trap (it held an 88-byte text each run; restored).

## Matrix (host x arrival path x technique -> final dims, original restored)
| host | arrival | technique | original | final dims the host stored | original restored | event order |
|---|---|---|---|---|---|---|
| claude | tool | base | 1920x1080 | user:1920x1080 | yes | SessionStart UserPromptSubmit PreToolUse PostToolUse Stop |
| claude | tool | base_small | 800x400 | user:800x400 | yes | SessionStart UserPromptSubmit PreToolUse PostToolUse Stop |
| claude | tool | pre_subst | 1920x1080 | user:960x540 | yes | SessionStart UserPromptSubmit PreToolUse(updatedInput) PostToolUse Stop |
| claude | tool | post_text | 1920x1080 | user:1920x1080 | yes | SessionStart UserPromptSubmit PreToolUse PostToolUse(updatedToolOutput) Stop |
| claude | tool | pre_deny | 1920x1080 | none | yes | SessionStart UserPromptSubmit PreToolUse(deny) Stop |
| claude | tool | swap | 1920x1080 | user:960x540 | yes | SessionStart UserPromptSubmit PreToolUse(swapped) PostToolUse(restored) Stop |
| claude | tool | swap_fail | 1920x1080 | none | yes | SessionStart UserPromptSubmit PreToolUse(swapped) PostToolUseFailure(restored) PreToolUse PostToolUse PreToolUse(swapped) PostToolUseFailure(restored) PreToolUse PostToolUse Stop |
| claude | atpath | base | 1920x1080 | attachment:1920x1080 | yes | SessionStart UserPromptSubmit Stop |
| claude | atpath | base_small | 800x400 | attachment:800x400 | yes | SessionStart UserPromptSubmit Stop |
| claude | atpath | ups_swap | 1920x1080 | attachment:1920x1080 | yes | SessionStart UserPromptSubmit(swapped) Stop(restored) |
| claude | atpath | pre_subst | 1920x1080 | attachment:1920x1080 | yes | SessionStart UserPromptSubmit Stop |
| claude | paste | base | 1920x1080 | user:1920x1080 | yes | SessionStart UserPromptSubmit Stop |
| claude | paste | base_small | 800x400 | user:800x400 | yes | SessionStart UserPromptSubmit Stop |
| claude | paste | clip_resize | 1920x1080 | user:960x540 | yes | SessionStart UserPromptSubmit Stop |
| claude | tool | swap_kill | 1920x1080 | none | yes (left dirty after kill: YES) | SessionStart UserPromptSubmit SessionStart(restored) |
| devin | tool | base | 1920x1080 | tool:1344x756 | yes | SessionStart UserPromptSubmit PreToolUse PostToolUse x3 Stop |
| devin | tool | base_small | 800x400 | tool:800x400 | yes | SessionStart UserPromptSubmit PreToolUse PostToolUse x4 Stop |
| devin | tool | pre_subst | 1920x1080 | tool:960x540 | yes | SessionStart UserPromptSubmit PreToolUse(updatedInput) PostToolUse PreToolUse PostToolUse x2 Stop |
| devin | tool | post_text | 1920x1080 | none | yes | SessionStart UserPromptSubmit PreToolUse PostToolUse(updatedToolOutput) PreToolUse PostToolUse(updatedToolOutput) PreToolUse PostToolUse(updatedToolOutput) Stop |
| devin | tool | pre_deny | 1920x1080 | none | yes | SessionStart UserPromptSubmit PreToolUse(deny) Stop |
| devin | tool | swap | 1920x1080 | tool:960x540 | yes | SessionStart UserPromptSubmit PreToolUse(swapped) PostToolUse(restored) PreToolUse PostToolUse x3 Stop |
| devin | tool | swap_fail | 1920x1080 | tool:1344x756 | yes | SessionStart UserPromptSubmit PreToolUse(swapped) PostToolUse(restored) PreToolUse PostToolUse x6 Stop |
| devin | atpath | base | 1920x1080 | tool:1344x756 | yes | SessionStart UserPromptSubmit PreToolUse PostToolUse x11 Stop |
| devin | atpath | base_small | 800x400 | tool:800x400 | yes | SessionStart UserPromptSubmit PreToolUse PostToolUse x3 Stop |
| devin | atpath | ups_swap | 1920x1080 | tool:960x540 | yes | SessionStart UserPromptSubmit(swapped) PreToolUse PostToolUse(restored) PreToolUse PostToolUse x3 Stop |
| devin | atpath | pre_subst | 1920x1080 | tool:960x540 | yes | SessionStart UserPromptSubmit PreToolUse(updatedInput) PostToolUse PreToolUse PostToolUse Stop |
| devin | paste | base | 1920x1080 | user:1920x1080, user:1920x1080, user:1920x1080, user:1920x1080, user:1920x1080, user:1920x1080 | yes | SessionStart UserPromptSubmit PreToolUse PostToolUse x13 |
| devin | paste | base_small | 800x400 | user:800x400, user:800x400, user:800x400, user:800x400, user:800x400, user:800x400, tool:800x400 | yes | SessionStart UserPromptSubmit PreToolUse PostToolUse x4 Stop |
| devin | paste | clip_resize | 1920x1080 | user:960x540, user:960x540, user:960x540, user:960x540, user:960x540, user:960x540 | yes | SessionStart UserPromptSubmit PreToolUse PostToolUse x2 Stop |
| devin | tool | swap_kill | 1920x1080 | none | yes (left dirty after kill: YES) | SessionStart UserPromptSubmit SessionStart(restored) |
Technique key: base = no hook action; pre_subst = PreToolUse `updatedInput.file_path` to a half-size copy; post_text = PostToolUse `updatedToolOutput` text; pre_deny = PreToolUse deny; swap = Pre backs up the original and writes the half-size copy at the SAME path, Post/PostToolUseFailure/Stop/SessionStart restore it; swap_fail = swap where the substitute is not an image, so the read fails; swap_kill = agent killed with `kill -9` mid-call, then a fresh session's SessionStart sweep restores; ups_swap = same swap done in UserPromptSubmit for an `@path`, restored at PostToolUse/Stop; clip_resize = the clipboard PNG is replaced by a half-size copy before ctrl+v. Dims are the stored image(s); "none" = no image reached the host record.

## Findings
| # | Finding | Label |
|---|---|---|
| a | **Devin** PreToolUse `updatedInput.file_path` is honoured: the TOOL image is stored at 960x540 (substitute), not Devin's own 1344x756. Claude same (960x540). Both hosts: original untouched. | VERIFIED |
| b | **Devin** PostToolUse `updatedToolOutput` text **replaces the tool message and the image bytes are gone** (`images` is empty, the tool content is the stub text). This reverses the old finding. **Claude** ignores it for the built-in Read: the 1920x1080 image is still stored. | VERIFIED (Devin) / LIMITATION (Claude) |
| c | PreToolUse deny on the image read: no image is stored on either host, the reason text reaches the model, and the session stays alive (Stop fired, agent idle). | VERIFIED |
| d | **UserPromptSubmit swap for `@path`**: Devin has no auto-attach (the model reads the file with its tool after the hook), so the swap works: 960x540, restored at PostToolUse. **Claude reads the `@path` attachment before the hook can change the file** (events: UserPromptSubmit(swapped) ... attachment still 1920x1080): swap there does nothing. | VERIFIED (Devin) / LIMITATION (Claude) |
| d2 | **Pasted image**: no hook sees bytes or a path on either host. Devin stores the pasted image unresized in sessions.db (1920x1080 user image). The only shrinking path found is replacing the clipboard before ctrl+v (clip_resize: 960x540 on both). | VERIFIED |
| e | Claude 2.1.332 PreToolUse resize still holds (960x540). | VERIFIED |
| f1 | In-place swap: the TOOL image is the small one on both hosts (960x540). | VERIFIED |
| f2 | Original restored byte-for-byte AND mtime on both hosts (Pre swap, Post restore). | VERIFIED |
| f3a | Read FAILS (substitute is not an image): restored on both. Claude via PostToolUseFailure. **Devin has no PostToolUseFailure event; its config loader rejects the name and ignores the whole hooks block**, but it fires PostToolUse after a failed read, so restore still happens. | VERIFIED |
| f3b | Agent killed mid-call (kill -9): the file is left swapped (dirty) on both hosts; the next session's SessionStart sweep restores it (sha256+mtime equal). No Stop fires on a kill, so SessionStart is the only sweep point. | VERIFIED |
| f4 | UPS swap/restore for `@path`: see d. | VERIFIED / LIMITATION |
| g | Devin's own normaliser shrinks 1920x1080 to 1344x756 (0.7 x long edge) before storing, so a swap only helps below that; 800x400 is stored unchanged (800x400). A 50% swap of a 1920x1080 image gains 1344 -> 960 on Devin. | VERIFIED |

## Risks of the in-place swap (observed vs reasoned)
- OBSERVED: kill -9 leaves the user's file replaced until the next session starts on that host. Anything else that reads it meanwhile gets the half-size copy.
- OBSERVED: mtime is restored with `os.utime`, so mtime/sha256 match; the file is written twice (swap, restore) in place, so ctime changes and an inode-watching tool sees two modifications.
- NOT MEASURED (reasoned): `git status` shows the file modified during the call if it is tracked; editors/file watchers see two change events; a read-only file makes the swap fail (the hook must catch it and fall back to `updatedInput` to a copy, which needs no write); two concurrent reads of the same path race (the second backup would capture the swapped copy: the manifest must be keyed by path with a refcount).
- Verdict: `updatedInput.file_path` pointing at a copy (a) achieves the same result on both hosts without touching the user's file, so in-place swap is only needed where the host cannot rewrite the path. It is not needed for either host tested.

## Corrections to the old research
Devin: PreToolUse `updatedInput` and PostToolUse `updatedToolOutput` work (3000.15.14); a deny does not end the interactive session. Claude: unchanged.

## Cost
Claude: about 8 headless + 17 interactive haiku sessions, about 0.003 USD each by the headless costs reported (interactive sessions do not report cost): roughly 0.08 USD, above the 0.05 asked for because the harness was re-run while it was debugged. Devin: Free plan, 0 USD.

## Harness lessons (so the next run is not a surprise)
- Claude's one-time dialogs (folder trust, Bypass Permissions) block `klark agent start` and drop the agent; start the CLI with `klark pane run`, accept with Down+Enter (option 1 is "No, exit"), then `klark agent wait --until idle`.
- `klark agent prompt` can return agent_not_found right after start; the script retries.
- A Devin process under `timeout` without `< /dev/null` is stopped by SIGTTIN in a pane.
- The hook record is written after its action, so a hook that sleeps must write a flag file first (used by swap_kill).
