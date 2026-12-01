---
name: session-usage-report
description: Report a finished or running Claude Code session's real token usage, tool calls, wall time and computed cost from its own transcript jsonl, from outside the session. Use to compare two runs (A/B) or audit what a session cost. Reads only; injects nothing.
---

# session-usage-report

Run from a separate shell, never inside the session being measured.

```
python3 usage_report.py --session <id> [--config-dir ~/.claude-xyz] --label armA --grade grade.json --json out.json --md out.md
python3 usage_report.py --transcript <file.jsonl> --poll 30      # live totals every 30 s
```

Rules it enforces:
- Token counts are the provider's recorded `usage`, summed once per assistant `message.id` (streamed duplicates dropped).
- Cost = those tokens x `prices.json` (source and date inside the file) and is labelled COMPUTED-FROM-ACTUAL-USAGE; Claude Code's own cost line is shown beside it as HOST-REPORTED.
- A missing metric prints MISSING. Nothing is guessed. Tool-result bytes are bytes, not tokens.
- Subagent transcripts under `<session>/subagents/` are included when present.
- Update `prices.json` (and its date) before quoting dollars.
