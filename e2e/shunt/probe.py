# PreToolUse probe for e2e/shunt/run.sh (dev-only): records, for every tool call a hook sees, whether Claude Code put
# agent_id / agent_type on the hook input. It answers one question for the ADR: does a ctx-scout SUBAGENT's own Read reach
# hooks carrying agent_id (the gate relies on it to never block the worker)? Appends one line, prints nothing, exits 0.
import json, sys
try:
    e = json.load(sys.stdin)
    line = "tool=%s agent_id=%s agent_type=%s\n" % (e.get("tool_name", "?"), "yes" if e.get("agent_id") else "no", e.get("agent_type") or "-")
    with open(sys.argv[1], "a") as f:
        f.write(line)
except Exception:
    pass
