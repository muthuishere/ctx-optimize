# integrate/2026-12-22: merged-tree results

Merged with real merge commits, in order: fix/script-internal (d367dee), feat/host-parity (history rebuilt, see below),
docs/real-use-2026-12 (958ab06), onto feat/agy-host (803ebd1), then two rounds of review fixes.
Not merged: feat/session-holdout, bench/spannercg. One conflict: the script-internal ADR (kept the accepted version).
The host-parity owner-config file was reduced to a file count and the branch history rebuilt so the original is not in it;
feat/host-parity still holds the original and must not be merged.

All checks below ran on abb0f5f, the last commit that changes code or tests. Later commits change results and docs only.

| check | result |
|---|---|
| `task ci` | exit 0 (re-run on the final commit) |
| agy real host (1.6.2, fake model) | 47/47, agy-2026-12-22-35160.md |
| script-internal real host (Claude, sonnet, TUI) | PASS, scriptinternal-2026-12-22-82404.md |
| opencode gate (2.3.0, free models) | 14/14, opencode-shunt-2026-12-22-82418.md |
| opencode managed agents (2.3.0, free models) | 11/11, opencode-agents-2026-12-22-34784.md |
| Devin real host (3000.18.2, swe-2-1-low) | 28/29, devin-2026-12-22-56194.md |
| Devin compress runner, re-run alone | 7/7, compress-2026-12-22-98445.md |

The one Devin failure (STAGE1.compress-run) is the compress runner reporting `agent_prompt_stalled` from klark: the prompt
was not delivered, no hook row was written. The same runner passed 7/7 when run alone on the same commit.

`task ci` failed twice on TestRealOSEngineReadsTheSample (5 s timeout): on 5b04503 at load 42, and on 065f711 at load
about 9. Each time the whole gate passed on the next run, and the test passes alone. The cause is not established; the
package is unchanged by this branch.

Owner config files: compared sorted against the hashes taken before the merges.

OpenCode gate hook with the switch off: median 13 ms, p90 20-24 ms per call, 60 calls twice, load about 40. Plugin unchanged.

## Rows still counted as "not known to have reached the model" (listed, not fixed)

Read from the code, not observed in this work's runs:

- **Hosts with no case in `toolCallOrigin`** that write decision rows: Copilot CLI and one other adapter. Not run here.
- **Claude Code** when `tool_use_id` is missing or is neither `toolu_` nor `repl_`.
- **Rows written by earlier versions.**

Not decision rows, so outside that count: `read-lines` recovery rows carry no origin.
