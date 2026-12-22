# integrate/2026-12-22: merged-tree results

Merged with real merge commits, in order: fix/script-internal (d367dee), feat/host-parity (ba67276),
docs/real-use-2026-12 (958ab06), onto feat/agy-host (803ebd1). Not merged: feat/session-holdout, bench/spannercg.
One conflict: the script-internal ADR (kept the accepted version from fix/script-internal).
Dashboard bundle not rebuilt: only fix/script-internal changed it.

| check | result | commit it ran on |
|---|---|---|
| `task ci` | exit 0 | 23860b8 |
| agy real host (1.6.2, fake model) | 45/45, agy-2026-12-22-56163.md | 23860b8 |
| script-internal real host (Claude, sonnet, TUI) | PASS, scriptinternal-2026-12-22-39227.md | add0c03 |
| opencode gate (2.3.0, free models) | 14/14, opencode-shunt-2026-12-22-25702.md | add0c03 |
| opencode managed agents (2.3.0, free models) | 11/11, opencode-agents-2026-12-22-42055.md | add0c03 |

add0c03 -> 23860b8 changes only the agy gate's audit row and the agy e2e assertion.

Owner config files (Claude, claude-cys, Devin, ctxoptimize, agy, ~/.gemini/config, opencode config, plugins and agents,
Copilot, Codex, agent folders): 38 hash lines, identical before and after (compared sorted; `find` order changed).
The "before" hash was taken before the merges.

## Rows still counted as "not known to have reached the model" (listed, not fixed)

Observed in this run's own stores (the script-internal `arm-after`/`arm-direct`, agy, opencode): no unmarked **decision** rows.
The unmarked Claude decision rows seen were all in `arm-before`, which is the old base binary on purpose.

Read from the code, not observed here:

- **Hosts with no case in `toolCallOrigin`** that write decision rows: Copilot CLI and one other adapter. Not run here.
- **Claude Code** when `tool_use_id` is missing or is neither `toolu_` nor `repl_`.
- **Rows written by earlier versions.**

Outside that count, not decision rows: `read-lines` recovery rows carry no origin, and Claude image rows carry none
(one seen in `arm-after`). AGY, opencode and Devin decision rows are marked by the code; Devin was not run on a real host
on the merged tree.
